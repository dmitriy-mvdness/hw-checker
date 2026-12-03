package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// SnapshotInfo — что удалось узнать о файле выгрузки при проверке.
type SnapshotInfo struct {
	Students int64 // строк в students
	Groups   int64 // строк в groups
	Linked   int64 // студентов с существующей группой — то, что попадёт в индекс
	Size     int64
}

// Обязательные таблицы выгрузки
var snapshotRequiredTables = []string{
	"students", "groups", "streams", "subjects", "stream_subjects", "themes",
}

// snapshotSidecars возвращает существующие служебные файлы рядом с базой.
// В норме их нет: snapshot открывается только на чтение, а SQLite удаляет
// -wal/-shm при закрытии последнего соединения. Их наличие означает либо
// незавершённое копирование, либо выгрузку в WAL-режиме — подменять файл
// в таком состоянии нельзя: чужой горячий журнал будет применён к новой базе.
func snapshotSidecars(path string) []string {
	var found []string
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		p := path + suffix
		if _, err := os.Stat(p); err == nil {
			found = append(found, p)
		}
	}
	return found
}

// validateSnapshotFile проверяет файл ДО подмены, отдельным read-only пулом.
// Так битая выгрузка вообще не попадает в боевой путь, а окно блокировки
// запросов сжимается до close + rename + open.
func validateSnapshotFile(ctx context.Context, path string) (SnapshotInfo, error) {
	var info SnapshotInfo

	if sidecars := snapshotSidecars(path); len(sidecars) > 0 {
		return info, fmt.Errorf(
			"рядом лежат служебные файлы (%s): выгрузка должна быть одним файлом",
			strings.Join(sidecars, ", "))
	}

	fi, err := os.Stat(path)
	if err != nil {
		return info, fmt.Errorf("stat: %w", err)
	}
	info.Size = fi.Size()

	db, err := openValidationDB(path)
	if err != nil {
		return info, fmt.Errorf("open: %w", err)
	}
	defer func() { _ = db.Close() }()

	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return info, fmt.Errorf("integrity_check: %w", err)
	}
	if res != "ok" {
		return info, fmt.Errorf("integrity_check вернул %q", res)
	}

	tables, err := snapshotTables(ctx, db)
	if err != nil {
		return info, err
	}
	var missing []string
	for _, t := range snapshotRequiredTables {
		if !tables[t] {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		return info, fmt.Errorf("нет таблиц: %s", strings.Join(missing, ", "))
	}

	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM students`).Scan(&info.Students); err != nil {
		return info, fmt.Errorf("count students: %w", err)
	}
	if info.Students == 0 {
		return info, fmt.Errorf("таблица students пуста")
	}

	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "groups"`).Scan(&info.Groups); err != nil {
		return info, fmt.Errorf("count groups: %w", err)
	}

	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM students s JOIN "groups" g ON g.code = s.group_code`,
	).Scan(&info.Linked); err != nil {
		return info, fmt.Errorf("count linked students: %w", err)
	}
	if info.Linked == 0 {
		return info, fmt.Errorf("ни один студент не привязан к существующей группе")
	}

	if err := checkSnapshotForeignKeys(ctx, db); err != nil {
		return info, err
	}

	return info, nil
}

// checkSnapshotForeignKeys ищет ссылки на несуществующие строки.
// PRAGMA foreign_key_check работает независимо от foreign_keys,
// поэтому ловит сирот даже в базе, открытой только на чтение.
func checkSnapshotForeignKeys(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var problems []string
	total := 0
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64 // WITHOUT ROWID таблицы отдают NULL
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("scan foreign_key_check: %w", err)
		}
		total++
		if len(problems) < 5 {
			if rowid.Valid {
				problems = append(problems,
					fmt.Sprintf("%s(rowid=%d) → %s", table, rowid.Int64, parent))
			} else {
				problems = append(problems, fmt.Sprintf("%s → %s", table, parent))
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate foreign_key_check: %w", err)
	}
	if total == 0 {
		return nil
	}

	msg := strings.Join(problems, "; ")
	if total > len(problems) {
		msg += fmt.Sprintf(" (и ещё %d)", total-len(problems))
	}
	return fmt.Errorf("битые связи в выгрузке: %s", msg)
}

func snapshotTables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, fmt.Errorf("список таблиц: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan table name: %w", err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tables: %w", err)
	}
	return out, nil
}

func openValidationDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", buildDSN(path,
		"mode=ro",
		"_pragma=busy_timeout(5000)",
	))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
