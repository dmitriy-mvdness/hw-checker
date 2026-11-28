package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	metaKeyLastDB      = "last_backup_db_at"
	metaKeyLastUploads = "last_backup_uploads_at"
)

// acceptedRetention — сколько дней принятая работа лежит в рабочей папке
// после сдачи, прежде чем её можно удалить (защита от «только что проверили»).
const acceptedRetention = 7 * 24 * time.Hour

var errDiskFreeUnsupported = errors.New("проверка свободного места не поддерживается на текущей ОС")

type Config struct {
	Dir             string        // корень бэкапов
	UploadsDir      string        // источник файлов
	StorageDBPath   string        // живая база (для оценки размера)
	Interval        time.Duration // период снимков БД
	UploadsInterval time.Duration // период копирования файлов
	Keep            time.Duration // ротация снимков; 0 — не ротировать
	Uploads         bool          // копировать ли uploads
	CleanupAccepted bool          // удалять принятые работы из рабочей папки после бэкапа
}

type MetaStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

type Backuper struct {
	db   *sql.DB
	meta MetaStore
	log  *zap.Logger
	cfg  Config
	mu   sync.Mutex
	wg   sync.WaitGroup
	now  func() time.Time
}

// New создаёт Backuper, подставляя интервалы по умолчанию, если они не заданы.
func New(db *sql.DB, meta MetaStore, log *zap.Logger, cfg Config) *Backuper {
	if cfg.Interval <= 0 {
		cfg.Interval = 24 * time.Hour
	}
	if cfg.Uploads && cfg.UploadsInterval <= 0 {
		cfg.UploadsInterval = 168 * time.Hour
	}
	return &Backuper{db: db, meta: meta, log: log, cfg: cfg, now: time.Now}
}

func (b *Backuper) dbDir() string      { return filepath.Join(b.cfg.Dir, "db") }
func (b *Backuper) uploadsDir() string { return filepath.Join(b.cfg.Dir, "uploads") }

// needDB сообщает, пора ли делать снимок БД.
func (b *Backuper) needDB(now time.Time) bool {
	if b.cfg.Interval <= 0 {
		return false
	}
	last := b.readLast(context.Background(), metaKeyLastDB)
	return last.IsZero() || now.Sub(last) >= b.cfg.Interval
}

// needUploads сообщает, пора ли копировать uploads.
func (b *Backuper) needUploads(now time.Time) bool {
	if !b.cfg.Uploads || b.cfg.UploadsInterval <= 0 {
		return false
	}
	last := b.readLast(context.Background(), metaKeyLastUploads)
	return last.IsZero() || now.Sub(last) >= b.cfg.UploadsInterval
}

// Run — один цикл: снимок БД и/или копирование uploads по расписанию,
// затем ротация, очистка принятых работ и запись времени в meta.
// Параллельный запуск пропускается.
func (b *Backuper) Run(ctx context.Context) error {
	if !b.mu.TryLock() {
		b.log.Warn("backup: предыдущий запуск ещё идёт, пропускаю")
		return nil
	}
	defer b.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(b.dbDir(), 0o755); err != nil {
		return fmt.Errorf("backup: mkdir %s: %w", b.dbDir(), err)
	}

	now := b.now()
	doDB := b.needDB(now)
	doUploads := b.needUploads(now)

	if !doDB && !doUploads {
		b.log.Debug("backup: ничего не требуется")
		return nil
	}

	var plan uploadPlan
	var pending int64
	if doUploads {
		p, err := b.planUploads()
		if err != nil {
			return fmt.Errorf("backup: обход uploads: %w", err)
		}
		plan = p
		pending = p.pending
	}

	var dbErr error
	if doDB {
		dbErr = b.backupDB(ctx, pending)
	}

	var copyErr error
	if doUploads {
		stats, err := b.copyUploads(ctx, plan)
		copyErr = err
		switch {
		case err == nil:
			b.log.Info("backup: uploads ok",
				zap.Int("copied", stats.copied),
				zap.Int("skipped", stats.skipped),
				zap.Int64("bytes", stats.bytes),
				zap.Int64("total_size", plan.totalSize),
			)
			b.cleanupAccepted(ctx)
		case !isCtxErr(err):
			b.log.Error("backup: копирование uploads не удалось", zap.Error(err))
		}
	}

	if err := b.rotate(); err != nil {
		b.log.Warn("backup: ротация не удалась", zap.Error(err))
	}

	if isCtxErr(dbErr) || isCtxErr(copyErr) {
		b.log.Info("backup: прерван (остановка приложения)")
		return context.Canceled
	}

	var metaErr error
	if doDB && dbErr == nil {
		if err := b.meta.Set(ctx, metaKeyLastDB, now.Format(time.RFC3339)); err != nil {
			metaErr = fmt.Errorf("запись %s: %w", metaKeyLastDB, err)
		}
	}
	if doUploads && copyErr == nil {
		if err := b.meta.Set(ctx, metaKeyLastUploads, now.Format(time.RFC3339)); err != nil {
			if metaErr == nil {
				metaErr = fmt.Errorf("запись %s: %w", metaKeyLastUploads, err)
			}
		}
	}

	if dbErr != nil || copyErr != nil || metaErr != nil {
		return errors.Join(dbErr, copyErr, metaErr)
	}
	return nil
}

