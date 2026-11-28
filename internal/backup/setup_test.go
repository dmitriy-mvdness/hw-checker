package backup

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dmitriy-mvdness/hw-checker/internal/database"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	_ "modernc.org/sqlite"
)

const testSchema = `
CREATE TABLE submissions (
	id            INTEGER  PRIMARY KEY,
	student_code  INTEGER  NOT NULL,
	theme_code    TEXT     NOT NULL,
	attempt       INTEGER  NOT NULL,
	file_path     TEXT     NOT NULL,
	original_name TEXT     NOT NULL,
	created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	review_status INTEGER  NOT NULL DEFAULT 1
);
CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name)
VALUES (42, 'T-1', 1, 'homework/G/T-1/a.pdf', 'a.pdf'),
       (42, 'T-2', 1, 'homework/G/T-2/b.pdf', 'b.pdf');
`

type fakeMeta struct {
	mu     sync.Mutex
	values map[string]string
	setErr error
}

func newFakeMeta() *fakeMeta {
	return &fakeMeta{values: make(map[string]string)}
}

func (f *fakeMeta) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[key], nil
}

func (f *fakeMeta) Set(_ context.Context, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.values[key] = value
	return nil
}

func (f *fakeMeta) get(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[key]
}

func (f *fakeMeta) set(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[key] = value
}

func (f *fakeMeta) setSetErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setErr = err
}

func newTestBackuper(t *testing.T) (*Backuper, *fakeMeta, string, *time.Time) {
	t.Helper()

	root := t.TempDir()
	uploads := filepath.Join(root, "uploads")
	require.NoError(t, os.MkdirAll(uploads, 0o755))

	dbPath := filepath.Join(root, "storage.db")

	require.NoError(t, os.WriteFile(dbPath, nil, 0o644))

	db, err := sql.Open("sqlite", database.BuildDSN(dbPath,
		"_pragma=journal_mode(WAL)",
		"_pragma=busy_timeout(5000)",
	))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	_, err = db.Exec(testSchema)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	meta := newFakeMeta()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	b := New(db, meta, zap.NewNop(), Config{
		Dir:             filepath.Join(root, "backup"),
		UploadsDir:      uploads,
		StorageDBPath:   dbPath,
		Interval:        24 * time.Hour,
		UploadsInterval: 168 * time.Hour,
		Keep:            14 * 24 * time.Hour,
		Uploads:         true,
		CleanupAccepted: true,
	})
	b.now = func() time.Time { return now }

	return b, meta, uploads, &now
}

func writeUpload(t *testing.T, root, rel, content string, mtime time.Time) string {
	t.Helper()
	abs := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
	require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
	require.NoError(t, os.Chtimes(abs, mtime, mtime))
	return abs
}

func snapshotPathAt(b *Backuper, ts time.Time) string {
	return filepath.Join(b.dbDir(), "storage-"+ts.Format("2006-01-02_15-04-05")+".db")
}

func observe(b *Backuper) *observer.ObservedLogs {
	core, logs := observer.New(zapcore.DebugLevel)
	b.log = zap.New(core)
	return logs
}

func lastFields(t *testing.T, logs *observer.ObservedLogs, msg string) map[string]any {
	t.Helper()
	entries := logs.FilterMessage(msg).All()
	require.NotEmpty(t, entries, "нет записи лога %q", msg)
	return entries[len(entries)-1].ContextMap()
}
