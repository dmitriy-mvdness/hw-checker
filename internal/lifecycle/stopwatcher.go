package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"
)

// DefaultStopFilePath — файл-триггер корректной остановки бота.
const DefaultStopFilePath = "run/stop.requested"

const stopPollInterval = time.Second

// StopWatcher опрашивает файл-триггер и отменяет контекст при его появлении.
type StopWatcher struct {
	path     string
	interval time.Duration
	cancel   context.CancelFunc
	log      *zap.Logger
}

// NewStopWatcher создаёт наблюдатель за файлом остановки.
func NewStopWatcher(log *zap.Logger, path string, cancel context.CancelFunc) *StopWatcher {
	return &StopWatcher{
		path:     path,
		interval: stopPollInterval,
		cancel:   cancel,
		log:      log,
	}
}

// Start опрашивает файл до отмены контекста. Запускать в горутине.
// При появлении файла отменяет контекст и удаляет файл.
func (w *StopWatcher) Start(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := os.Stat(w.path); err == nil {
				w.log.Info("получен запрос остановки, завершаю бота",
					zap.String("path", w.path))
				_ = os.Remove(w.path)
				w.cancel()
				return
			}
		}
	}
}

// RequestStop создаёт файл-триггер остановки.
func RequestStop(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("lifecycle: mkdir %s: %w", dir, err)
	}
	if err := os.WriteFile(path, []byte("stop"), 0o644); err != nil {
		return fmt.Errorf("lifecycle: write %s: %w", path, err)
	}
	return nil
}

// ClearStale удаляет файл-триггер (протухший после предыдущего запуска).
func ClearStale(path string) {
	_ = os.Remove(path)
}
