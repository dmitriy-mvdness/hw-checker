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

func TestPlanUploads_CountsAndSkipsTmp(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "12345", *now)
	writeUpload(t, uploads, filepath.Join("sub", "b.pdf"), "123", *now)
	writeUpload(t, uploads, filepath.Join("sub", ".tmp-1"), "xx", *now)

	plan, err := b.planUploads()
	require.NoError(t, err)
	assert.Len(t, plan.tasks, 2)
	assert.Equal(t, 2, plan.totalFiles)
	assert.EqualValues(t, 8, plan.totalSize)
	assert.EqualValues(t, 8, plan.pending)
}

func TestPlanUploads_MissingRoot(t *testing.T) {
	b, _, uploads, _ := newTestBackuper(t)
	require.NoError(t, os.RemoveAll(uploads))

	plan, err := b.planUploads()
	require.NoError(t, err)
	assert.Empty(t, plan.tasks)
	assert.Zero(t, plan.totalFiles)
}

func TestPlanUploads_SkipsAlreadyBackedUp(t *testing.T) {
	b, _, uploads, now := newTestBackuper(t)
	writeUpload(t, uploads, "a.pdf", "data", *now)
	require.NoError(t, b.Run(context.Background()))

	plan, err := b.planUploads()
	require.NoError(t, err)
	assert.Empty(t, plan.tasks)
	assert.Zero(t, plan.pending)
	assert.Equal(t, 1, plan.totalFiles)
}

func TestMtimeClose(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	assert.True(t, mtimeClose(base, base))
	assert.True(t, mtimeClose(base, base.Add(time.Second)))
	assert.True(t, mtimeClose(base, base.Add(-2*time.Second)), "допуск на FAT/exFAT")
	assert.False(t, mtimeClose(base, base.Add(3*time.Second)))
}

func TestCopyFile_MissingSource(t *testing.T) {
	dir := t.TempDir()
	err := copyFile(filepath.Join(dir, "нет.pdf"), filepath.Join(dir, "dst.pdf"), time.Now())
	assert.ErrorIs(t, err, os.ErrNotExist)
}
