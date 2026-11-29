package database

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckOnce_NoIncoming(t *testing.T) {
	f := newWatcherFixture(t)
	require.NoError(t, f.w.CheckOnce(context.Background()))
	assert.Empty(t, f.meta.get(metaKeyLastSnapshotSwap))
	assert.Zero(t, f.logs.Len())
}

func TestCheckOnce_Success(t *testing.T) {
	f := newWatcherFixture(t)
	fixed := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	f.w.now = func() time.Time { return fixed }
	f.w.after = func(context.Context) (SwapStats, error) {
		return SwapStats{Students: 3, Groups: 1, NewsAdded: 2, NewsRemoved: 1}, nil
	}
	writeSnapshotDB(t, f.paths.incoming, 3)

	require.NoError(t, f.w.CheckOnce(context.Background()))

	assert.Equal(t, 3, poolCount(t, f.pool))
	assert.NoFileExists(t, f.paths.incoming)
	assert.NoFileExists(t, f.paths.old, "после успеха страховка удаляется")
	assert.Equal(t, fixed.Format(time.RFC3339), f.meta.get(metaKeyLastSnapshotSwap))

	entries := f.logs.FilterMessage("snapshot обновлён").All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.EqualValues(t, 3, fields["students"])
	assert.EqualValues(t, 2, fields["news_added"])
	assert.EqualValues(t, 1, fields["news_removed"])
}

