package database

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecoverSnapshot_LivePresent(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)
	log, logs := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.Zero(t, logs.Len())
	assert.Equal(t, 1, fileCount(t, live))
}

func TestRecoverSnapshot_KeepsOldAsSafety(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 3)
	writeSnapshotDB(t, live+".old", 1)
	log, logs := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.FileExists(t, live+".old", "страховку не удаляем: пусть лежит до следующей успешной замены")
	assert.Equal(t, 3, fileCount(t, live))
	assert.Equal(t, 1, logs.FilterMessageSnippet("найден .old после сбоя").Len())
}

func TestRecoverSnapshot_RestoresFromOld(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live+".old", 2)
	log, logs := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.FileExists(t, live)
	assert.NoFileExists(t, live+".old")
	assert.Equal(t, 2, fileCount(t, live))
	assert.Equal(t, 1, logs.FilterMessage("восстановлен snapshot.db из .old после сбоя").Len())
}

func TestRecoverSnapshot_RestoresFromNew(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live+".new", 5)
	log, logs := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.FileExists(t, live)
	assert.NoFileExists(t, live+".new")
	assert.Equal(t, 5, fileCount(t, live))
	assert.Equal(t, 1, logs.FilterMessage("восстановлен snapshot.db из .new после сбоя").Len())
}

func TestRecoverSnapshot_InvalidNewLeftAsIs(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	require.NoError(t, os.WriteFile(live+".new", []byte("мусор"), 0o644))
	log, logs := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.NoFileExists(t, live)
	assert.FileExists(t, live+".new")
	assert.Equal(t, 1, logs.FilterMessageSnippet("не прошёл проверку").Len())
}

func TestRecoverSnapshot_NothingToDo(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	log, logs := newDebugLogger()
	require.NoError(t, RecoverSnapshot(log, live))
	assert.NoFileExists(t, live)
	assert.Zero(t, logs.Len())
}

func TestRecoverSnapshot_BrokenUntouched(t *testing.T) {
	live := filepath.Join(t.TempDir(), "snapshot.db")
	broken := live + ".new.broken"
	require.NoError(t, os.WriteFile(broken, []byte("x"), 0o644))
	log, _ := newDebugLogger()

	require.NoError(t, RecoverSnapshot(log, live))
	assert.NoFileExists(t, live)
	assert.FileExists(t, broken, "отбракованные файлы смотрит админ")
}
