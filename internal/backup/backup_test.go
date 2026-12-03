package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun_Success(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	logs := observe(b)
	writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "a.pdf"), "data", *now)

	require.NoError(t, b.Run(context.Background()))

	snap := snapshotPathAt(b, *now)
	assert.FileExists(t, snap)

	n, err := verifySnapshot(context.Background(), snap)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n, "снимок должен содержать те же сдачи")

	got, err := os.ReadFile(filepath.Join(b.uploadsDir(), "homework", "G", "T-1", "a.pdf"))
	require.NoError(t, err)
	assert.Equal(t, "data", string(got))

	assert.NotEmpty(t, meta.get(metaKeyLastDB))
	assert.NotEmpty(t, meta.get(metaKeyLastUploads))

	f := lastFields(t, logs, "backup: uploads ok")
	assert.EqualValues(t, 1, f["copied"])
	assert.EqualValues(t, 0, f["skipped"])
	assert.EqualValues(t, 4, f["bytes"])
}

func TestRun_SecondRunSkipsUnchanged(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	logs := observe(b)
	writeUpload(t, uploads, "a.pdf", "data", *now)

	require.NoError(t, b.Run(context.Background()))

	// Прошло больше и интервала БД (24ч), и интервала uploads (168ч)
	*now = now.Add(169 * time.Hour)
	require.NoError(t, b.Run(context.Background()))

	f := lastFields(t, logs, "backup: uploads ok")
	assert.EqualValues(t, 0, f["copied"], "неизменённый файл повторно не копируется")
	assert.EqualValues(t, 1, f["skipped"])

	entries, err := os.ReadDir(b.dbDir())
	require.NoError(t, err)
	assert.Len(t, entries, 2, "каждый успешный запуск (когда прошло >24ч) делает новый снимок БД")
}

func TestRun_SkipsTmpAndPreservesMtime(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	mtime := now.Add(-3 * time.Hour)
	src := writeUpload(t, uploads, "a.pdf", "data", mtime)
	writeUpload(t, uploads, ".tmp-12345", "partial", mtime)

	require.NoError(t, b.Run(context.Background()))

	dst := filepath.Join(b.uploadsDir(), "a.pdf")
	assert.FileExists(t, dst)
	assert.NoFileExists(t, filepath.Join(b.uploadsDir(), ".tmp-12345"),
		"временные файлы в бэкап не попадают")

	sfi, err := os.Stat(src)
	require.NoError(t, err)
	dfi, err := os.Stat(dst)
	require.NoError(t, err)
	assert.True(t, mtimeClose(sfi.ModTime(), dfi.ModTime()),
		"mtime копии должен совпадать с источником, иначе каждый Run копирует всё заново")
}

func TestRun_RecopiesChangedCopy(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "original", *now)
	require.NoError(t, b.Run(context.Background()))

	dst := filepath.Join(b.uploadsDir(), "a.pdf")
	require.NoError(t, os.WriteFile(dst, []byte("bad"), 0o644))

	*now = now.Add(169 * time.Hour)
	require.NoError(t, b.Run(context.Background()))

	got, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "original", string(got), "битая копия должна быть перезаписана")
}

func TestRun_UploadsDisabled(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	b.cfg.Uploads = false
	writeUpload(t, uploads, "a.pdf", "data", *now)

	require.NoError(t, b.Run(context.Background()))
	assert.NoDirExists(t, b.uploadsDir())
	assert.NotEmpty(t, meta.get(metaKeyLastDB))
	assert.Empty(t, meta.get(metaKeyLastUploads), "uploads отключены, метка не ставится")
}

func TestRun_MissingUploadsDir(t *testing.T) {
	b, meta, uploads, _ := newTestBackuper(t)
	require.NoError(t, os.RemoveAll(uploads))

	require.NoError(t, b.Run(context.Background()), "нет uploads — не ошибка")
	assert.NotEmpty(t, meta.get(metaKeyLastDB))
}