// backupDB проверяет место, создаёт снимок через VACUUM INTO и верифицирует его.
func (b *Backuper) backupDB(ctx context.Context, pending int64) error {
	if err := b.checkSpace(pending); err != nil {
		var ns *errNotEnoughSpace
		if errors.As(err, &ns) {
			b.log.Warn("backup: мало места, снимок БД пропущен",
				zap.Int64("free", ns.free),
				zap.Int64("needed", ns.needed),
			)
		}
		return err
	}

	startedAt := time.Now()
	path := b.snapshotPath(b.now().Format("2006-01-02_15-04-05"))

	if _, err := b.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		b.markBad(path)
		if isCtxErr(err) {
			return err
		}
		b.log.Error("backup: VACUUM INTO не удался",
			zap.String("path", path), zap.Error(err))
		return fmt.Errorf("backup: vacuum into: %w", err)
	}

	count, err := verifySnapshot(ctx, path)
	if err != nil {
		b.markBad(path)
		b.log.Error("backup: снимок не прошёл проверку",
			zap.String("path", path), zap.Error(err))
		return fmt.Errorf("backup: проверка снимка: %w", err)
	}

	var size int64
	if fi, serr := os.Stat(path); serr == nil {
		size = fi.Size()
	}
	b.log.Info("backup: БД ok",
		zap.String("path", path),
		zap.Int64("size", size),
		zap.Int64("submissions", count),
		zap.Duration("duration", time.Since(startedAt).Round(time.Millisecond)),
	)
	return nil
}

// cleanupAccepted удаляет принятые работы из рабочей папки после успешного
// бэкапа. Файл удаляется только если его копия уже есть в бэкапе.
// Снимок БД не трогается — записи в базе остаются, удаляется только файл.
func (b *Backuper) cleanupAccepted(ctx context.Context) {
	if !b.cfg.CleanupAccepted {
		return
	}

	cutoff := b.now().Add(-acceptedRetention)
	rows, err := b.db.QueryContext(ctx, `
		SELECT file_path FROM submissions
		WHERE review_status = 3
		AND created_at < ?
	`, cutoff.UTC().Format("2006-01-02 15:04:05"))
	if err != nil {
		b.log.Warn("backup: не удалось получить список принятых работ", zap.Error(err))
		return
	}
	defer func() { _ = rows.Close() }()

	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			b.log.Warn("backup: не удалось прочитать путь принятой работы", zap.Error(err))
			continue
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		b.log.Warn("backup: ошибка при чтении списка принятых работ", zap.Error(err))
		return
	}

	deleted, skipped := 0, 0
	for _, rel := range paths {
		if ctx.Err() != nil {
			return
		}
		rel = filepath.FromSlash(strings.ReplaceAll(rel, `\`, `/`))
		src := filepath.Join(b.cfg.UploadsDir, rel)
		bak := filepath.Join(b.uploadsDir(), rel)

		if _, err := os.Stat(src); err != nil {
			skipped++
			continue
		}
		if _, err := os.Stat(bak); err != nil {
			skipped++
			continue
		}
		if err := os.Remove(src); err != nil {
			b.log.Warn("backup: не удалось удалить принятую работу",
				zap.String("path", src), zap.Error(err))
			continue
		}
		deleted++
	}

	if deleted > 0 || skipped > 0 {
		b.log.Info("backup: очистка принятых работ",
			zap.Int("deleted", deleted),
			zap.Int("skipped", skipped),
		)
	}
}

// snapshotPath подбирает свободное имя снимка БД.
func (b *Backuper) snapshotPath(ts string) string {
	path := filepath.Join(b.dbDir(), "storage-"+ts+".db")
	for i := 1; i <= 1000; i++ {
		if _, err := os.Stat(path); err != nil {
			return path
		}
		path = filepath.Join(b.dbDir(), fmt.Sprintf("storage-%s_%d.db", ts, i))
	}
	return path
}

// markBad переименовывает снимок в .BAD; вызывать только после закрытия пула снимка.
func (b *Backuper) markBad(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	if err := os.Rename(path, path+".BAD"); err != nil {
		b.log.Error("backup: не удалось переименовать снимок в .BAD",
			zap.String("path", path), zap.Error(err))
	}
}

type errNotEnoughSpace struct{ free, needed int64 }

func (e *errNotEnoughSpace) Error() string {
	return fmt.Sprintf("мало места: свободно %d байт, нужно %d", e.free, e.needed)
}

// checkSpace проверяет, хватает ли свободного места под снимок БД и uploads.
func (b *Backuper) checkSpace(pending int64) error {
	fi, err := os.Stat(b.cfg.StorageDBPath)
	if err != nil {
		return fmt.Errorf("backup: stat storage: %w", err)
	}
	needed := int64(float64(fi.Size())*1.2) + pending

	free, err := diskFree(b.cfg.Dir)
	if err != nil {
		if errors.Is(err, errDiskFreeUnsupported) {
			b.log.Debug("backup: проверка свободного места недоступна на этой ОС")
			return nil
		}
		return fmt.Errorf("backup: свободное место: %w", err)
	}
	if free < uint64(needed) {
		return &errNotEnoughSpace{free: int64(free), needed: needed}
	}
	return nil
}

// isCtxErr сообщает, что ошибка вызвана отменой или дедлайном контекста.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
