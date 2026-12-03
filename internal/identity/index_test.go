package identity

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE streams (
	code INTEGER PRIMARY KEY,
	name TEXT    NOT NULL
);
CREATE TABLE "groups" (
	code        INTEGER PRIMARY KEY,
	name        TEXT    NOT NULL,
	stream_code INTEGER NOT NULL REFERENCES streams(code)
);
CREATE TABLE students (
	code          INTEGER PRIMARY KEY,
	personal_code TEXT    NOT NULL UNIQUE,
	name          TEXT    NOT NULL,
	group_code    INTEGER NOT NULL REFERENCES "groups"(code)
);
CREATE INDEX idx_groups_stream  ON "groups"(stream_code);
CREATE INDEX idx_students_group ON students(group_code);
`

func newDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)

	_, err = db.Exec(schema)
	require.NoError(t, err)

	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insert(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	_, err := db.Exec(q, args...)
	require.NoError(t, err)
}

func insertTestGroup(t *testing.T, db *sql.DB, code int64, name string) {
	t.Helper()
	insert(t, db, `INSERT OR IGNORE INTO streams (code, name) VALUES (1, 'Поток')`)
	insert(t, db, `INSERT INTO "groups" (code, name, stream_code) VALUES (?, ?, 1)`, code, name)
}

func newLoadedIndex(t *testing.T, db *sql.DB) *Index {
	t.Helper()
	idx, err := Load(db, zap.NewNop())
	require.NoError(t, err)
	return idx
}

func TestNormalizeName(t *testing.T) {
	assert.Equal(t, "дмитрий", normalizeName("  Дмитрий  "))
	assert.Equal(t, "петр", normalizeName("Пётр"))
	assert.Equal(t, "иван иванов", normalizeName("Иван   Иванов"))
}

func TestGroups_PreservedAsIs(t *testing.T) {
	db := newDB(t)
	insert(t, db, `INSERT INTO streams (code, name) VALUES (1, 'ИСиП 2023')`)
	insert(t, db, `INSERT INTO "groups" (code, name, stream_code) VALUES (10, '2ИСиПо9-23', 1)`)
	insert(t, db, `INSERT INTO "groups" (code, name, stream_code) VALUES (11, '2ИСиП 09-23', 1)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'C1', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (43, 'Петров Иван', 'C2', 11)`)

	idx := newLoadedIndex(t, db)

	assert.Equal(t, []string{"2ИСиП 09-23", "2ИСиПо9-23"}, idx.Groups(),
		"имена групп должны возвращаться ровно как в БД: регистр, пробелы, дефисы — без изменений")
	assert.Equal(t, "ИСиП 2023", idx.StreamForGroup("2ИСиПо9-23"))
	assert.Equal(t, "ИСиП 2023", idx.StreamForGroup("2ИСиП 09-23"))
	assert.Equal(t, "", idx.StreamForGroup("2исипо9-23"),
		"сравнение точное: другой регистр — не та группа")
}

func TestIsValidCyrillicName(t *testing.T) {
	valid := []string{"Дмитрий", "Иванов", "Пётр", "Анна-Мария", "Иван Петров"}
	for _, s := range valid {
		assert.True(t, IsValidCyrillicName(s), s)
	}

	invalid := []string{"", "D", "Dmitry", "Д1", "1Д", "-Д", " Д ", "Д"}
	for _, s := range invalid {
		assert.False(t, IsValidCyrillicName(s), s)
	}
}

func TestLoadAndFind(t *testing.T) {
	db := newDB(t)
	insert(t, db, `INSERT INTO streams (code, name) VALUES (1, 'ИСиП 2023')`)
	insert(t, db, `INSERT INTO "groups" (code, name, stream_code) VALUES (10, '2ИСиП09-23', 1)`)
	insert(t, db, `INSERT INTO "groups" (code, name, stream_code) VALUES (11, '2ИСиП10-23', 1)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'CODE1', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (43, 'Иванов Пётр', 'CODE2', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (44, 'Сидоров Дмитрий', 'CODE3', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (45, 'Петров Иван', 'CODE4', 11)`)

	idx := newLoadedIndex(t, db)

	assert.Equal(t, 4, idx.Len())
	assert.Equal(t, []string{"2ИСиП09-23", "2ИСиП10-23"}, idx.Groups())
	assert.Equal(t, "ИСиП 2023", idx.StreamForGroup("2ИСиП09-23"))
	assert.Equal(t, "", idx.StreamForGroup("2исип09-23"), "точное сравнение, без нормализации")
	assert.Equal(t, "", idx.StreamForGroup("нет такой"))
}

func TestFind_Score3(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "2ИСиП09-23")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "ИВАНОВ", "2ИСиП09-23")

	assert.Equal(t, 3, m.Score)
	require.Len(t, m.Exact, 1)
	assert.Equal(t, int64(42), m.Exact[0].Code)
}

func TestFind_GroupIsExactMatch(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "2ИСиПо9-23")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'C', 10)`)

	idx := newLoadedIndex(t, db)

	m := idx.Find("Дмитрий", "Иванов", "2исипо9-23")
	assert.Equal(t, 1, m.Score, "другой регистр группы — не та группа, совпадений нет")

	m = idx.Find("Дмитрий", "Иванов", "2ИСиПо9-23")
	assert.Equal(t, 3, m.Score, "точное имя группы — совпадение")
}

func TestFind_Score3_MultipleMatches(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'C1', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (43, 'Иванов Дмитрий', 'C2', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "Иванов", "Г")

	assert.Equal(t, 3, m.Score)
	assert.Len(t, m.Exact, 2)
}

func TestFind_Score2_FirstOnly(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Сидоров Дмитрий', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "Иванов", "Г")

	assert.Equal(t, 2, m.Score)
	assert.Empty(t, m.Exact)
	assert.Len(t, m.FirstOnly, 1)
	assert.Empty(t, m.LastOnly)
}

func TestFind_Score2_LastOnly(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Пётр', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "Иванов", "Г")

	assert.Equal(t, 2, m.Score)
	assert.Len(t, m.LastOnly, 1)
	assert.Empty(t, m.FirstOnly)
}

func TestFind_Score2_DifferentStudents(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Сидоров Дмитрий', 'C1', 10)`)
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (43, 'Иванов Пётр', 'C2', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "Иванов", "Г")

	assert.Equal(t, 2, m.Score)
	assert.Len(t, m.FirstOnly, 1)
	assert.Len(t, m.LastOnly, 1)
}

func TestFind_Score1(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Петров Иван', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	m := idx.Find("Дмитрий", "Иванов", "Г")

	assert.Equal(t, 1, m.Score)
}

func TestLoad_SkipBadFullName(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	assert.Equal(t, 0, idx.Len())
}

func TestReload_Atomic(t *testing.T) {
	db := newDB(t)
	insertTestGroup(t, db, 10, "Г")
	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (42, 'Иванов Дмитрий', 'C', 10)`)

	idx := newLoadedIndex(t, db)
	assert.Equal(t, 1, idx.Len())

	insert(t, db, `INSERT INTO students (code, name, personal_code, group_code) VALUES (43, 'Петров Иван', 'C2', 10)`)
	require.NoError(t, idx.Reload(context.Background()))
	assert.Equal(t, 2, idx.Len())
}
