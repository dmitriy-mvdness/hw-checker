package database

import (
	"context"
	"database/sql"
	"sync"
)

// SnapshotPool — доступ к snapshot.db (только чтение) с возможностью горячей
// подмены пула. Репозитории и индекс хранят этот объект, а не *sql.DB, поэтому
// после подмены файла новые данные видны всем без пересоздания зависимостей.
//
// Захват mu:
//   - RLock — на время вызова запроса (не на время итерации rows);
//   - Lock  — на время подмены файла, чтобы запросы не попали в окно,
//     когда боевого файла нет или пул закрыт.
//
// Строки, которые дочитываются после возврата из QueryContext, держат живое
// соединение старого пула: подмена ждёт их через дренаж.
//
// Инвариант: db никогда не nil. При провале отката остаётся закрытый пул —
// запросы вернут ошибку, но не паникуют.
type SnapshotPool struct {
	mu   sync.RWMutex
	db   *sql.DB
	path string
}

func newSnapshotPool(path string, db *sql.DB) *SnapshotPool {
	return &SnapshotPool{db: db, path: path}
}

// Path — путь боевого файла; не меняется при подмене.
func (p *SnapshotPool) Path() string { return p.path }

func (p *SnapshotPool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.db.QueryContext(ctx, query, args...)
}

func (p *SnapshotPool) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.db.QueryRowContext(ctx, query, args...)
}

func (p *SnapshotPool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.db.Close()
}
