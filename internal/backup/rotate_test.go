package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeSnapshot(t *testing.T, b *Backuper, name string, age time.Duration) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(b.dbDir(), 0o755))
	p := filepath.Join(b.dbDir(), name)
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o644))
	mt := b.now().Add(-age)
	require.NoError(t, os.Chtimes(p, mt, mt))
	return p
}

func TestRotate_DeletesOldKeepsFresh(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	old := makeSnapshot(t, b, "storage-2026-10-01_12-00-00.db", 40*24*time.Hour)
	bad := makeSnapshot(t, b, "storage-2026-10-02_12-00-00.db.BAD", 40*24*time.Hour)
	fresh := makeSnapshot(t, b, "storage-2026-11-27_12-00-00.db", 24*time.Hour)
	other := makeSnapshot(t, b, "notes.txt", 100*24*time.Hour)

	require.NoError(t, b.rotate())

	assert.NoFileExists(t, old)
	assert.NoFileExists(t, bad)
	assert.FileExists(t, fresh)
	assert.FileExists(t, other, "чужие файлы ротация не трогает")
}

func TestRotate_AlwaysKeepsNewestValid(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	older := makeSnapshot(t, b, "storage-2026-09-01_12-00-00.db", 60*24*time.Hour)
	newest := makeSnapshot(t, b, "storage-2026-09-02_12-00-00.db", 59*24*time.Hour)

	require.NoError(t, b.rotate())

	assert.NoFileExists(t, older)
	assert.FileExists(t, newest,
		"после простоя дольше Keep последний снимок обязан выжить")
}

func TestRotate_NewestBadIsNotProtected(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	good := makeSnapshot(t, b, "storage-2026-09-01_12-00-00.db", 60*24*time.Hour)
	bad := makeSnapshot(t, b, "storage-2026-09-02_12-00-00.db.BAD", 59*24*time.Hour)

	require.NoError(t, b.rotate())

	assert.FileExists(t, good, "защищается самый свежий ВАЛИДНЫЙ, а не .BAD")
	assert.NoFileExists(t, bad)
}

func TestRotate_ZeroKeepDisables(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	b.cfg.Keep = 0
	old := makeSnapshot(t, b, "storage-2026-01-01_12-00-00.db", 300*24*time.Hour)

	require.NoError(t, b.rotate())
	assert.FileExists(t, old)
}

func TestRotate_NoDir(t *testing.T) {
	b, _, _, _ := newTestBackuper(t)
	require.Error(t, b.rotate(), "нет каталога — ошибка, Run залогирует Warn")
}
