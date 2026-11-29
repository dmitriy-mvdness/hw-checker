// Package repository реализует доступ к данным: чтение из snapshot.db
// (выгрузка из 1С, read-only) и чтение-запись в storage.db (данные бота).
// Репозитории не содержат бизнес-логики — только запросы.
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

// Students читает студентов из snapshot.db. Методов записи здесь нет
// намеренно: база открыта с mode=ro, а интерфейс не даёт её менять.
type Students struct {
	db Querier
}

// NewStudents создаёт репозиторий студентов.
func NewStudents(db Querier) *Students {
	return &Students{db: db}
}

// GetByPersonalCode возвращает студента по персональному коду.
//
// Возвращает:
//
//   - domain.ErrNotFound — студент с таким кодом не найден.
func (r *Students) GetByPersonalCode(ctx context.Context, personalCode string) (domain.Student, error) {
	var s domain.Student

	// LEFT JOIN: студент найдётся, даже если группа или поток в выгрузке пустые.
	// "groups" в кавычках: в новых версиях SQLite это ключевое слово.
	err := r.db.QueryRowContext(ctx,
		`SELECT s.code, s.name, s.personal_code,
		        COALESCE(g.name, ''), COALESCE(st.name, '')
		 FROM students s
		 LEFT JOIN "groups" g ON g.code = s.group_code
		 LEFT JOIN streams st ON st.code = g.stream_code
		 WHERE s.personal_code = ?`, personalCode,
	).Scan(&s.Code, &s.Name, &s.PersonalCode, &s.GroupName, &s.StreamName)

	if errors.Is(err, sql.ErrNoRows) {
		return domain.Student{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Student{}, fmt.Errorf("get student by code: %w", err)
	}

	return s, nil
}

// ListByCodes возвращает студентов по числовым кодам (для админ-инструментов).
// Отсутствующие коды просто не попадают в результат.
func (r *Students) ListByCodes(ctx context.Context, codes []int64) ([]domain.Student, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	placeholders := strings.Repeat("?,", len(codes))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(codes))
	for i, c := range codes {
		args[i] = c
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT s.code, s.name, s.personal_code,
		        COALESCE(g.name, ''), COALESCE(st.name, '')
		 FROM students s
		 LEFT JOIN "groups" g ON g.code = s.group_code
		 LEFT JOIN streams st ON st.code = g.stream_code
		 WHERE s.code IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("list students by codes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Student
	for rows.Next() {
		var s domain.Student
		if err := rows.Scan(&s.Code, &s.Name, &s.PersonalCode, &s.GroupName, &s.StreamName); err != nil {
			return nil, fmt.Errorf("scan student: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate students: %w", err)
	}
	return out, nil
}
