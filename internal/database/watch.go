package database

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	metaKeyLastSnapshotSwap = "last_snapshot_swap"

	snapshotFirstCheckDelay = 10 * time.Second
	snapshotWatchInterval   = 60 * time.Second
	minWatchInterval        = 10 * time.Second
	snapshotDebounceDelay   = 5 * time.Second

	snapshotValidateTimeout = 60 * time.Second
	snapshotSwapTimeout     = 60 * time.Second
	snapshotAfterTimeout    = 60 * time.Second
)

// WatchConfig — настройки наблюдения за snapshot.db.new.
type WatchConfig struct {
	Path     string        // боевой snapshot.db
	Interval time.Duration // период опроса; < 10с заменяется на 60с
	MaxAge   time.Duration // для проверки свежести после подмены; 0 — отключена
	Debounce time.Duration // пауза между двумя замерами .new
}

// SwapStats — что показать в логе после успешной подмены.
type SwapStats struct {
	Students    int
	Groups      int
	NewsAdded   int
	NewsRemoved int
}

// AfterSwapFunc вызывается после того, как новый файл встал на боевой путь:
// здесь main перезагружает индекс и синхронизирует новости. Ошибка означает,
// что файлы остаются новыми, .old сохраняется, а отметка о замене не пишется.
type AfterSwapFunc func(ctx context.Context) (SwapStats, error)

// MetaStore — доступ к таблице meta (реализуется *repository.Meta).
type MetaStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

type fileStamp struct {
	size  int64
	mtime time.Time
}

func (f fileStamp) same(other fileStamp) bool {
	return f.size == other.size && f.mtime.Equal(other.mtime)
}

func statStamp(path string) (fileStamp, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, err
	}
	return fileStamp{size: fi.Size(), mtime: fi.ModTime()}, nil
}

// SnapshotWatcher следит за появлением snapshot.db.new и подменяет боевой файл
// без остановки бота. Живёт в одной горутине; параллельные подмены исключены.
type SnapshotWatcher struct {
	pool  *SnapshotPool
	meta  MetaStore
	log   *zap.Logger
	cfg   WatchConfig
	paths swapPaths
	after AfterSwapFunc
	open  snapshotOpener
	now   func() time.Time

	mu      sync.Mutex
	wg      sync.WaitGroup
	pending *fileStamp
}

func NewSnapshotWatcher(
	pool *SnapshotPool,
	meta MetaStore,
	log *zap.Logger,
	cfg WatchConfig,
	after AfterSwapFunc,
) *SnapshotWatcher {
	if cfg.Interval < minWatchInterval {
		log.Warn("snapshot watcher: интервал слишком мал, использую 60 с",
			zap.Duration("requested", cfg.Interval),
			zap.Duration("used", snapshotWatchInterval),
		)
		cfg.Interval = snapshotWatchInterval
	}
	if cfg.Debounce <= 0 {
		cfg.Debounce = snapshotDebounceDelay
	}

	return &SnapshotWatcher{
		pool:  pool,
		meta:  meta,
		log:   log,
		cfg:   cfg,
		paths: newSwapPaths(cfg.Path),
		after: after,
		open:  openSnapshotDB,
		now:   time.Now,
	}
}

func (w *SnapshotWatcher) Start(ctx context.Context) {
	w.prepare(ctx)
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.loop(ctx)
	}()
}

// Wait ждёт завершения watcher при остановке. Начатая подмена дожидается
// целиком: прерывать её между rename нельзя.
func (w *SnapshotWatcher) Wait(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		w.log.Warn("snapshot watcher: не успел завершиться до таймаута остановки")
		return false
	}
}

func (w *SnapshotWatcher) prepare(ctx context.Context) {
	v, err := w.meta.Get(ctx, metaKeyLastSnapshotSwap)
	switch {
	case err != nil:
		w.log.Warn("snapshot watcher: не удалось прочитать "+metaKeyLastSnapshotSwap,
			zap.Error(err))
	case v == "":
		// горячей замены ещё не было — молчим
	default:
		if t, perr := time.Parse(time.RFC3339, v); perr != nil {
			w.log.Warn("snapshot watcher: "+metaKeyLastSnapshotSwap+" повреждён",
				zap.String("value", v), zap.Error(perr))
		} else {
			w.log.Info("snapshot: последняя горячая замена",
				zap.Time("at", t),
				zap.Duration("ago", w.now().Sub(t).Round(time.Minute)),
			)
		}
	}

	w.log.Info("snapshot watcher: запланирован",
		zap.String("watch_for", w.paths.incoming),
		zap.Duration("first_check_in", snapshotFirstCheckDelay),
		zap.Duration("interval", w.cfg.Interval),
	)
}

func (w *SnapshotWatcher) loop(ctx context.Context) {
	delay := snapshotFirstCheckDelay
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		_ = w.CheckOnce(ctx)

		if ctx.Err() != nil {
			return
		}
		delay = w.cfg.Interval
	}
}