func TestRun_BusySkips(t *testing.T) {
	b, meta, _, _ := newTestBackuper(t)
	logs := observe(b)

	b.mu.Lock()
	err := b.Run(context.Background())
	b.mu.Unlock()

	require.NoError(t, err, "занятый замок — пропуск, а не ошибка")
	assert.Empty(t, meta.get(metaKeyLastDB))
	assert.Empty(t, meta.get(metaKeyLastUploads))
	assert.Equal(t, 1,
		logs.FilterMessage("backup: предыдущий запуск ещё идёт, пропускаю").Len())
}

func TestRun_CancelledContext(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "data", *now)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	assert.ErrorIs(t, b.Run(ctx), context.Canceled)
	assert.Empty(t, meta.get(metaKeyLastDB))
	assert.Empty(t, meta.get(metaKeyLastUploads))
	assert.NoDirExists(t, b.cfg.Dir, "после отмены ничего не создаётся")
}

func TestRun_BackupDirUnavailable(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "data", *now)

	require.NoError(t, os.MkdirAll(b.cfg.Dir, 0o755))
	require.NoError(t, os.WriteFile(b.dbDir(), []byte("не каталог"), 0o644))

	require.Error(t, b.Run(context.Background()))
	assert.Empty(t, meta.get(metaKeyLastDB))
	assert.Empty(t, meta.get(metaKeyLastUploads))
}

func TestRun_StoragePathMissing(t *testing.T) {
	b, meta, _, now := newTestBackuper(t)
	b.cfg.StorageDBPath = filepath.Join(t.TempDir(), "нет.db")
	err := b.Run(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stat storage")
	assert.Empty(t, meta.get(metaKeyLastDB))
	assert.Equal(t, now.Format(time.RFC3339), meta.get(metaKeyLastUploads))
}

func TestRun_MetaWriteFails(t *testing.T) {
	b, meta, _, _ := newTestBackuper(t)
	meta.setSetErr(assert.AnError)

	require.Error(t, b.Run(context.Background()))
	assert.Empty(t, meta.get(metaKeyLastDB),
		"не записали отметку — следующий запуск повторит бэкап")
	assert.Empty(t, meta.get(metaKeyLastUploads))
}

func TestSnapshotPath_UniqueWithinSameSecond(t *testing.T) {
	b, _, _, now := newTestBackuper(t)
	require.NoError(t, os.MkdirAll(b.dbDir(), 0o755))

	ts := now.Format("2006-01-02_15-04-05")
	first := b.snapshotPath(ts)
	require.NoError(t, os.WriteFile(first, []byte("x"), 0o644))

	second := b.snapshotPath(ts)
	assert.NotEqual(t, first, second, "VACUUM INTO требует несуществующий файл")
	assert.Contains(t, filepath.Base(second), "_1.db")
}

func TestVerifySnapshot_Garbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.db")
	require.NoError(t, os.WriteFile(p, []byte("это не база"), 0o644))

	_, err := verifySnapshot(context.Background(), p)
	require.Error(t, err)
}

func TestMarkBad(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	require.NoError(t, os.MkdirAll(b.dbDir(), 0o755))
	p := filepath.Join(b.dbDir(), "storage-x.db")
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))

	b.markBad(p)
	assert.NoFileExists(t, p)
	assert.FileExists(t, p+".BAD")
}

// --- Новые тесты для раздельных интервалов и очистки ---

func TestRun_DBOnly_WhenUploadsNotDue(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "a.pdf"), "data", *now)

	// uploads только что бэкапился — не пора
	meta.set(metaKeyLastUploads, now.Format(time.RFC3339))
	// БД пора (ключ не установлен)

	require.NoError(t, b.Run(context.Background()))

	// Снимок БД создан
	entries, err := os.ReadDir(filepath.Join(b.cfg.Dir, "db"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "снимок БД должен быть создан")

	// Файлы не скопированы (не пора)
	assert.NoFileExists(t, filepath.Join(b.uploadsDir(), "homework", "G", "T-1", "a.pdf"))

	// meta обновлён только для БД
	assert.NotEmpty(t, meta.get(metaKeyLastDB))
	// Метка uploads не должна была измениться, так как бэкап файлов ещё не пора
	assert.Equal(t, now.Format(time.RFC3339), meta.get(metaKeyLastUploads))
}

