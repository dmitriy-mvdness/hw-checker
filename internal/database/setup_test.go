package database

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	_ "modernc.org/sqlite"
)

const testSnapshotSchema = `
CREATE TABLE streams (
	code INTEGER PRIMARY KEY,
	name TEXT    NOT NULL
);
CREATE TABLE "groups" (
	code        INTEGER PRIMARY KEY,
	name        TEXT    NOT NULL,
	stream_code INTEGER NOT NULL REFERENCES streams(code)
);
CREATE TABLE subjects (
	code INTEGER PRIMARY KEY,
	name TEXT    NOT NULL
);
CREATE TABLE stream_subjects (
	stream_code  INTEGER NOT NULL REFERENCES streams(code),
	subject_code INTEGER NOT NULL REFERENCES subjects(code),
	PRIMARY KEY (stream_code, subject_code)
) WITHOUT ROWID;
CREATE TABLE students (
	code          INTEGER PRIMARY KEY,
	personal_code TEXT    NOT NULL UNIQUE,
	name          TEXT    NOT NULL,
	group_code    INTEGER NOT NULL REFERENCES "groups"(code)
);
CREATE TABLE themes (
	code         TEXT    PRIMARY KEY,
	name         TEXT    NOT NULL,
	subject_code INTEGER NOT NULL REFERENCES subjects(code),
	has_homework INTEGER NOT NULL DEFAULT 0 CHECK (has_homework IN (0, 1))
);
CREATE INDEX idx_groups_stream  ON "groups"(stream_code);
CREATE INDEX idx_students_group ON students(group_code);
CREATE INDEX idx_themes_subject ON themes(subject_code);
CREATE INDEX idx_ss_subject     ON stream_subjects(subject_code);
`

func newDebugLogger() (*zap.Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	return zap.New(core), logs
}

func writeSnapshotDB(t *testing.T, path string, students int) {
	t.Helper()

	db, err := sql.Open("sqlite", BuildDSN(path,
		"_pragma=journal_mode(DELETE)",
		"_pragma=busy_timeout(5000)",
	))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)

	_, err = db.Exec(testSnapshotSchema)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO streams (code, name) VALUES (1, 'Поток 2023')`)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO "groups" (code, name, stream_code) VALUES (10, 'ПИ-21', 1)`)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO subjects (code, name) VALUES (100, 'Математика')`)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO stream_subjects (stream_code, subject_code) VALUES (1, 100)`)
	require.NoError(t, err)

	_, err = db.Exec(`INSERT INTO themes (code, name, subject_code, has_homework) VALUES ('T-1', 'Тема 1', 100, 1)`)
	require.NoError(t, err)

	for i := 1; i <= students; i++ {
		_, err = db.Exec(
			`INSERT INTO students (code, name, personal_code, group_code) VALUES (?, ?, ?, 10)`,
			int64(i), fmt.Sprintf("Иванов%d Дмитрий", i), fmt.Sprintf("CODE-%d", i))
		require.NoError(t, err)
	}

	require.NoError(t, db.Close())
}

func execOnFile(t *testing.T, path string, statements ...string) {
	t.Helper()

	db, err := sql.Open("sqlite", BuildDSN(path, "_pragma=busy_timeout(5000)"))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)

	for _, s := range statements {
		_, err := db.Exec(s)
		require.NoError(t, err)
	}

	require.NoError(t, db.Close())
}

func newTestPool(t *testing.T, path string) *SnapshotPool {
	t.Helper()
	p, err := openSnapshot(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func poolCount(t *testing.T, p *SnapshotPool) int {
	t.Helper()
	var n int
	require.NoError(t, p.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM students`).Scan(&n))
	return n
}

func fileCount(t *testing.T, path string) int {
	t.Helper()
	db, err := openSnapshotDB(path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var n int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM students`).Scan(&n))
	return n
}

type fakeMeta struct {
	mu     sync.Mutex
	values map[string]string
	getErr error
	setErr error
}

func newFakeMeta() *fakeMeta {
	return &fakeMeta{values: make(map[string]string)}
}

func (f *fakeMeta) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", f.getErr
	}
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

type watcherFixture struct {
	w     *SnapshotWatcher
	pool  *SnapshotPool
	meta  *fakeMeta
	paths swapPaths
	logs  *observer.ObservedLogs
}

func newWatcherFixture(t *testing.T) *watcherFixture {
	t.Helper()

	live := filepath.Join(t.TempDir(), "snapshot.db")
	writeSnapshotDB(t, live, 1)

	pool := newTestPool(t, live)
	meta := newFakeMeta()
	log, logs := newDebugLogger()

	w := NewSnapshotWatcher(pool, meta, log, WatchConfig{
		Path:     live,
		Interval: time.Minute,
		Debounce: 5 * time.Millisecond,
	}, nil)

	return &watcherFixture{w: w, pool: pool, meta: meta, paths: newSwapPaths(live), logs: logs}
}
