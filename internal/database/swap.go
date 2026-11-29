package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// Сколько ждём дочитывания уже выданных rows перед rename.
	snapshotDrainTimeout = 10 * time.Second
	drainPollInterval    = 20 * time.Millisecond

	// На Windows rename открытого файла даёт sharing violation: антивирус,
	// индексатор или параллельный review могут держать handle доли секунды.
	fsRetryAttempts = 5
	fsRetryDelay    = 200 * time.Millisecond
)

// swapPaths — тройка путей вокруг боевого файла.
type swapPaths struct {
	live     string // data/snapshot.db
	incoming string // data/snapshot.db.new
	old      string // data/snapshot.db.old
}

func newSwapPaths(live string) swapPaths {
	return swapPaths{
		live:     live,
		incoming: live + ".new",
		old:      live + ".old",
	}
}

// snapshotOpener открывает пул на боевом пути. Вынесено в параметр, чтобы
// в тестах можно было подставить отказ открытия и проверить откат.
type snapshotOpener func(path string) (*sql.DB, error)

// swapFile — критическая секция подмены. Выполняется под mu.Lock: новые
// запросы к snapshot ждут, storage не затрагивается вообще.
//
// Порядок: дренаж старого пула → проверка служебных файлов → rename → открытие
// нового пула. Файл-кандидат к этому моменту уже проверен validateSnapshotFile.
//
// Инвариант: p.db не становится nil. Если откатиться не удалось, остаётся
// закрытый пул — запросы вернут ошибку, но бот не паникует и storage жив.
func (p *SnapshotPool) swapFile(ctx context.Context, sp swapPaths, open snapshotOpener) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	// restore переоткрывает боевой файл после неудачи, когда он ещё на месте.
	restore := func(cause error) error {
		fresh, oerr := open(sp.live)
		if oerr != nil {
			return fmt.Errorf("%w; старый пул переоткрыть не удалось: %v", cause, oerr)
		}
		p.db = fresh
		return cause
	}

	if err := drainAndClose(ctx, p.db, snapshotDrainTimeout); err != nil {
		return restore(fmt.Errorf("дренаж: %w", err))
	}

	if sidecars := snapshotSidecars(sp.live); len(sidecars) > 0 {
		return restore(fmt.Errorf(
			"рядом с боевым файлом лежат %s: подмена отменена, выгрузите базу одним файлом",
			filepath.Base(sidecars[0])))
	}

	if err := moveAside(ctx, sp); err != nil {
		return restore(fmt.Errorf("подмена файлов: %w", err))
	}

	fresh, err := open(sp.live)
	if err == nil {
		p.db = fresh
		return nil
	}

	// Новый файл на месте, но не открывается: убираем его в .broken и возвращаем старый.
	if rerr := rollbackFiles(ctx, sp); rerr != nil {
		return fmt.Errorf("open: %w; откат файлов не удался: %v", err, rerr)
	}
	return restore(fmt.Errorf("open: %w", err))
}

// moveAside убирает боевой файл в .old и ставит на его место кандидат.
// При неудаче возвращает боевой файл обратно.
func moveAside(ctx context.Context, sp swapPaths) error {
	if err := removeWithRetry(ctx, sp.old); err != nil {
		return fmt.Errorf("удалить прошлый %s: %w", filepath.Base(sp.old), err)
	}

	if _, err := os.Stat(sp.live); err == nil {
		if err := renameWithRetry(ctx, sp.live, sp.old); err != nil {
			return fmt.Errorf("rename %s → %s: %w",
				filepath.Base(sp.live), filepath.Base(sp.old), err)
		}
	}

	if err := renameWithRetry(ctx, sp.incoming, sp.live); err != nil {
		if _, serr := os.Stat(sp.old); serr == nil {
			if rerr := renameWithRetry(ctx, sp.old, sp.live); rerr != nil {
				return fmt.Errorf("rename %s → %s: %w; вернуть боевой файл не удалось: %v",
					filepath.Base(sp.incoming), filepath.Base(sp.live), err, rerr)
			}
		}
		return fmt.Errorf("rename %s → %s: %w",
			filepath.Base(sp.incoming), filepath.Base(sp.live), err)
	}
	return nil
}

// rollbackFiles вызывается, когда новый файл уже стоит на боевом пути,
// но пул на нём не открылся.
func rollbackFiles(ctx context.Context, sp swapPaths) error {
	if _, err := os.Stat(sp.live); err == nil {
		broken := brokenPath(sp.incoming)
		if rerr := renameWithRetry(ctx, sp.live, broken); rerr != nil {
			return fmt.Errorf("убрать битый файл в %s: %w", filepath.Base(broken), rerr)
		}
	}
	if _, err := os.Stat(sp.old); err != nil {
		return fmt.Errorf("страховочного %s нет — возвращать нечего", filepath.Base(sp.old))
	}
	if rerr := renameWithRetry(ctx, sp.old, sp.live); rerr != nil {
		return fmt.Errorf("вернуть %s: %w", filepath.Base(sp.old), rerr)
	}
	return nil
}

// brokenPath подбирает свободное имя для отбракованного кандидата.
func brokenPath(incoming string) string {
	base := incoming + ".broken"
	path := base
	if _, err := os.Stat(path); err != nil {
		return path
	}
	stamp := time.Now().Format("20060102-150405")
	path = base + "." + stamp
	for i := 1; i <= 1000; i++ {
		if _, err := os.Stat(path); err != nil {
			return path
		}
		path = fmt.Sprintf("%s.%s_%d", base, stamp, i)
	}
	return path
}

// drainAndClose закрывает пул и ждёт, пока освободятся соединения, занятые
// уже выданными *sql.Rows: они дочитываются после возврата из QueryContext.
// Без этого на Windows rename упадёт, а на Linux пул продолжил бы читать
// старый inode.
func drainAndClose(ctx context.Context, db *sql.DB, timeout time.Duration) error {
	if db == nil {
		return nil
	}
	_ = db.Close()

	deadline := time.Now().Add(timeout)
	for {
		open := db.Stats().OpenConnections
		if open == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("не дождались завершения запросов за %s, открытых соединений: %d",
				timeout, open)
		}
		if !sleepCtx(ctx, drainPollInterval) {
			return ctx.Err()
		}
	}
}

func renameWithRetry(ctx context.Context, from, to string) error {
	var err error
	for attempt := 0; attempt < fsRetryAttempts; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, fsRetryDelay) {
			return ctx.Err()
		}
		err = os.Rename(from, to)
		if err == nil {
			return nil
		}
		if os.IsNotExist(err) {
			return err
		}
	}
	return err
}

func removeWithRetry(ctx context.Context, path string) error {
	var err error
	for attempt := 0; attempt < fsRetryAttempts; attempt++ {
		if attempt > 0 && !sleepCtx(ctx, fsRetryDelay) {
			return ctx.Err()
		}
		err = os.Remove(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
	}
	return err
}

// sleepCtx спит d и возвращает false, если контекст отменён раньше.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
