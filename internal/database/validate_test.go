package database

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSnapshotFile_OK(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 3)

	info, err := validateSnapshotFile(context.Background(), p)
	require.NoError(t, err)
	assert.EqualValues(t, 3, info.Students)
	assert.EqualValues(t, 1, info.Groups)
	assert.EqualValues(t, 3, info.Linked)
	assert.True(t, info.HasLegacy)
	assert.Greater(t, info.Size, int64(0))
}

func TestValidateSnapshotFile_Garbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.db")
	require.NoError(t, os.WriteFile(p, []byte("это не база"), 0o644))
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
}

func TestValidateSnapshotFile_ZeroByte(t *testing.T) {
	p := filepath.Join(t.TempDir(), "empty.db")
	require.NoError(t, os.WriteFile(p, nil, 0o644))
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "нет таблиц")
}

func TestValidateSnapshotFile_EmptyStudents(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 0)
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "students пуста")
}

func TestValidateSnapshotFile_NoLinkedStudents(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 2)
	execOnFile(t, p, `UPDATE students SET group_code = NULL`)
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "не привязан к существующей группе")
}

func TestValidateSnapshotFile_MissingTable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 1)
	execOnFile(t, p, `DROP TABLE stream_subjects`)
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stream_subjects")
}

func TestValidateSnapshotFile_LegacyOptional(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 1)
	execOnFile(t, p, `DROP TABLE homework`)
	info, err := validateSnapshotFile(context.Background(), p)
	require.NoError(t, err, "без homework выгрузка валидна")
	assert.False(t, info.HasLegacy)
}

func TestValidateSnapshotFile_Sidecar(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 1)
	require.NoError(t, os.WriteFile(p+"-wal", nil, 0o644))
	_, err := validateSnapshotFile(context.Background(), p)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "служебные файлы")
}

func TestValidateSnapshotFile_Missing(t *testing.T) {
	_, err := validateSnapshotFile(context.Background(), filepath.Join(t.TempDir(), "нет.db"))
	require.Error(t, err)
}

func TestSnapshotSidecars(t *testing.T) {
	p := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, p, 1)
	assert.Empty(t, snapshotSidecars(p), "после закрытия соединений служебных файлов нет")

	require.NoError(t, os.WriteFile(p+"-journal", nil, 0o644))
	assert.Len(t, snapshotSidecars(p), 1)
}
