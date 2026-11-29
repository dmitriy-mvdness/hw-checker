// Package database открывает два соединения SQLite: snapshot.db
// (read-only, выгрузка из 1С) и storage.db (read-write, данные бота),
// а также прогоняет миграции storage.db при старте.
package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
	_ "modernc.org/sqlite"
)

// DB объединяет две независимые базы.
type DB struct {
	Snapshot *SnapshotPool // только чтение, выгрузка из 1С; горячая подмена
	Storage  *sql.DB       // чтение и запись, данные бота
}

// Open открывает обе базы и логирует возраст snapshot.
// При ошибке открытия storage закрывает уже открытый snapshot.
func Open(log *zap.Logger, snapshotPath, storagePath string) (*DB, error) {
	snap, err := openSnapshot(snapshotPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}

	// Полезно видеть, насколько свежие данные из 1С.
	if fi, err := os.Stat(snapshotPath); err == nil {
		log.Info("snapshot открыт (read-only)",
			zap.String("path", snapshotPath),
			zap.Time("updated_at", fi.ModTime()),
			zap.Duration("age", time.Since(fi.ModTime()).Round(time.Minute)),
		)
	}

	stor, err := openStorage(storagePath)
	if err != nil {
		_ = snap.Close()
		return nil, fmt.Errorf("storage: %w", err)
	}
	log.Info("storage открыт (read-write)", zap.String("path", storagePath))

	return &DB{Snapshot: snap, Storage: stor}, nil
}

// Close закрывает обе базы, объединяя возможные ошибки.
func (d *DB) Close() error {
	return errors.Join(d.Snapshot.Close(), d.Storage.Close())
}

// openSnapshot открывает snapshot.db строго read-only и оборачивает пул.
func openSnapshot(path string) (*SnapshotPool, error) {
	db, err := openSnapshotDB(path)
	if err != nil {
		return nil, err
	}
	return newSnapshotPool(path, db), nil
}

// openSnapshotDB открывает боевой файл read-only. Используется и при старте,
// и при горячей подмене: после Close() пула файл больше никем не держится,
// что обязательно для rename на Windows.
func openSnapshotDB(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("файл не найден (сделайте выгрузку из 1С): %w", err)
	}

	dsn := buildDSN(path,
		"mode=ro",
		"_pragma=busy_timeout(5000)",
	)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// openStorage открывает storage.db в режиме чтения-записи, создаёт
// папку при необходимости и включает WAL.
func openStorage(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	dsn := buildDSN(path,
		"_pragma=foreign_keys(1)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=busy_timeout(5000)",
	)

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// buildDSN собирает DSN для modernc.org/sqlite из пути и pragma-параметров.
func buildDSN(path string, params ...string) string {
	extra := strings.Join(params, "&")
	if strings.HasPrefix(path, "file:") {
		if strings.Contains(path, "?") {
			return path + "&" + extra
		}
		return path + "?" + extra
	}
	return "file:" + escapeDSNPath(filepath.ToSlash(path)) + "?" + extra
}

// escapeDSNPath кодирует символы, ломающие URI: пробел, '?', '#', '%'
// и управляющие. Без этого путь вида C:\Users\John Doe\... открывал не
// тот файл: '?' раньше времени начинал query, '%' — escape-префикс.
// Обычные пути (без спецсимволов) не меняются — DSN-тесты те же.
func escapeDSNPath(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		c := path[i]
		if c == '%' || c == '?' || c == '#' || c == ' ' || c < 0x20 || c == 0x7F {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