func TestRun_UploadsOnly_WhenDBNotDue(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "a.pdf"), "data", *now)

	// БД только что бэкапилась — не пора
	meta.set(metaKeyLastDB, now.Format(time.RFC3339))
	// uploads пора (ключ не установлен)

	require.NoError(t, b.Run(context.Background()))

	// Снимок БД НЕ создан
	entries, err := os.ReadDir(filepath.Join(b.cfg.Dir, "db"))
	require.NoError(t, err)
	assert.Empty(t, entries, "снимок БД не должен создаваться, если не пора")

	// Файлы скопированы
	assert.FileExists(t, filepath.Join(b.uploadsDir(), "homework", "G", "T-1", "a.pdf"))

	// meta обновлён только для uploads
	// Метка БД не должна была измениться, так как снимок ещё не пора
	assert.Equal(t, now.Format(time.RFC3339), meta.get(metaKeyLastDB))
	assert.NotEmpty(t, meta.get(metaKeyLastUploads))
}

func TestRun_NeitherDue(t *testing.T) {
	b, meta, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "data", *now)

	// Оба недавно бэкапились
	meta.set(metaKeyLastDB, now.Format(time.RFC3339))
	meta.set(metaKeyLastUploads, now.Format(time.RFC3339))

	require.NoError(t, b.Run(context.Background()))

	// Ничего не создано
	entries, err := os.ReadDir(filepath.Join(b.cfg.Dir, "db"))
	require.NoError(t, err)
	assert.Empty(t, entries)
	assert.NoFileExists(t, filepath.Join(b.uploadsDir(), "a.pdf"))
}

func TestCleanupAccepted_DeletesBackedUpFiles(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	accepted := writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "accepted.pdf"), "old", *now)
	rejected := writeUpload(t, uploads, filepath.Join("homework", "G", "T-2", "rejected.pdf"), "old", *now)

	old := now.Add(-10 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")

	_, err := b.db.Exec(`
		INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name, review_status, created_at)
		VALUES (42, 'T-1', 1, 'homework/G/T-1/accepted.pdf', 'accepted.pdf', 3, ?)
	`, old)
	require.NoError(t, err)

	_, err = b.db.Exec(`
		INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name, review_status, created_at)
		VALUES (43, 'T-2', 1, 'homework/G/T-2/rejected.pdf', 'rejected.pdf', 2, ?)
	`, old)
	require.NoError(t, err)

	require.NoError(t, b.Run(context.Background()))

	assert.NoFileExists(t, accepted, "принятая работа должна быть удалена из рабочей папки")
	assert.FileExists(t, filepath.Join(b.uploadsDir(), "homework", "G", "T-1", "accepted.pdf"),
		"копия принятой работы должна остаться в бэкапе")
	assert.FileExists(t, rejected, "непринятая работа не должна удаляться")
}

func TestCleanupAccepted_SkipsRecent(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	recent := writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "recent.pdf"), "new", *now)

	fresh := now.UTC().Format("2006-01-02 15:04:05")

	_, err := b.db.Exec(`
		INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name, review_status, created_at)
		VALUES (42, 'T-1', 1, 'homework/G/T-1/recent.pdf', 'recent.pdf', 3, ?)
	`, fresh)
	require.NoError(t, err)

	require.NoError(t, b.Run(context.Background()))

	assert.FileExists(t, recent, "свежая принятая работа не должна удаляться")
}

func TestCleanupAccepted_Disabled(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	b.cfg.CleanupAccepted = false

	accepted := writeUpload(t, uploads, filepath.Join("homework", "G", "T-1", "accepted.pdf"), "old", *now)
	_, err := b.db.Exec(`
		INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name, review_status, created_at)
		VALUES (42, 'T-1', 1, 'homework/G/T-1/accepted.pdf', 'accepted.pdf', 3, datetime('now', '-10 days'))
	`)
	require.NoError(t, err)

	require.NoError(t, b.Run(context.Background()))

	assert.FileExists(t, accepted, "при отключённой очистке файлы не удаляются")
}
