// submissions.go — сдачи: таблица submissions в storage.db (чтение и запись).
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

// Submissions работает с таблицей submissions в storage.db.
type Submissions struct {
	db *sql.DB
}

// NewSubmissions создаёт репозиторий сдач.
func NewSubmissions(db *sql.DB) *Submissions {
	return &Submissions{db: db}
}

// ReviewFilter — фильтр для ListForReview. Нулевые значения — «без фильтра».
type ReviewFilter struct {
	StudentCode int64
	ThemeCode   string
	Status      domain.ReviewStatus
	Limit       int // <= 0 — без ограничения
}

const submissionCols = `id, student_code, theme_code, attempt, file_path, original_name, created_at, review_status`

type scannable interface {
	Scan(dest ...any) error
}

func scanSubmission(row scannable) (domain.Submission, error) {
	var s domain.Submission
	err := row.Scan(
		&s.ID, &s.StudentCode, &s.ThemeCode, &s.Attempt,
		&s.FilePath, &s.OriginalName, &s.CreatedAt, &s.ReviewStatus,
	)
	return s, err
}

// CountByTheme возвращает, сколько попыток уже сделано студентом по теме.
func (r *Submissions) CountByTheme(ctx context.Context, studentCode int64, themeCode string) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM submissions
		 WHERE student_code = ? AND theme_code = ?`,
		studentCode, themeCode,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count submissions: %w", err)
	}
	return n, nil
}

// Create вставляет запись о сдаче и возвращает её id.
func (r *Submissions) Create(ctx context.Context, sub domain.Submission) (int64, error) {
	status := sub.ReviewStatus
	if status == domain.ReviewNone {
		status = domain.ReviewSubmitted
	}
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name, review_status)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		sub.StudentCode, sub.ThemeCode, sub.Attempt, sub.FilePath, sub.OriginalName, status,
	)
	if err != nil {
		return 0, fmt.Errorf("insert submission: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	return id, nil
}

// AttemptsByThemeCodes возвращает map theme_code → количество попыток
// у студента по каждой теме. Одним запросом, чтобы не дёргать базу
// в цикле.
func (r *Submissions) AttemptsByThemeCodes(ctx context.Context, studentCode int64, themeCodes []string) (map[string]int, error) {
	if len(themeCodes) == 0 {
		return map[string]int{}, nil
	}
	placeholders := strings.Repeat("?,", len(themeCodes))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(themeCodes)+1)
	args = append(args, studentCode)
	for _, c := range themeCodes {
		args = append(args, c)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT theme_code, COUNT(*) FROM submissions
		 WHERE student_code = ? AND theme_code IN (`+placeholders+`)
		 GROUP BY theme_code`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("attempts by theme codes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int, len(themeCodes))
	for rows.Next() {
		var code string
		var n int
		if err := rows.Scan(&code, &n); err != nil {
			return nil, fmt.Errorf("scan attempts: %w", err)
		}
		out[code] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attempts: %w", err)
	}
	return out, nil
}

// LatestStatusByThemeCodes возвращает статус последней попытки каждой темы.
// Последняя = максимальный attempt, при равенстве — created_at, затем id.
// Тем без сдач в map нет.
func (r *Submissions) LatestStatusByThemeCodes(ctx context.Context, studentCode int64, themeCodes []string) (map[string]domain.ReviewStatus, error) {
	if len(themeCodes) == 0 {
		return map[string]domain.ReviewStatus{}, nil
	}
	placeholders := strings.Repeat("?,", len(themeCodes))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(themeCodes)+1)
	args = append(args, studentCode)
	for _, c := range themeCodes {
		args = append(args, c)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT theme_code, review_status FROM (
		     SELECT theme_code, review_status,
		            ROW_NUMBER() OVER (
		                PARTITION BY theme_code
		                ORDER BY attempt DESC, created_at DESC, id DESC
		            ) AS rn
		     FROM submissions
		     WHERE student_code = ? AND theme_code IN (`+placeholders+`)
		 ) WHERE rn = 1`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("latest status by theme codes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]domain.ReviewStatus, len(themeCodes))
	for rows.Next() {
		var code string
		var status domain.ReviewStatus
		if err := rows.Scan(&code, &status); err != nil {
			return nil, fmt.Errorf("scan latest status: %w", err)
		}
		out[code] = status
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate latest status: %w", err)
	}
	return out, nil
}

func (r *Submissions) GetByID(ctx context.Context, id int64) (domain.Submission, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+submissionCols+` FROM submissions WHERE id = ?`, id)
	s, err := scanSubmission(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Submission{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Submission{}, fmt.Errorf("get submission %d: %w", id, err)
	}
	return s, nil
}

// GetByTheme: attempt > 0 — конкретная попытка; attempt <= 0 — последняя.
func (r *Submissions) GetByTheme(ctx context.Context, studentCode int64, themeCode string, attempt int) (domain.Submission, error) {
	q := `SELECT ` + submissionCols + ` FROM submissions WHERE student_code = ? AND theme_code = ?`
	args := []any{studentCode, themeCode}
	if attempt > 0 {
		q += ` AND attempt = ?`
		args = append(args, attempt)
	} else {
		q += ` ORDER BY attempt DESC, created_at DESC, id DESC LIMIT 1`
	}
	s, err := scanSubmission(r.db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Submission{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Submission{}, fmt.Errorf("get submission (student %d, theme %s, attempt %d): %w",
			studentCode, themeCode, attempt, err)
	}
	return s, nil
}

func (r *Submissions) SetReviewStatus(ctx context.Context, id int64, status domain.ReviewStatus) error {
	if status < domain.ReviewSubmitted || status > domain.ReviewAccepted {
		return fmt.Errorf("недопустимый статус проверки: %d (ожидается 1, 2 или 3)", status)
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE submissions SET review_status = ? WHERE id = ?`, status, id)
	if err != nil {
		return fmt.Errorf("set review status %d for submission %d: %w", status, id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ListForReview — список сдач для админ-инструментов. Старые сверху (очередь проверки).
func (r *Submissions) ListForReview(ctx context.Context, f ReviewFilter) ([]domain.Submission, error) {
	q := `SELECT ` + submissionCols + ` FROM submissions`
	var conds []string
	var args []any
	if f.StudentCode != 0 {
		conds = append(conds, `student_code = ?`)
		args = append(args, f.StudentCode)
	}
	if f.ThemeCode != "" {
		conds = append(conds, `theme_code = ?`)
		args = append(args, f.ThemeCode)
	}
	if f.Status != domain.ReviewNone {
		conds = append(conds, `review_status = ?`)
		args = append(args, f.Status)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	q += ` ORDER BY created_at ASC, id ASC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list for review: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Submission
	for rows.Next() {
		s, err := scanSubmission(rows)
		if err != nil {
			return nil, fmt.Errorf("scan submission: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate submissions: %w", err)
	}
	return out, nil
}
