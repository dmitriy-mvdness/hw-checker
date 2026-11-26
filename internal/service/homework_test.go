package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

func saveOK(b *fakeBundle) (domain.Student, domain.Theme) {
	student := domain.Student{Code: 42, Name: "Иванов Иван", PersonalCode: "CODE"}
	theme := domain.Theme{Code: "T-1", Name: "Тема 1", SubjectCode: 5}
	b.accounts.getFn = func(_ context.Context, _ int64) (domain.Account, error) {
		return domain.Account{TelegramID: 100, PersonalCode: "CODE"}, nil
	}
	b.students.getFn = func(_ context.Context, _ string) (domain.Student, error) {
		return student, nil
	}
	b.homework.getThemeFn = func(_ context.Context, _ int64, _ string) (domain.Theme, error) {
		return theme, nil
	}
	return student, theme
}

func TestSubmitHomework_Success(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf", "docx"},
	})
	saveOK(b)
	b.submissions.countFn = func(_ context.Context, _ int64, _ string) (int, error) {
		return 1, nil
	}
	b.files.saveHomeworkFn = func(
		student domain.Student, theme domain.Theme, attempt int,
		originalName string, data []byte,
	) (string, error) {
		assert.Equal(t, int64(42), student.Code)
		assert.Equal(t, "T-1", theme.Code)
		assert.Equal(t, 2, attempt, "attempt должен быть count+1")
		assert.Equal(t, "hw.pdf", originalName)
		assert.Equal(t, []byte("data"), data)
		return "homework/G/T-1/file.pdf", nil
	}
	b.submissions.createFn = func(_ context.Context, sub domain.Submission) (int64, error) {
		assert.Equal(t, int64(42), sub.StudentCode)
		assert.Equal(t, "T-1", sub.ThemeCode)
		assert.Equal(t, 2, sub.Attempt)
		assert.Equal(t, "homework/G/T-1/file.pdf", sub.FilePath)
		assert.Equal(t, "hw.pdf", sub.OriginalName)
		assert.Equal(t, domain.ReviewSubmitted, sub.ReviewStatus,
			"новая сдача всегда уходит на проверку")
		return 99, nil
	}
	sub, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	require.NoError(t, err)
	assert.Equal(t, int64(99), sub.ID)
	assert.Equal(t, 2, sub.Attempt)
	assert.Equal(t, "homework/G/T-1/file.pdf", sub.FilePath)
	assert.Equal(t, domain.ReviewSubmitted, sub.ReviewStatus)
	assert.Empty(t, b.files.removedPaths)
}

func TestSubmitHomework_NotLoggedIn(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrNotFound)
	assert.Empty(t, b.submissions.createdSubs)
}

func TestSubmitHomework_ThemeNotFound(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.accounts.getFn = func(_ context.Context, _ int64) (domain.Account, error) {
		return domain.Account{TelegramID: 100, PersonalCode: "CODE"}, nil
	}
	b.students.getFn = func(_ context.Context, _ string) (domain.Student, error) {
		return domain.Student{Code: 42}, nil
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrNotFound)
	assert.Empty(t, b.submissions.createdSubs)
}

func TestSubmitHomework_BadExt(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.exe", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrBadFileType)
	assert.Empty(t, b.submissions.createdSubs)
}

func TestSubmitHomework_FileTooLarge(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("too much data here"),
	)
	assert.ErrorIs(t, err, domain.ErrFileTooLarge)
	assert.Empty(t, b.submissions.createdSubs)
}

func TestSubmitHomework_TooManyAttempts(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.submissions.countFn = func(_ context.Context, _ int64, _ string) (int, error) {
		return 3, nil
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrTooManyAttempts)
	assert.Empty(t, b.submissions.createdSubs, "запись не должна создаваться")
	assert.Empty(t, b.files.removedPaths, "файл не сохранялся — нечего удалять")
}

func TestSubmitHomework_AcceptedBlocks(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, _ []string) (map[string]domain.ReviewStatus, error) {
		return map[string]domain.ReviewStatus{"T-1": domain.ReviewAccepted}, nil
	}
	b.submissions.countFn = func(_ context.Context, _ int64, _ string) (int, error) {
		return 1, nil
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrThemeAccepted)
	assert.Empty(t, b.submissions.createdSubs)
	assert.Empty(t, b.files.removedPaths, "файл не сохранялся — нечего удалять")
}

