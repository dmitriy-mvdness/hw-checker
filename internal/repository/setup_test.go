package repository

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

const schemaStorage = `
CREATE TABLE accounts (
	account_id      INTEGER  PRIMARY KEY,
	user_id         INTEGER  NOT NULL UNIQUE,
	personal_code   TEXT     NOT NULL UNIQUE,
	created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE submissions (
	id            INTEGER  PRIMARY KEY,
	student_code  INTEGER  NOT NULL,
	theme_code    TEXT     NOT NULL,
	attempt       INTEGER  NOT NULL,
	file_path     TEXT     NOT NULL,
	original_name TEXT     NOT NULL,
	created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	review_status INTEGER  NOT NULL DEFAULT 1 CHECK (review_status IN (1, 2, 3)),
	UNIQUE (student_code, theme_code, attempt)
);
CREATE INDEX idx_submissions_student_theme ON submissions(student_code, theme_code);
CREATE TABLE news (
	id         INTEGER  PRIMARY KEY,
	theme_code TEXT     NOT NULL UNIQUE,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_news_created_at ON news(created_at DESC);
CREATE TABLE seen_themes (
	theme_code TEXT     PRIMARY KEY,
	seen_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

const schemaSnapshot = `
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

func newDB(t *testing.T, schema string) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", "file::memory:?cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		t.Fatalf("apply schema: %v", err)
	}

	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newStorageDB(t *testing.T) *sql.DB {
	t.Helper()
	return newDB(t, schemaStorage)
}

func newSnapshotDB(t *testing.T) *sql.DB {
	t.Helper()
	return newDB(t, schemaSnapshot)
}

func insertStudent(t *testing.T, db *sql.DB, code int64, name, personalCode string, groupCode sql.NullInt64) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO students (code, name, personal_code, group_code) VALUES (?, ?, ?, ?)`,
		code, name, personalCode, groupCode,
	)
	if err != nil {
		t.Fatalf("insert student: %v", err)
	}
}

func insertGroup(t *testing.T, db *sql.DB, code int64, name string, streamCode int64) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO "groups" (code, name, stream_code) VALUES (?, ?, ?)`,
		code, name, streamCode,
	)
	if err != nil {
		t.Fatalf("insert group: %v", err)
	}
}

func insertStream(t *testing.T, db *sql.DB, code int64, name string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO streams (code, name) VALUES (?, ?)`, code, name)
	if err != nil {
		t.Fatalf("insert stream: %v", err)
	}
}

func insertSubject(t *testing.T, db *sql.DB, code int64, name string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO subjects (code, name) VALUES (?, ?)`, code, name)
	if err != nil {
		t.Fatalf("insert subject: %v", err)
	}
}

func insertStreamSubject(t *testing.T, db *sql.DB, streamCode, subjectCode int64) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO stream_subjects (stream_code, subject_code) VALUES (?, ?)`,
		streamCode, subjectCode,
	)
	if err != nil {
		t.Fatalf("insert stream_subject: %v", err)
	}
}

func insertTheme(t *testing.T, db *sql.DB, code, name string, subjectCode int64, hasHomework bool) {
	t.Helper()
	hw := 0
	if hasHomework {
		hw = 1
	}
	_, err := db.Exec(
		`INSERT INTO themes (code, name, subject_code, has_homework) VALUES (?, ?, ?, ?)`,
		code, name, subjectCode, hw,
	)
	if err != nil {
		t.Fatalf("insert theme: %v", err)
	}
}

func insertAccount(t *testing.T, db *sql.DB, telegramID int64, personalCode string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO accounts (user_id, personal_code) VALUES (?, ?)`,
		telegramID, personalCode,
	)
	if err != nil {
		t.Fatalf("insert account: %v", err)
	}
}

func insertSubmission(t *testing.T, db *sql.DB, studentCode int64, themeCode string, attempt int, filePath, originalName string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO submissions (student_code, theme_code, attempt, file_path, original_name)
		 VALUES (?, ?, ?, ?, ?)`,
		studentCode, themeCode, attempt, filePath, originalName,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
}

func newTestCtx() context.Context {
	return context.Background()
}
