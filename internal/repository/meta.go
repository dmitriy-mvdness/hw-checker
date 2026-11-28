package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Meta — key/value-таблица meta в storage.db.
type Meta struct {
	db *sql.DB
}

// NewMeta создаёт репозиторий meta поверх переданного соединения.
func NewMeta(db *sql.DB) *Meta {
	return &Meta{db: db}
}

// Get возвращает значение по ключу. Отсутствующий ключ — пустая строка без ошибки.
func (r *Meta) Get(ctx context.Context, key string) (string, error) {
	var v string
	err := r.db.QueryRowContext(ctx,
		`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("meta get %q: %w", key, err)
	}
	return v, nil
}

// Set записывает значение, перезаписывая существующее.
func (r *Meta) Set(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, key, value)
	if err != nil {
		return fmt.Errorf("meta set %q: %w", key, err)
	}
	return nil
}