func TestSubmitHomework_AcceptedBeatsLimit(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, _ []string) (map[string]domain.ReviewStatus, error) {
		return map[string]domain.ReviewStatus{"T-1": domain.ReviewAccepted}, nil
	}
	b.submissions.countFn = func(_ context.Context, _ int64, _ string) (int, error) {
		return 3, nil
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	assert.ErrorIs(t, err, domain.ErrThemeAccepted,
		"закрытая тема — сообщение про приняточку, а не про лимит")
}

func TestSubmitHomework_RejectedAllowsResubmit(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, _ []string) (map[string]domain.ReviewStatus, error) {
		return map[string]domain.ReviewStatus{"T-1": domain.ReviewRejected}, nil
	}
	b.submissions.countFn = func(_ context.Context, _ int64, _ string) (int, error) {
		return 1, nil
	}
	b.files.saveHomeworkFn = func(
		_ domain.Student, _ domain.Theme, attempt int, _ string, _ []byte,
	) (string, error) {
		assert.Equal(t, 2, attempt, "пересдача после rejected — следующая попытка")
		return "homework/G/T-1/file_v2.pdf", nil
	}
	sub, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	require.NoError(t, err)
	assert.Equal(t, 2, sub.Attempt)
	assert.Equal(t, domain.ReviewSubmitted, sub.ReviewStatus,
		"пересдача снова на проверке, прежний вердикт не переносится")
}

func TestSubmitHomework_RollbackOnDBError(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	const savedPath = "homework/G/T-1/file.pdf"
	b.files.saveHomeworkFn = func(
		domain.Student, domain.Theme, int, string, []byte,
	) (string, error) {
		return savedPath, nil
	}
	b.submissions.createFn = func(_ context.Context, _ domain.Submission) (int64, error) {
		return 0, assert.AnError
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("data"),
	)
	require.Error(t, err)
	assert.Equal(t, []string{savedPath}, b.files.removedPaths,
		"файл-сирота должен быть удалён")
}

func TestSubmitHomework_LegacyAcceptedBlocks(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, _ []string) (map[string]bool, error) {
		return map[string]bool{"T-1": true}, nil
	}
	_, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("x"),
	)
	assert.ErrorIs(t, err, domain.ErrThemeAccepted,
		"legacy-🟢 закрывает тему так же, как обычный accepted")
	assert.Empty(t, b.submissions.createdSubs)
	assert.Empty(t, b.files.removedPaths)
}

func TestSubmitHomework_LegacyError_StillAllows(t *testing.T) {
	svc, b := newTestService(ServiceConfig{
		MaxSubmissions: 3,
		MaxFileSize:    10 * 1024 * 1024,
		AllowedExts:    []string{"pdf"},
	})
	saveOK(b)
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, _ []string) (map[string]bool, error) {
		return nil, assert.AnError
	}
	sub, err := svc.SubmitHomework(
		context.Background(), 100, "T-1", "hw.pdf", []byte("x"),
	)
	require.NoError(t, err, "legacy-ошибка не должна блокировать сдачу")
	assert.Equal(t, 1, sub.Attempt)
}

func TestThemes_LegacyMarksAccepted(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.homework.listThemesFn = func(_ context.Context, _ int64, _ int64) ([]domain.Theme, error) {
		return []domain.Theme{
			{Code: "T-1", Name: "Тема 1", SubjectCode: 5},
			{Code: "T-2", Name: "Тема 2", SubjectCode: 5},
		}, nil
	}
	b.legacy.submittedThemeCodesFn = func(_ context.Context, code string, _ []string) (map[string]bool, error) {
		require.Equal(t, "CODE", code, "legacy должен спросить по personal_code")
		return map[string]bool{"T-1": true}, nil
	}
	themes, err := svc.Themes(context.Background(), 100, 5)
	require.NoError(t, err)
	require.Len(t, themes, 2)
	assert.Equal(t, domain.ReviewAccepted, themes[0].Status, "T-1 сдана в legacy")
	assert.Equal(t, domain.ReviewNone, themes[1].Status, "T-2 не сдана нигде")
}

