package main

import (
	"context"
	"strings"
	"sync"

	"go.uber.org/zap"
)

// fatalWatcher следит за неисправимыми ошибками Telegram (например, отозванный
// токен). После N подряд идущих фатальных ошибок останавливает бот, чтобы
// служба или оператор заметили проблему, а не процесс молотил вхолостую.
type fatalWatcher struct {
	log         *zap.Logger
	cancel      context.CancelFunc
	threshold   int
	mu          sync.Mutex
	consecutive int
	fatalErr    error
}

func newFatalWatcher(log *zap.Logger, cancel context.CancelFunc, threshold int) *fatalWatcher {
	if threshold < 1 {
		threshold = 1
	}
	return &fatalWatcher{log: log, cancel: cancel, threshold: threshold}
}

// wrap оборачивает обработчик ошибок Telegram: передаёт ошибку дальше
// и дополнительно считает фатальные.
func (w *fatalWatcher) wrap(next func(err error)) func(err error) {
	return func(err error) {
		if next != nil {
			next(err)
		}
		w.observe(err)
	}
}

func (w *fatalWatcher) observe(err error) {
	if err == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.fatalErr != nil {
		return // решение об остановке уже принято
	}

	if isFatalTelegramError(err) {
		w.consecutive++
		if w.consecutive >= w.threshold {
			w.fatalErr = err
			w.log.Error("повторяющаяся фатальная ошибка Telegram — останавливаю бота",
				zap.Int("consecutive", w.consecutive),
				zap.Error(err),
			)
			w.cancel()
		} else {
			w.log.Warn("фатальная ошибка Telegram — остановлю, если повторится",
				zap.Int("consecutive", w.consecutive),
				zap.Int("threshold", w.threshold),
				zap.Error(err),
			)
		}
		return
	}

	// Не-фатальная ошибка прерывает серию фатальных.
	w.consecutive = 0
}

// fatalError возвращает ошибку, приведшую к остановке.
// Нил, если остановка была штатной.
func (w *fatalWatcher) fatalError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fatalErr
}

// isFatalTelegramError определяет неисправимые ошибки, при которых перезапуск
// бесполезен. Главная — отозванный или неверный токен (401 Unauthorized).
func isFatalTelegramError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "unauthorized")
}
