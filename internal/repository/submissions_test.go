package repository

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

func TestSubmissions_CountByTheme_Zero(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	n, err := r.CountByTheme(newTestCtx(), 42, "T-1")
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

func TestSubmissions_CountByTheme_N(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "path1", "a.pdf")
	insertSubmission(t, db, 42, "T-1", 2, "path2", "b.pdf")
	insertSubmission(t, db, 42, "T-2", 1, "path3", "c.pdf")
	insertSubmission(t, db, 43, "T-1", 1, "path4", "d.pdf")
	r := NewSubmissions(db)
	n, err := r.CountByTheme(newTestCtx(), 42, "T-1")
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}

func TestSubmissions_Create_Success_DefaultStatus(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	id, err := r.Create(newTestCtx(), domain.Submission{
		StudentCode:  42,
		ThemeCode:    "T-1",
		Attempt:      1,
		FilePath:     "homework/G/T-1/file.pdf",
		OriginalName: "file.pdf",
	})
	require.NoError(t, err)
	assert.Greater(t, id, int64(0))

	sub, err := r.GetByID(newTestCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewSubmitted, sub.ReviewStatus,
		"новая сдача без явного статуса должна быть submitted")
}

func TestSubmissions_Create_ExplicitStatus(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	id, err := r.Create(newTestCtx(), domain.Submission{
		StudentCode:  42,
		ThemeCode:    "T-1",
		Attempt:      1,
		FilePath:     "p",
		OriginalName: "a.pdf",
		ReviewStatus: domain.ReviewRejected,
	})
	require.NoError(t, err)
	sub, err := r.GetByID(newTestCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewRejected, sub.ReviewStatus)
}