// CheckOnce — один тик наблюдения. Вынесено отдельно, чтобы тесты не зависели
// от расписания. Пока идёт подмена, повторный вызов просто пропускается.
func (w *SnapshotWatcher) CheckOnce(ctx context.Context) error {
	if !w.mu.TryLock() {
		w.log.Debug("snapshot watcher: предыдущая подмена ещё идёт, пропускаю")
		return nil
	}
	defer w.mu.Unlock()

	stamp, err := statStamp(w.paths.incoming)
	if err != nil {
		w.pending = nil
		return nil
	}

	if w.pending == nil || !w.pending.same(stamp) {
		w.log.Info("snapshot watcher: обнаружен snapshot.db.new",
			zap.String("path", w.paths.incoming),
			zap.Int64("size", stamp.size),
			zap.Time("mtime", stamp.mtime),
		)
		w.pending = &stamp

		if !sleepCtx(ctx, w.cfg.Debounce) {
			return ctx.Err()
		}
		again, serr := statStamp(w.paths.incoming)
		if serr != nil {
			w.pending = nil
			return nil
		}
		if !again.same(stamp) {
			w.pending = &again
			w.log.Debug("snapshot watcher: файл ещё копируется, жду стабилизации",
				zap.Int64("size_was", stamp.size),
				zap.Int64("size_now", again.size),
			)
			return nil
		}
	}

	if sidecars := snapshotSidecars(w.paths.incoming); len(sidecars) > 0 {
		w.log.Warn("snapshot watcher: рядом с .new лежат служебные файлы, жду завершения выгрузки",
			zap.String("files", strings.Join(sidecars, ", ")))
		return nil
	}

	w.pending = nil
	return w.swap(ctx, stamp)
}

func (w *SnapshotWatcher) swap(ctx context.Context, stamp fileStamp) error {
	startedAt := time.Now()

	// Фаза A: проверяем кандидата ДО подмены, запросы пользователей не блокируются.
	vctx, vcancel := context.WithTimeout(ctx, snapshotValidateTimeout)
	info, err := validateSnapshotFile(vctx, w.paths.incoming)
	vcancel()
	if err != nil {
		if now, serr := statStamp(w.paths.incoming); serr == nil && !now.same(stamp) {
			w.log.Debug("snapshot watcher: файл изменился во время проверки, жду следующего тика",
				zap.Error(err))
			return nil
		}
		broken := w.markBroken(ctx, w.paths.incoming)
		w.log.Error("snapshot swap провалился: выгрузка не прошла проверку",
			zap.String("path", broken),
			zap.Error(err),
		)
		return fmt.Errorf("проверка выгрузки: %w", err)
	}
	if !info.HasLegacy {
		w.log.Warn("snapshot watcher: в выгрузке нет таблицы homework — исторические сдачи не подтянутся")
	}

	// Фаза B: подмена под гейтом. Остановка бота не прерывает её на середине.
	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotSwapTimeout)
	defer scancel()

	if err := w.pool.swapFile(sctx, w.paths, w.open); err != nil {
		w.log.Error("snapshot swap провалился, откат выполнен", zap.Error(err))
		return fmt.Errorf("подмена файлов: %w", err)
	}

	// Фаза C: индекс и новости. Файл уже проверен и стоит на боевом пути,
	// поэтому откатывать его назад при ошибке здесь не нужно.
	actx, acancel := context.WithTimeout(context.WithoutCancel(ctx), snapshotAfterTimeout)
	defer acancel()

	var stats SwapStats
	if w.after != nil {
		var aerr error
		stats, aerr = w.after(actx)
		if aerr != nil {
			w.log.Error("snapshot подменён, но индекс/новости не обновились — .old оставлен как страховка",
				zap.String("path", w.paths.old),
				zap.Error(aerr),
			)
			return fmt.Errorf("обновление после подмены: %w", aerr)
		}
	}

	if err := removeWithRetry(sctx, w.paths.old); err != nil {
		w.log.Warn("snapshot watcher: не удалось удалить .old",
			zap.String("path", w.paths.old), zap.Error(err))
	}

	if err := w.meta.Set(actx, metaKeyLastSnapshotSwap, w.now().Format(time.RFC3339)); err != nil {
		w.log.Warn("snapshot watcher: не удалось записать "+metaKeyLastSnapshotSwap,
			zap.Error(err))
	}

	w.log.Info("snapshot обновлён",
		zap.Int("students", stats.Students),
		zap.Int("groups", stats.Groups),
		zap.Int("news_added", stats.NewsAdded),
		zap.Int("news_removed", stats.NewsRemoved),
		zap.Int64("size", info.Size),
		zap.Duration("duration", time.Since(startedAt).Round(time.Millisecond)),
	)

	CheckSnapshotFreshness(w.log, w.paths.live, w.cfg.MaxAge)
	return nil
}

// markBroken убирает негодную выгрузку из очереди, чтобы не проверять её каждый тик.
func (w *SnapshotWatcher) markBroken(ctx context.Context, path string) string {
	target := brokenPath(path)
	if err := renameWithRetry(ctx, path, target); err != nil {
		w.log.Error("snapshot watcher: не удалось убрать битую выгрузку",
			zap.String("path", path), zap.Error(err))
		return path
	}
	return target
}
