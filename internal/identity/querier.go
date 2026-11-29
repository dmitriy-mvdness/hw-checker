package identity

import (
	"context"
	"database/sql"
)

// Querier — доступ к snapshot только на чтение.
// Реализуется *sql.DB и *database.SnapshotPool: после горячей подмены
// файла Reload читает уже новую базу без изменения сигнатуры.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}
