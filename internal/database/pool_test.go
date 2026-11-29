package database

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSnapshotPool_QueryAfterSwap(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)

	assert.Equal(t, live, pool.Path())
	assert.Equal(t, 1, poolCount(t, pool))

	writeSnapshotDB(t, sp.incoming, 3)
	require.NoError(t, pool.swapFile(context.Background(), sp, openSnapshotDB))

	assert.Equal(t, 3, poolCount(t, pool), "тот же объект пула должен читать новый файл")
	assert.FileExists(t, sp.live)
	assert.NoFileExists(t, sp.incoming)
	assert.FileExists(t, sp.old)
	assert.Equal(t, live, pool.Path())
}

func TestSnapshotPool_ConcurrentQueriesDuringSwap(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)
	sp := newSwapPaths(live)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var failures atomic.Int32

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var n int
				if err := pool.QueryRowContext(context.Background(),
					`SELECT COUNT(*) FROM students`).Scan(&n); err != nil {
					failures.Add(1)
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}

	for i := 2; i <= 5; i++ {
		writeSnapshotDB(t, sp.incoming, i)
		require.NoError(t, pool.swapFile(context.Background(), sp, openSnapshotDB))
	}

	close(stop)
	wg.Wait()

	assert.Zero(t, failures.Load(), "запросы во время подмены должны ждать гейт, а не падать")
	assert.Equal(t, 5, poolCount(t, pool))
}

func TestSnapshotPool_QueryAfterClose(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	pool := newTestPool(t, live)

	require.NoError(t, pool.Close())
	var n int
	err := pool.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM students`).Scan(&n)
	require.Error(t, err, "закрытый пул отдаёт ошибку, а не панику")
}
