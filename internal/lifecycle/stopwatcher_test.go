package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestStopWatcher_TriggersOnFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stop.requested")
	ctx, cancel := context.WithCancel(context.Background())
	w := NewStopWatcher(zap.NewNop(), path, cancel)
	w.interval = 10 * time.Millisecond
	go w.Start(ctx)

	require.NoError(t, os.WriteFile(path, []byte("stop"), 0o644))

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("контекст не был отменён после появления файла")
	}
	assert.NoFileExists(t, path, "файл-триггер должен быть удалён")
}

func TestStopWatcher_ExitsOnContextCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stop.requested")
	ctx, cancel := context.WithCancel(context.Background())
	w := NewStopWatcher(zap.NewNop(), path, cancel)
	w.interval = 10 * time.Millisecond
	done := make(chan struct{})
	go func() {
		w.Start(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Start не вернулся после отмены контекста")
	}
}

func TestRequestStop_CreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "stop.requested")
	require.NoError(t, RequestStop(path))
	assert.FileExists(t, path)
}

func TestClearStale_RemovesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stop.requested")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
	ClearStale(path)
	assert.NoFileExists(t, path)
}

func TestClearStale_MissingIsOK(t *testing.T) {
	path := filepath.Join(t.TempDir(), "нет-такого")
	require.NotPanics(t, func() { ClearStale(path) })
}
