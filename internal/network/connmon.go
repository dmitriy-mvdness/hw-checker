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
	base     http.RoundTripper
	log      *zap.Logger
	counters *NetworkCounters
	now      func() time.Time

	mu        sync.Mutex
	down      bool
	fails     int
	firstFail time.Time
}

// NewConnMonitor создаёт монитор соединения с Telegram.
func NewConnMonitor(base http.RoundTripper, log *zap.Logger, counters ...*NetworkCounters) *ConnMonitor {
	var c *NetworkCounters
	if len(counters) > 0 {
		c = counters[0]
	}
	return &ConnMonitor{base: base, log: log, counters: c, now: time.Now}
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
			m.mu.Unlock()
			return
		}
		if m.counters != nil {
			m.counters.NetworkErrors.Add(1)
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
