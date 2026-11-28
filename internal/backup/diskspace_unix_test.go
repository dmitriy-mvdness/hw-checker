//go:build unix

package backup

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiskFree_TempDir(t *testing.T) {
	free, err := diskFree(t.TempDir())
	require.NoError(t, err)
	assert.Greater(t, free, uint64(0), "на реальной ФС должно быть свободное место")
}

func TestDiskFree_MissingDir(t *testing.T) {
	_, err := diskFree(filepath.Join(t.TempDir(), "no-such-dir"))
	assert.Error(t, err, "несуществующий путь — ошибка, а не 0")
}
