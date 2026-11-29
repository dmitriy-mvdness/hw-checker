package database

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSwapFile_MovesFilesAndKeepsOld(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)

	writeSnapshotDB(t, sp.incoming, 4)
	require.NoError(t, pool.swapFile(context.Background(), sp, openSnapshotDB))

	assert.Equal(t, 4, fileCount(t, sp.live))
	assert.Equal(t, 1, fileCount(t, sp.old), "страховка обязана содержать прежние данные")
	assert.NoFileExists(t, sp.incoming)
}

func TestSwapFile_RollbackOnOpenFailure(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)
	writeSnapshotDB(t, sp.incoming, 4)

	calls := 0
	opener := func(path string) (*sql.DB, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("отказ открытия")
		}
		return openSnapshotDB(path)
	}

	err := pool.swapFile(context.Background(), sp, opener)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "open:")

	assert.Equal(t, 1, fileCount(t, sp.live), "боевой файл возвращён на место")
	assert.NoFileExists(t, sp.old)
	assert.NoFileExists(t, sp.incoming)
	assert.FileExists(t, sp.incoming+".broken")
	assert.Equal(t, 1, poolCount(t, pool), "пул снова работает на старой базе")
}

func TestSwapFile_MissingIncoming(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)

	err := pool.swapFile(context.Background(), sp, openSnapshotDB)
	require.Error(t, err)
	assert.FileExists(t, sp.live)
	assert.NoFileExists(t, sp.old)
	assert.Equal(t, 1, poolCount(t, pool))
}

func TestSwapFile_RefusesLiveSidecars(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)
	writeSnapshotDB(t, sp.incoming, 4)
	require.NoError(t, os.WriteFile(sp.live+"-shm", nil, 0o644))

	err := pool.swapFile(context.Background(), sp, openSnapshotDB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "подмена отменена")
	assert.FileExists(t, sp.incoming, "кандидат остаётся до следующего тика")
	assert.Equal(t, 1, poolCount(t, pool))
}

func TestBrokenPath_Unique(t *testing.T) {
	incoming := filepath.Join(t.TempDir(), "snapshot.db.new")
	first := brokenPath(incoming)
	assert.Equal(t, incoming+".broken", first)

	require.NoError(t, os.WriteFile(first, []byte("x"), 0o644))
	second := brokenPath(incoming)
	assert.NotEqual(t, first, second)
	assert.Contains(t, filepath.Base(second), ".broken.")
}

func TestDrainAndClose_WaitsForRows(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 2)
	db, err := openSnapshotDB(live)
	require.NoError(t, err)

	rows, err := db.QueryContext(context.Background(), `SELECT code FROM students`)
	require.NoError(t, err)
	require.True(t, rows.Next())

	done := make(chan error, 1)
	go func() { done <- drainAndClose(context.Background(), db, 3*time.Second) }()

	select {
	case <-done:
		t.Fatal("дренаж вернулся, пока rows дочитываются")
	case <-time.After(100 * time.Millisecond):
	}

	require.NoError(t, rows.Close())
	require.NoError(t, <-done)
}

func TestDrainAndClose_Timeout(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 2)
	db, err := openSnapshotDB(live)
	require.NoError(t, err)

	rows, err := db.QueryContext(context.Background(), `SELECT code FROM students`)
	require.NoError(t, err)
	require.True(t, rows.Next())

	err = drainAndClose(context.Background(), db, 50*time.Millisecond)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "не дождались")

	require.NoError(t, rows.Close())
}

func TestRenameWithRetry_MissingSource(t *testing.T) {
	dir := t.TempDir()
	err := renameWithRetry(context.Background(),
		filepath.Join(dir, "нет.db"), filepath.Join(dir, "to.db"))
	require.Error(t, err)
	assert.True(t, os.IsNotExist(err), "отсутствующий файл не ретраим")
}

func TestRemoveWithRetry_MissingIsOK(t *testing.T) {
	require.NoError(t, removeWithRetry(context.Background(), filepath.Join(t.TempDir(), "нет.db")))
}

func TestSleepCtx(t *testing.T) {
	assert.True(t, sleepCtx(context.Background(), time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.False(t, sleepCtx(ctx, time.Hour))
}
