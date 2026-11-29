package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type stubRT struct {
	err    error
	status int
}

func (s *stubRT) RoundTrip(*http.Request) (*http.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	st := s.status
	if st == 0 {
		st = http.StatusOK
	}
	return &http.Response{
		StatusCode: st,
		Body:       io.NopCloser(strings.NewReader("")),
		Header:     http.Header{},
	}, nil
}

func newTestMonitor() (*ConnMonitor, *stubRT, *observer.ObservedLogs, *time.Time) {
	core, logs := observer.New(zapcore.InfoLevel)
	base := &stubRT{}
	m := NewConnMonitor(base, zap.New(core))
	now := time.Date(2026, 11, 29, 22, 20, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	return m, base, logs, &now
}

func ping(t *testing.T, m *ConnMonitor) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet,
		"https://api.telegram.org/bot123:ABC/getUpdates", nil)
	require.NoError(t, err)
	resp, err := m.RoundTrip(req)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	_ = err
}

func TestConnMonitor_SingleBlipNoLog(t *testing.T) {
	m, base, logs, _ := newTestMonitor()

	base.err = errors.New("EOF")
	ping(t, m)
	base.err = nil
	ping(t, m)

	assert.Zero(t, logs.Len(), "одна случайная ошибка — не обрыв")
}

func TestConnMonitor_RecoversAfterOutage(t *testing.T) {
	m, base, logs, now := newTestMonitor()

	base.err = errors.New("EOF")
	ping(t, m)
	*now = now.Add(8 * time.Second)
	ping(t, m)
	assert.Zero(t, logs.Len(), "во время обрыва писать нечего")

	*now = now.Add(10 * time.Second)
	base.err = nil
	ping(t, m)

	entries := logs.FilterMessage("соединение с Telegram восстановлено").All()
	require.Len(t, entries, 1)
	f := entries[0].ContextMap()
	assert.Equal(t, 18*time.Second, f["downtime"], "отсчёт от первой неудачи")
	assert.EqualValues(t, 2, f["failed_requests"])
}

func TestConnMonitor_SecondOutage(t *testing.T) {
	m, base, logs, now := newTestMonitor()

	base.err = errors.New("EOF")
	ping(t, m)
	ping(t, m)
	base.err = nil
	ping(t, m)

	*now = now.Add(time.Minute)
	base.err = errors.New("connection reset")
	ping(t, m)
	ping(t, m)
	base.err = nil
	ping(t, m)

	assert.Equal(t, 2,
		logs.FilterMessage("соединение с Telegram восстановлено").Len())
}

func TestConnMonitor_IgnoresCancellation(t *testing.T) {
	m, base, logs, _ := newTestMonitor()

	base.err = fmt.Errorf("post: %w", context.Canceled)
	ping(t, m)
	ping(t, m)
	ping(t, m)
	base.err = nil
	ping(t, m)

	assert.Zero(t, logs.Len(), "остановка приложения — не обрыв связи")
}

func TestConnMonitor_HTTPErrorStatusIsAlive(t *testing.T) {
	m, base, logs, _ := newTestMonitor()

	base.err = errors.New("EOF")
	ping(t, m)
	ping(t, m)

	base.err = nil
	base.status = http.StatusInternalServerError
	ping(t, m)

	assert.Equal(t, 1,
		logs.FilterMessage("соединение с Telegram восстановлено").Len(),
		"ответ 500 всё равно означает, что сеть работает")
}

func TestConnMonitor_SteadySuccessSilent(t *testing.T) {
	m, _, logs, _ := newTestMonitor()
	for i := 0; i < 20; i++ {
		ping(t, m)
	}
	assert.Zero(t, logs.Len())
}
