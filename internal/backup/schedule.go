package backup

import (
	"context"
	"time"

	"go.uber.org/zap"
)

const (
	firstRunDelay = 5 * time.Minute
	retryDelay    = time.Hour
	maxRetries    = 3
	startupGrace  = 30 * time.Second
)

// Start запускает планировщик в фоне; останавливается по ctx.
func (b *Backuper) Start(ctx context.Context) {
	delay := b.prepare(ctx)

	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.loop(ctx, delay)
	}()
}

// prepare — синхронная часть запуска: версия SQLite и расчёт первой задержки.
func (b *Backuper) prepare(ctx context.Context) time.Duration {
	b.logSQLiteVersion(ctx)
	delay := b.nextDelay(ctx)
	if delay < startupGrace {
		delay = startupGrace
	}
	b.log.Info("backup: запланирован",
		zap.Duration("in", delay.Round(time.Second)),
	)
	return delay
}

// Wait ждёт завершения планировщика или таймаута ctx.
func (b *Backuper) Wait(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		b.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		b.log.Warn("backup: не успел завершиться до таймаута остановки")
		return false
	}
}

// loop — единый цикл: ждёт ближайшее событие, запускает Run, планирует следующее.
func (b *Backuper) loop(ctx context.Context, delay time.Duration) {
	fails := 0
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		err := b.Run(ctx)
		if ctx.Err() != nil {
			return
		}

		var next time.Duration
		next, fails = b.afterRun(ctx, err, fails)
		if err != nil {
			b.log.Error("backup: запуск не удался, повтор позже",
				zap.Error(err),
				zap.Duration("retry_in", next),
			)
		}
		delay = next
	}
}

// nextDelay — ближайшее событие из двух расписаний (БД и uploads).
func (b *Backuper) nextDelay(ctx context.Context) time.Duration {
	now := b.now()
	var earliest time.Time

	if b.cfg.Interval > 0 {
		last := b.readLast(ctx, metaKeyLastDB)
		var due time.Time
		if last.IsZero() {
			due = now.Add(firstRunDelay)
		} else {
			due = last.Add(b.cfg.Interval)
		}
		earliest = due
	}

	if b.cfg.Uploads && b.cfg.UploadsInterval > 0 {
		last := b.readLast(ctx, metaKeyLastUploads)
		var due time.Time
		if last.IsZero() {
			due = now.Add(firstRunDelay)
		} else {
			due = last.Add(b.cfg.UploadsInterval)
		}
		if earliest.IsZero() || due.Before(earliest) {
			earliest = due
		}
	}

	if earliest.IsZero() {
		return 24 * time.Hour
	}
	if !now.Before(earliest) {
		return 0
	}
	return earliest.Sub(now)
}

// afterRun — задержка и счётчик подряд идущих ошибок после запуска.
func (b *Backuper) afterRun(ctx context.Context, err error, fails int) (time.Duration, int) {
	if err == nil {
		return b.nextDelay(ctx), 0
	}
	fails++
	if fails > maxRetries {
		return b.nextDelay(ctx), 0
	}
	return retryDelay, fails
}

// readLast читает время последнего бэкапа по ключу; при ошибке или отсутствии — zero time.
func (b *Backuper) readLast(ctx context.Context, key string) time.Time {
	v, err := b.meta.Get(ctx, key)
	if err != nil {
		b.log.Warn("backup: не удалось прочитать "+key, zap.Error(err))
		return time.Time{}
	}
	if v == "" {
		return time.Time{}
	}
	t, perr := time.Parse(time.RFC3339, v)
	if perr != nil {
		b.log.Warn("backup: "+key+" повреждён, считаю что бэкапа не было",
			zap.String("value", v), zap.Error(perr))
		return time.Time{}
	}
	return t
}

// logSQLiteVersion пишет в лог версию SQLite, используемую драйвером.
func (b *Backuper) logSQLiteVersion(ctx context.Context) {
	var v string
	if err := b.db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&v); err != nil {
		b.log.Warn("backup: не удалось узнать версию SQLite", zap.Error(err))
		return
	}
	b.log.Info("backup: версия SQLite", zap.String("version", v))
}
