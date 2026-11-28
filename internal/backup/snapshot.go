package backup

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/dmitriy-mvdness/hw-checker/internal/database"
	_ "modernc.org/sqlite"
)

// verifySnapshot открывает снимок read-only, гоняет integrity_check и считает
// сдачи (только для лога). Пул закрывается до возврата — иначе на Windows
// файл нельзя переименовать в .BAD.
func verifySnapshot(ctx context.Context, path string) (int64, error) {
	db, err := sql.Open("sqlite", snapshotDSN(path))
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)

	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return 0, fmt.Errorf("integrity_check: %w", err)
	}
	if res != "ok" {
		return 0, fmt.Errorf("integrity_check: %s", res)
	}

	var n int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM submissions").Scan(&n); err != nil {
		return 0, fmt.Errorf("count submissions: %w", err)
	}
	return n, nil
}

// snapshotDSN собирает DSN для read-only открытия снимка.
func snapshotDSN(path string) string {
	return database.BuildDSN(path, "mode=ro", "_pragma=busy_timeout(5000)")
}
