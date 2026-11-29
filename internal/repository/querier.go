package repository

import (
	"context"
	"database/sql"
)

// Querier — минимальный доступ к базе только для чтения.
// Реализуется *sql.DB (тесты, обычный пул) и *database.SnapshotPool
// (боевой snapshot с горячей подменой). Репозитории snapshot зависят от
// интерфейса, чтобы подмена файла не требовала их пересоздания.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
