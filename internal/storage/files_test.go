package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- TTL заявки на код ------------------------------------------------
//
// newFilesWithClock подменяет f.now — сдвигаем «виртуальное» время
// вместо сна реальных 30 дней. syncMtime синхронизирует mtime файла
// с виртуальными часами: LoginRequestExists сравнивает mtime с cutoff,
// без синхронизации результат зависел бы от даты запуска теста.

func newFilesWithClock(t *testing.T) (*Files, *time.Time) {
	t.Helper()
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	f := NewFiles(t.TempDir())
	f.now = func() time.Time { return now }
	return f, &now
}

func syncMtime(t *testing.T, path string, now time.Time) {
	t.Helper()
	require.NoError(t, os.Chtimes(path, now, now))
}

// Свежая заявка видна, после TTL — нет.
func TestLoginRequestExists_ExpiresAfterTTL(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	_, err := f.SaveLoginRequest(tgID, 3, false, "content")
	require.NoError(t, err)

	filePath := filepath.Join(f.base, "support", "login",
		now.Format("2006-01-02"), "3-3_tg12345.txt")
	syncMtime(t, filePath, *now)

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists, "свежая заявка должна быть видна")

	*now = now.Add(29 * 24 * time.Hour)
	exists, err = f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists, "29 дней < 30 — заявка ещё активна")

	*now = now.Add(2 * 24 * time.Hour)
	exists, err = f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.False(t, exists, "31 день > 30 — заявка протухла")
}

// Папка старше cutoff — не читаем, даже если файл свежий по mtime.
func TestLoginRequestExists_OldFolderIgnored(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	oldDate := now.Add(-100 * 24 * time.Hour)
	oldAbsDir := filepath.Join(f.base, "support", "login", oldDate.Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(oldAbsDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(oldAbsDir, "tg12345.txt"), []byte("old"), 0o644))

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.False(t, exists, "папка старше TTL — заявка не активна")
}

// Папка сегодняшняя, но mtime старый — mtime спасает от ложного «активна».
func TestLoginRequestExists_FreshFolderOldFile(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	_, err := f.SaveLoginRequest(tgID, 3, false, "content")
	require.NoError(t, err)

	filePath := filepath.Join(f.base, "support", "login",
		now.Format("2006-01-02"), "3-3_tg12345.txt")
	require.NoError(t, os.Chtimes(filePath,
		now.Add(-100*24*time.Hour), now.Add(-100*24*time.Hour)))

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.False(t, exists, "старый mtime должен игнорировать заявку")
}

func TestLoginRequestExists_NoDir(t *testing.T) {
	f := NewFiles(t.TempDir())
	exists, err := f.LoginRequestExists(999)
	require.NoError(t, err)
	assert.False(t, exists)
}

// Заявка в нескольких датовых папках — находится хотя бы одна активная.
func TestLoginRequestExists_MultipleDates(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	oldAbsDir := filepath.Join(f.base, "support", "login",
		now.Add(-100*24*time.Hour).Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(oldAbsDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(oldAbsDir, "tg12345.txt"), []byte("old"), 0o644))

	_, err := f.SaveLoginRequest(tgID, 3, false, "content")
	require.NoError(t, err)

	freshPath := filepath.Join(f.base, "support", "login",
		now.Format("2006-01-02"), "3-3_tg12345.txt")
	syncMtime(t, freshPath, *now)

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists, "свежая заявка перекрывает старую")
}

func TestSaveLoginRequest_FileNameFormat(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	relPath, err := f.SaveLoginRequest(tgID, 3, false, "content")
	require.NoError(t, err)

	want := filepath.Join("support", "login",
		now.Format("2006-01-02"), "3-3_tg12345.txt")
	assert.Equal(t, want, relPath)

	data, err := os.ReadFile(filepath.Join(f.base, relPath))
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))
}

// Дубль: суффикс _DUPLICATE в имени файла.
func TestSaveLoginRequest_DuplicateFileName(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	relPath, err := f.SaveLoginRequest(tgID, 3, true, "content")
	require.NoError(t, err)

	want := filepath.Join("support", "login",
		now.Format("2006-01-02"), "3-3_tg12345_DUPLICATE.txt")
	assert.Equal(t, want, relPath)

	data, err := os.ReadFile(filepath.Join(f.base, relPath))
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))
}

func TestSaveLoginRequest_ScoreOutOfRange(t *testing.T) {
	f, _ := newFilesWithClock(t)
	relPath, err := f.SaveLoginRequest(1, 99, false, "x")
	require.NoError(t, err)
	assert.Contains(t, relPath, "1-3_tg1.txt")
}

func TestLoginRequestExists_NewFormat(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	_, err := f.SaveLoginRequest(tgID, 2, false, "x")
	require.NoError(t, err)

	filePath := filepath.Join(f.base, "support", "login",
		now.Format("2006-01-02"), "2-3_tg12345.txt")
	syncMtime(t, filePath, *now)

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists)
}

// Дубль считается активной заявкой (блокирует повторную отправку).
func TestLoginRequestExists_DuplicateFormat(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	_, err := f.SaveLoginRequest(tgID, 3, true, "x")
	require.NoError(t, err)

	filePath := filepath.Join(f.base, "support", "login",
		now.Format("2006-01-02"), "3-3_tg12345_DUPLICATE.txt")
	syncMtime(t, filePath, *now)

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists, "дубль должен считаться активной заявкой")
}

// Старый формат tg<ID>.txt — обратная совместимость.
func TestLoginRequestExists_OldFormat(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	dir := filepath.Join(f.base, "support", "login", now.Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(dir, 0o755))
	oldFile := filepath.Join(dir, "tg12345.txt")
	require.NoError(t, os.WriteFile(oldFile, []byte("old"), 0o644))
	syncMtime(t, oldFile, *now)

	exists, err := f.LoginRequestExists(tgID)
	require.NoError(t, err)
	assert.True(t, exists)
}

// xtg12345.txt НЕ должен матчиться на tgID=12345.
func TestLoginRequestExists_NoFalsePositive(t *testing.T) {
	f, now := newFilesWithClock(t)
	dir := filepath.Join(f.base, "support", "login", now.Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(dir, 0o755))

	bad := filepath.Join(dir, "xtg12345.txt")
	require.NoError(t, os.WriteFile(bad, []byte("x"), 0o644))
	syncMtime(t, bad, *now)

	exists, err := f.LoginRequestExists(12345)
	require.NoError(t, err)
	assert.False(t, exists)
}

// RemoveLoginRequest удаляет все форматы сразу.
func TestRemoveLoginRequest_RemovesAllFormats(t *testing.T) {
	f, now := newFilesWithClock(t)
	const tgID int64 = 12345

	_, err := f.SaveLoginRequest(tgID, 3, false, "x")
	require.NoError(t, err)
	_, err = f.SaveLoginRequest(tgID, 3, true, "dup")
	require.NoError(t, err)

	oldDir := filepath.Join(f.base, "support", "login",
		now.Add(-5*24*time.Hour).Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(oldDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(oldDir, "tg12345.txt"), []byte("o"), 0o644))

	require.NoError(t, f.RemoveLoginRequest(tgID))

	dates, err := os.ReadDir(filepath.Join(f.base, "support", "login"))
	require.NoError(t, err)
	for _, d := range dates {
		if !d.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(f.base, "support", "login", d.Name()))
		require.NoError(t, err)
		for _, e := range entries {
			assert.False(t, loginFileMatches(e.Name(), tgID),
				"файл %s не должен остаться", e.Name())
		}
	}
}
