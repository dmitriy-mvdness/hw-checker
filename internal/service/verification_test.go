package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/identity"
)

func TestLoginRequestExists(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.files.loginRequestExistsFn = func(id int64) (bool, error) {
		require.Equal(t, int64(100), id)
		return true, nil
	}
	got, err := svc.LoginRequestExists(100)
	require.NoError(t, err)
	assert.True(t, got)
}

func TestGroupsForSelection(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.identity.groupsFn = func() []string { return []string{"a", "b"} }
	assert.Equal(t, []string{"a", "b"}, svc.GroupsForSelection())
}

func TestStreamForGroup(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.identity.streamForGroupFn = func(g string) string {
		if g == "2исип09-23" {
			return "ИСиП 2023"
		}
		return ""
	}
	assert.Equal(t, "ИСиП 2023", svc.StreamForGroup("2исип09-23"))
	assert.Equal(t, "", svc.StreamForGroup("нет"))
}

func TestSubmitVerificationRequest_Success(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})

	b.identity.findFn = func(first, last, group string) identity.Match {
		require.Equal(t, "Дмитрий", first)
		require.Equal(t, "Иванов", last)
		require.Equal(t, "2исип09-23", group)
		return identity.Match{
			Score: 3,
			Exact: []identity.Student{{Code: 42, FullName: "Иванов Дмитрий"}},
		}
	}
	b.identity.streamForGroupFn = func(string) string { return "ИСиП 2023" }

	var savedScore int
	var savedDuplicate bool
	var savedContent string
	b.files.saveLoginRequestFn = func(id int64, score int, duplicate bool, content string) (string, error) {
		require.Equal(t, int64(100), id)
		savedScore = score
		savedDuplicate = duplicate
		savedContent = content
		return "path", nil
	}

	res, err := svc.SubmitVerificationRequest(context.Background(), 100, VerificationData{
		FirstName: "Дмитрий",
		LastName:  "Иванов",
		Group:     "2исип09-23",
		TgName:    "Д",
		Username:  "d",
	})
	require.NoError(t, err)
	assert.Equal(t, 3, res.Score)
	assert.Equal(t, "ИСиП 2023", res.Stream)
	assert.Equal(t, 3, savedScore)
	assert.False(t, savedDuplicate, "без регистрации — не дубль")
	assert.Contains(t, savedContent, "Оценка: 3/3")
	assert.Contains(t, savedContent, "Иванов Дмитрий")
	assert.NotContains(t, savedContent, "ДУБЛЬ")
}

func TestSubmitVerificationRequest_Duplicate_Detected(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})

	b.identity.findFn = func(first, last, group string) identity.Match {
		return identity.Match{
			Score: 3,
			Exact: []identity.Student{
				{Code: 42, FullName: "Иванов Дмитрий", PersonalCode: "CODE-42"},
			},
		}
	}
	b.accounts.existsByCodeFn = func(_ context.Context, code string) (bool, error) {
		require.Equal(t, "CODE-42", code)
		return true, nil
	}

	var savedDuplicate bool
	var savedContent string
	b.files.saveLoginRequestFn = func(id int64, score int, duplicate bool, content string) (string, error) {
		savedDuplicate = duplicate
		savedContent = content
		return "path", nil
	}

	res, err := svc.SubmitVerificationRequest(context.Background(), 100, VerificationData{
		FirstName: "Дмитрий", LastName: "Иванов", Group: "Г",
	})
	require.NoError(t, err)
	assert.Equal(t, 3, res.Score)
	assert.True(t, savedDuplicate, "должен быть помечен как дубль")
	assert.Contains(t, savedContent, "ДУБЛЬ")
	assert.Contains(t, savedContent, "CODE-42")
}

func TestSubmitVerificationRequest_Score2_NoDuplicateCheck(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})

	b.identity.findFn = func(string, string, string) identity.Match {
		return identity.Match{Score: 2, FirstOnly: []identity.Student{
			{PersonalCode: "X"},
		}}
	}

	var existsCalled bool
	b.accounts.existsByCodeFn = func(_ context.Context, _ string) (bool, error) {
		existsCalled = true
		return true, nil
	}

	var savedDuplicate bool
	b.files.saveLoginRequestFn = func(_ int64, _ int, duplicate bool, _ string) (string, error) {
		savedDuplicate = duplicate
		return "path", nil
	}

	_, err := svc.SubmitVerificationRequest(context.Background(), 100, VerificationData{
		FirstName: "A", LastName: "B", Group: "g",
	})
	require.NoError(t, err)
	assert.False(t, existsCalled, "при score!=3 проверка дубля не должна запускаться")
	assert.False(t, savedDuplicate)
}

func TestSubmitVerificationRequest_Score1_StillSaves(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})

	b.identity.findFn = func(string, string, string) identity.Match {
		return identity.Match{Score: 1}
	}

	var called bool
	var savedDuplicate bool
	b.files.saveLoginRequestFn = func(id int64, score int, duplicate bool, content string) (string, error) {
		called = true
		savedDuplicate = duplicate
		assert.Equal(t, 1, score)
		return "path", nil
	}

	res, err := svc.SubmitVerificationRequest(context.Background(), 100, VerificationData{
		FirstName: "X", LastName: "Y", Group: "g",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Score)
	assert.True(t, called, "score=1 всё равно сохраняем")
	assert.False(t, savedDuplicate)
}

func TestSubmitVerificationRequest_SaveFails(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})

	b.identity.findFn = func(string, string, string) identity.Match {
		return identity.Match{Score: 2}
	}

	b.files.saveLoginRequestFn = func(int64, int, bool, string) (string, error) {
		return "", assert.AnError
	}

	_, err := svc.SubmitVerificationRequest(context.Background(), 100, VerificationData{
		FirstName: "A", LastName: "B", Group: "g",
	})
	assert.ErrorIs(t, err, assert.AnError)
}

// Регрессия: старый RequestCode должен быть удалён из сервиса.
// Проверяем, что Login/CurrentStudent всё ещё работают.
func TestLogin_StillWorks(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.students.getFn = func(_ context.Context, _ string) (domain.Student, error) {
		return domain.Student{Code: 42, Name: "X"}, nil
	}
	_, err := svc.Login(context.Background(), 100, "CODE")
	require.NoError(t, err)
}