func TestSubmissions_Create_UniqueViolation(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	r := NewSubmissions(db)
	_, err := r.Create(newTestCtx(), domain.Submission{
		StudentCode: 42, ThemeCode: "T-1", Attempt: 1,
		FilePath: "p2", OriginalName: "b.pdf",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "insert submission")
}

func TestSubmissions_AttemptsByThemeCodes_Empty(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	got, err := r.AttemptsByThemeCodes(newTestCtx(), 42, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestSubmissions_AttemptsByThemeCodes_Grouping(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	insertSubmission(t, db, 42, "T-1", 2, "p2", "b.pdf")
	insertSubmission(t, db, 42, "T-3", 1, "p3", "c.pdf")
	r := NewSubmissions(db)
	got, err := r.AttemptsByThemeCodes(newTestCtx(), 42, []string{"T-1", "T-2", "T-3"})
	require.NoError(t, err)
	assert.Equal(t, 2, got["T-1"])
	assert.Equal(t, 0, got["T-2"])
	assert.Equal(t, 1, got["T-3"])
}

func TestSubmissions_LatestStatus_Empty(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	got, err := r.LatestStatusByThemeCodes(newTestCtx(), 42, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestSubmissions_LatestStatus_PicksLastAttempt(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	insertSubmission(t, db, 42, "T-1", 2, "p2", "b.pdf")
	insertSubmission(t, db, 42, "T-2", 1, "p3", "c.pdf")
	insertSubmission(t, db, 43, "T-1", 1, "p4", "d.pdf")
	r := NewSubmissions(db)

	subs, err := r.ListForReview(newTestCtx(), ReviewFilter{StudentCode: 42, ThemeCode: "T-1"})
	require.NoError(t, err)
	require.Len(t, subs, 2)
	for _, s := range subs {
		status := domain.ReviewRejected
		if s.Attempt == 2 {
			status = domain.ReviewSubmitted
		}
		require.NoError(t, r.SetReviewStatus(newTestCtx(), s.ID, status))
	}
	all, err := r.ListForReview(newTestCtx(), ReviewFilter{StudentCode: 42, ThemeCode: "T-2"})
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.NoError(t, r.SetReviewStatus(newTestCtx(), all[0].ID, domain.ReviewAccepted))

	got, err := r.LatestStatusByThemeCodes(newTestCtx(), 42, []string{"T-1", "T-2", "T-9"})
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewSubmitted, got["T-1"], "статус 2-й попытки, не 1-й")
	assert.Equal(t, domain.ReviewAccepted, got["T-2"])
	_, hasT9 := got["T-9"]
	assert.False(t, hasT9, "тем без сдач в map быть не должно")
}

func TestSubmissions_LatestStatus_AttemptBeatsCreatedAt(t *testing.T) {
	db := newStorageDB(t)
	_, err := db.Exec(`INSERT INTO submissions
		(student_code, theme_code, attempt, file_path, original_name, created_at, review_status) VALUES
		(42, 'T-1', 1, 'p1', 'a.pdf', '2026-01-05 10:00:00', 3),
		(42, 'T-1', 2, 'p2', 'b.pdf', '2026-01-01 10:00:00', 2)`)
	require.NoError(t, err)
	r := NewSubmissions(db)
	got, err := r.LatestStatusByThemeCodes(newTestCtx(), 42, []string{"T-1"})
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewRejected, got["T-1"],
		"attempt важнее created_at, даже если свежая дата у старой попытки")
}

func TestSubmissions_GetByID_NotFound(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	_, err := r.GetByID(newTestCtx(), 999)
	assert.ErrorIs(t, err, domain.ErrNotFound)
}

func TestSubmissions_GetByTheme_Latest(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	insertSubmission(t, db, 42, "T-1", 2, "p2", "b.pdf")
	r := NewSubmissions(db)
	sub, err := r.GetByTheme(newTestCtx(), 42, "T-1", 0)
	require.NoError(t, err)
	assert.Equal(t, 2, sub.Attempt)
	assert.Equal(t, "p2", sub.FilePath)
}

func TestSubmissions_GetByTheme_SpecificAttempt(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	insertSubmission(t, db, 42, "T-1", 2, "p2", "b.pdf")
	r := NewSubmissions(db)
	sub, err := r.GetByTheme(newTestCtx(), 42, "T-1", 1)
	require.NoError(t, err)
	assert.Equal(t, 1, sub.Attempt)
	assert.Equal(t, "p1", sub.FilePath)
}

func TestSubmissions_GetByTheme_NotFound(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	_, err := r.GetByTheme(newTestCtx(), 42, "T-1", 0)
	assert.ErrorIs(t, err, domain.ErrNotFound)
	_, err = r.GetByTheme(newTestCtx(), 42, "T-1", 5)
	assert.ErrorIs(t, err, domain.ErrNotFound)
}

func TestSubmissions_SetReviewStatus_OK(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	r := NewSubmissions(db)
	sub, err := r.GetByTheme(newTestCtx(), 42, "T-1", 0)
	require.NoError(t, err)

	require.NoError(t, r.SetReviewStatus(newTestCtx(), sub.ID, domain.ReviewAccepted))
	sub, err = r.GetByID(newTestCtx(), sub.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewAccepted, sub.ReviewStatus)

	require.NoError(t, r.SetReviewStatus(newTestCtx(), sub.ID, domain.ReviewRejected))
	sub, err = r.GetByID(newTestCtx(), sub.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewRejected, sub.ReviewStatus)
}

func TestSubmissions_SetReviewStatus_NotFound(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	err := r.SetReviewStatus(newTestCtx(), 999, domain.ReviewAccepted)
	assert.ErrorIs(t, err, domain.ErrNotFound)
}

func TestSubmissions_SetReviewStatus_Invalid(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	r := NewSubmissions(db)
	for _, bad := range []domain.ReviewStatus{domain.ReviewNone, 4, -1} {
		err := r.SetReviewStatus(newTestCtx(), 1, bad)
		require.Error(t, err)
		assert.NotErrorIs(t, err, domain.ErrNotFound)
	}
}

func TestSubmissions_ListForReview_Filters(t *testing.T) {
	db := newStorageDB(t)
	insertSubmission(t, db, 42, "T-1", 1, "p1", "a.pdf")
	insertSubmission(t, db, 42, "T-2", 1, "p2", "b.pdf")
	insertSubmission(t, db, 43, "T-1", 1, "p3", "c.pdf")
	r := NewSubmissions(db)
	require.NoError(t, r.SetReviewStatus(newTestCtx(), 2, domain.ReviewAccepted))

	byStatus, err := r.ListForReview(newTestCtx(), ReviewFilter{Status: domain.ReviewSubmitted})
	require.NoError(t, err)
	require.Len(t, byStatus, 2)
	assert.Equal(t, int64(1), byStatus[0].ID, "старые сверху")
	assert.Equal(t, int64(3), byStatus[1].ID)

	byStudent, err := r.ListForReview(newTestCtx(), ReviewFilter{
		StudentCode: 42, Status: domain.ReviewSubmitted,
	})
	require.NoError(t, err)
	require.Len(t, byStudent, 1)
	assert.Equal(t, "T-1", byStudent[0].ThemeCode)

	byTheme, err := r.ListForReview(newTestCtx(), ReviewFilter{ThemeCode: "T-1"})
	require.NoError(t, err)
	assert.Len(t, byTheme, 2)

	limited, err := r.ListForReview(newTestCtx(), ReviewFilter{Limit: 1})
	require.NoError(t, err)
	assert.Len(t, limited, 1)
}

func TestSubmissions_ListForReview_Empty(t *testing.T) {
	db := newStorageDB(t)
	r := NewSubmissions(db)
	got, err := r.ListForReview(newTestCtx(), ReviewFilter{})
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestSubmissions_ListForReview_ZeroLimitUnlimited(t *testing.T) {
	db := newStorageDB(t)
	for i := 1; i <= 60; i++ {
		insertSubmission(t, db, 42, "T-1", i, fmt.Sprintf("p%d", i), "a.pdf")
	}
	r := NewSubmissions(db)
	got, err := r.ListForReview(newTestCtx(), ReviewFilter{Limit: 0})
	require.NoError(t, err)
	assert.Len(t, got, 60, "0 — без ограничения, а не скрытый дефолт 50")
}
