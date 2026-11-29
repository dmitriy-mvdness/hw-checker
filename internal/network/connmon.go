package network

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Сколько подряд неудачных запросов считаем обрывом. Одна случайная EOF
// не должна давать пару «обрыв / восстановление» в логе.
const connFailThreshold = 2

// ConnMonitor отмечает восстановление связи с Telegram.
// Библиотека бота сообщает только об ошибках, поэтому успех ловим здесь:
// любой полученный ответ (даже 4xx/5xx) означает, что сеть работает.
// Горутин и таймеров не требует — состояние меняется по факту запросов.
type ConnMonitor struct {
	base http.RoundTripper
	log  *zap.Logger
	now  func() time.Time

	mu        sync.Mutex
	down      bool
	fails     int
	firstFail time.Time
}

func NewConnMonitor(base http.RoundTripper, log *zap.Logger) *ConnMonitor {
	return &ConnMonitor{base: base, log: log, now: time.Now}
}

func (m *ConnMonitor) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := m.base.RoundTrip(req)
	m.observe(err)
	return resp, err
}

func (m *ConnMonitor) observe(err error) {
	var (
		recovered bool
		downtime  time.Duration
		failed    int
	)

	m.mu.Lock()
	switch {
	case err != nil:
		if errors.Is(err, context.Canceled) {
			// штатная остановка приложения, а не обрыв связи
			m.mu.Unlock()
			return
		}
		if m.fails == 0 {
			m.firstFail = m.now()
		}
		m.fails++
		if m.fails >= connFailThreshold {
			m.down = true
		}

	default:
		if m.down {
			recovered = true
			downtime = m.now().Sub(m.firstFail).Round(time.Millisecond)
			failed = m.fails
		}
		m.down = false
		m.fails = 0
	}
	m.mu.Unlock()

	if recovered {
		m.log.Info("соединение с Telegram восстановлено",
			zap.Duration("downtime", downtime),
			zap.Int("failed_requests", failed),
		)
	}
}