func TestThemes_OwnStatusBeatsLegacy(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.homework.listThemesFn = func(_ context.Context, _ int64, _ int64) ([]domain.Theme, error) {
		return []domain.Theme{{Code: "T-1", Name: "Тема 1", SubjectCode: 5}}, nil
	}
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, _ []string) (map[string]domain.ReviewStatus, error) {
		return map[string]domain.ReviewStatus{"T-1": domain.ReviewRejected}, nil
	}
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, codes []string) (map[string]bool, error) {
		assert.Empty(t, codes, "про тему со своим вердиктом legacy спрашивать не должны")
		return map[string]bool{"T-1": true}, nil
	}
	themes, err := svc.Themes(context.Background(), 100, 5)
	require.NoError(t, err)
	require.Len(t, themes, 1)
	assert.Equal(t, domain.ReviewRejected, themes[0].Status,
		"сдал через бота после legacy — показывает статус бота, не legacy")
}

func TestTheme_LegacyMarksAccepted(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, codes []string) (map[string]bool, error) {
		require.Equal(t, []string{"T-1"}, codes)
		return map[string]bool{"T-1": true}, nil
	}
	theme, err := svc.Theme(context.Background(), 100, "T-1")
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewAccepted, theme.Status)
}

func TestTheme_StatusFromLatestAttempt(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, codes []string) (map[string]domain.ReviewStatus, error) {
		require.Equal(t, []string{"T-1"}, codes)
		return map[string]domain.ReviewStatus{"T-1": domain.ReviewSubmitted}, nil
	}
	theme, err := svc.Theme(context.Background(), 100, "T-1")
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewSubmitted, theme.Status)
}

func TestSubmissionSummaries_LegacyOnly(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.homework.listAllThemesFn = func(_ context.Context, _ int64) ([]domain.Theme, error) {
		return []domain.Theme{
			{Code: "T-1", Name: "Тема 1", SubjectCode: 5, SubjectName: "Математика"},
			{Code: "T-2", Name: "Тема 2", SubjectCode: 5, SubjectName: "Математика"},
		}, nil
	}
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, _ []string) (map[string]bool, error) {
		return map[string]bool{"T-1": true}, nil
	}
	summaries, err := svc.SubmissionSummaries(context.Background(), 100)
	require.NoError(t, err)
	require.Len(t, summaries, 2)
	assert.Equal(t, 0, summaries[0].Attempts)
	assert.Equal(t, domain.ReviewAccepted, summaries[0].Status, "T-1 сдана в legacy")
	assert.Equal(t, 0, summaries[1].Attempts)
	assert.Equal(t, domain.ReviewNone, summaries[1].Status, "T-2 не сдана нигде")
}

func TestSubmissionSummaries_StatusAndAttempts(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.homework.listAllThemesFn = func(_ context.Context, _ int64) ([]domain.Theme, error) {
		return []domain.Theme{
			{Code: "T-1", Name: "Тема 1", SubjectCode: 5, SubjectName: "Математика"},
			{Code: "T-2", Name: "Тема 2", SubjectCode: 5, SubjectName: "Математика"},
		}, nil
	}
	b.submissions.attemptsByThemeCodesFn = func(_ context.Context, _ int64, _ []string) (map[string]int, error) {
		return map[string]int{"T-1": 2, "T-2": 1}, nil
	}
	b.submissions.latestStatusFn = func(_ context.Context, _ int64, _ []string) (map[string]domain.ReviewStatus, error) {
		return map[string]domain.ReviewStatus{
			"T-1": domain.ReviewRejected,
			"T-2": domain.ReviewAccepted,
		}, nil
	}
	summaries, err := svc.SubmissionSummaries(context.Background(), 100)
	require.NoError(t, err)
	require.Len(t, summaries, 2)
	assert.Equal(t, 2, summaries[0].Attempts)
	assert.Equal(t, domain.ReviewRejected, summaries[0].Status)
	assert.Equal(t, 1, summaries[1].Attempts)
	assert.Equal(t, domain.ReviewAccepted, summaries[1].Status)
}

func TestThemes_LegacyError_StillWorks(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	saveOK(b)
	b.homework.listThemesFn = func(_ context.Context, _ int64, _ int64) ([]domain.Theme, error) {
		return []domain.Theme{{Code: "T-1", Name: "Тема 1", SubjectCode: 5}}, nil
	}
	b.legacy.submittedThemeCodesFn = func(_ context.Context, _ string, _ []string) (map[string]bool, error) {
		return nil, assert.AnError
	}
	themes, err := svc.Themes(context.Background(), 100, 5)
	require.NoError(t, err, "legacy-ошибка не должна ронять экран")
	require.Len(t, themes, 1)
	assert.Equal(t, domain.ReviewNone, themes[0].Status)
}