func TestCheckOnce_DebounceWaitsForStableFile(t *testing.T) {
	f := newWatcherFixture(t)
	writeSnapshotDB(t, f.paths.incoming, 3)
	f.w.cfg.Debounce = 2 * time.Second

	done := make(chan error, 1)
	go func() { done <- f.w.CheckOnce(context.Background()) }()

	require.Eventually(t, func() bool {
		return f.logs.FilterMessage("snapshot watcher: обнаружен snapshot.db.new").Len() > 0
	}, 3*time.Second, 5*time.Millisecond)

	fh, err := os.OpenFile(f.paths.incoming, os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = fh.Write(make([]byte, 4096))
	require.NoError(t, err)
	require.NoError(t, fh.Close())

	require.NoError(t, <-done)
	assert.FileExists(t, f.paths.incoming)
	assert.Equal(t, 1, poolCount(t, f.pool), "пока файл дописывается, подмены нет")
	assert.Empty(t, f.meta.get(metaKeyLastSnapshotSwap))
	assert.Equal(t, 1,
		f.logs.FilterMessage("snapshot watcher: файл ещё копируется, жду стабилизации").Len())
}

func TestCheckOnce_BrokenIncoming(t *testing.T) {
	f := newWatcherFixture(t)
	require.NoError(t, os.WriteFile(f.paths.incoming, []byte("обрезанная выгрузка"), 0o644))

	err := f.w.CheckOnce(context.Background())
	require.Error(t, err)
	assert.NoFileExists(t, f.paths.incoming)
	assert.FileExists(t, f.paths.incoming+".broken")
	assert.NoFileExists(t, f.paths.old)
	assert.Equal(t, 1, poolCount(t, f.pool), "боевая база не тронута")
	assert.Empty(t, f.meta.get(metaKeyLastSnapshotSwap))
	assert.Equal(t, 1,
		f.logs.FilterMessage("snapshot swap провалился: выгрузка не прошла проверку").Len())
}

func TestCheckOnce_EmptyStudentsRejected(t *testing.T) {
	f := newWatcherFixture(t)
	writeSnapshotDB(t, f.paths.incoming, 0)

	require.Error(t, f.w.CheckOnce(context.Background()))
	assert.FileExists(t, f.paths.incoming+".broken")
	assert.Equal(t, 1, poolCount(t, f.pool))
}

func TestCheckOnce_AfterHookError(t *testing.T) {
	f := newWatcherFixture(t)
	f.w.after = func(context.Context) (SwapStats, error) {
		return SwapStats{}, assert.AnError
	}
	writeSnapshotDB(t, f.paths.incoming, 3)

	require.Error(t, f.w.CheckOnce(context.Background()))
	assert.Equal(t, 3, poolCount(t, f.pool), "файл валиден — назад не откатываем")
	assert.FileExists(t, f.paths.old, "страховка остаётся")
	assert.Empty(t, f.meta.get(metaKeyLastSnapshotSwap), "отметка только при полном успехе")
	assert.Equal(t, 1, f.logs.FilterMessageSnippet("индекс/новости не обновились").Len())
}

func TestCheckOnce_SidecarIncoming(t *testing.T) {
	f := newWatcherFixture(t)
	writeSnapshotDB(t, f.paths.incoming, 3)
	require.NoError(t, os.WriteFile(f.paths.incoming+"-wal", nil, 0o644))

	require.NoError(t, f.w.CheckOnce(context.Background()))
	assert.FileExists(t, f.paths.incoming)
	assert.Equal(t, 1, poolCount(t, f.pool))
	assert.Equal(t, 1, f.logs.FilterMessageSnippet("жду завершения выгрузки").Len())
}

func TestCheckOnce_SkipsWhenBusy(t *testing.T) {
	f := newWatcherFixture(t)
	writeSnapshotDB(t, f.paths.incoming, 3)

	f.w.mu.Lock()
	err := f.w.CheckOnce(context.Background())
	f.w.mu.Unlock()

	require.NoError(t, err)
	assert.FileExists(t, f.paths.incoming)
	assert.Equal(t, 1, f.logs.FilterMessage("snapshot watcher: предыдущая подмена ещё идёт, пропускаю").Len())
}

func TestCheckOnce_MetaWriteFailsIsNotFatal(t *testing.T) {
	f := newWatcherFixture(t)
	f.meta.setErr = assert.AnError
	writeSnapshotDB(t, f.paths.incoming, 3)

	require.NoError(t, f.w.CheckOnce(context.Background()))
	assert.Equal(t, 3, poolCount(t, f.pool))
	assert.Equal(t, 1, f.logs.FilterMessageSnippet("не удалось записать "+metaKeyLastSnapshotSwap).Len())
}

func TestNewSnapshotWatcher_NormalizesConfig(t *testing.T) {
	f := newWatcherFixture(t)
	log, logs := newDebugLogger()

	w := NewSnapshotWatcher(f.pool, f.meta, log, WatchConfig{
		Path:     f.paths.live,
		Interval: 5 * time.Second,
	}, nil)

	assert.Equal(t, snapshotWatchInterval, w.cfg.Interval)
	assert.Equal(t, snapshotDebounceDelay, w.cfg.Debounce)
	assert.Equal(t, 1, logs.FilterMessage("snapshot watcher: интервал слишком мал, использую 60 с").Len())
}

func TestWatcher_PrepareLogsLastSwap(t *testing.T) {
	f := newWatcherFixture(t)
	ts := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	f.meta.set(metaKeyLastSnapshotSwap, ts.Format(time.RFC3339))

	f.w.prepare(context.Background())
	assert.Equal(t, 1, f.logs.FilterMessage("snapshot: последняя горячая замена").Len())
	assert.Equal(t, 1, f.logs.FilterMessage("snapshot watcher: запланирован").Len())
}

func TestWatcher_PrepareCorruptedMeta(t *testing.T) {
	f := newWatcherFixture(t)
	f.meta.set(metaKeyLastSnapshotSwap, "не дата")
	f.w.prepare(context.Background())
	assert.Equal(t, 1, f.logs.FilterMessageSnippet(metaKeyLastSnapshotSwap+" повреждён").Len())
}

func TestWatcher_StartAndWait(t *testing.T) {
	f := newWatcherFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.w.Start(ctx)
	cancel()
	assert.True(t, f.w.Wait(context.Background()))
}

func TestWatcher_WaitTimeout(t *testing.T) {
	f := newWatcherFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.w.Start(ctx)

	wctx, wcancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer wcancel()
	assert.False(t, f.w.Wait(wctx))

	cancel()
	assert.True(t, f.w.Wait(context.Background()))
}
