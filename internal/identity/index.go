package identity

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

type Match struct {
	Score     int
	Exact     []Student // score == 3: совпало и имя, и фамилия
	FirstOnly []Student // score == 2: совпало только имя
	LastOnly  []Student // score == 2: совпала только фамилия
}

type Student struct {
	Code         int64
	PersonalCode string // код из 1С — для проверки дублей
	FirstName    string // нормализованное — только для сравнения в Find
	LastName     string // нормализованное — только для сравнения в Find
	FullName     string // оригинальное «Фамилия Имя» из БД — для .txt и логов
}

type indexData struct {
	byGroup       map[string][]Student // ключ — имя группы ровно как в БД, без нормализации
	groups        []string             // имена групп как в БД, отсортированы
	streamByGroup map[string]string    // имя группы как в БД -> оригинальное имя потока
	totalStudents int
}

type Index struct {
	db   *sql.DB
	log  *zap.Logger
	data atomic.Pointer[indexData]
}

func Load(db *sql.DB, log *zap.Logger) (*Index, error) {
	idx := &Index{db: db, log: log}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := idx.Reload(ctx); err != nil {
		return nil, err
	}
	return idx, nil
}

func (i *Index) Reload(ctx context.Context) error {
	data, err := i.build(ctx)
	if err != nil {
		return err
	}
	i.data.Store(data)
	if i.log != nil {
		i.log.Info("индекс студентов обновлён",
			zap.Int("students", data.totalStudents),
			zap.Int("groups", len(data.groups)),
		)
	}
	return nil
}

func (i *Index) build(ctx context.Context) (*indexData, error) {
	rows, err := i.db.QueryContext(ctx,
		`SELECT s.code, s.name, s.personal_code, g.name, COALESCE(st.name, '')
        FROM students s
        JOIN "groups" g       ON g.code = s.group_code
        LEFT JOIN streams st  ON st.code = g.stream_code`)
	if err != nil {
		return nil, fmt.Errorf("identity: query students: %w", err)
	}
	defer func() { _ = rows.Close() }()
	d := &indexData{
		byGroup:       make(map[string][]Student),
		streamByGroup: make(map[string]string),
	}
	groupsSet := make(map[string]bool)
	for rows.Next() {
		var code int64
		var fullName, personalCode, groupName, streamName string
		if err := rows.Scan(&code, &fullName, &personalCode, &groupName, &streamName); err != nil {
			return nil, fmt.Errorf("identity: scan student: %w", err)
		}
		parts := strings.Fields(fullName)
		if len(parts) < 2 {
			if i.log != nil {
				i.log.Warn("пропускаю студента: ФИО не разбирается",
					zap.Int64("code", code),
					zap.String("name", fullName),
				)
			}
			continue
		}
		last := normalizeName(parts[0])
		first := normalizeName(parts[1])
		if groupName == "" {
			continue
		}
		d.byGroup[groupName] = append(d.byGroup[groupName], Student{
			Code:         code,
			PersonalCode: personalCode,
			FirstName:    first,
			LastName:     last,
			FullName:     fullName,
		})
		if _, ok := d.streamByGroup[groupName]; !ok {
			d.streamByGroup[groupName] = streamName
		}
		groupsSet[groupName] = true
		d.totalStudents++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("identity: iterate students: %w", err)
	}

	d.groups = make([]string, 0, len(groupsSet))
	for g := range groupsSet {
		d.groups = append(d.groups, g)
	}
	sort.Strings(d.groups)
	return d, nil
}

// Find ищет совпадения по имени/фамилии внутри группы.
// group должен быть ровно тем именем, которое вернул Groups() (сравнение точное).
func (i *Index) Find(firstName, lastName, group string) Match {
	data := i.data.Load()
	if data == nil {
		return Match{Score: 1}
	}
	students := data.byGroup[group]
	if len(students) == 0 {
		return Match{Score: 1}
	}
	nf := normalizeName(firstName)
	nl := normalizeName(lastName)

	var firstOnly, lastOnly, exact []Student
	for _, s := range students {
		mf := s.FirstName == nf
		ml := s.LastName == nl
		switch {
		case mf && ml:
			exact = append(exact, s)
		case mf:
			firstOnly = append(firstOnly, s)
		case ml:
			lastOnly = append(lastOnly, s)
		}
	}
	if len(exact) > 0 {
		return Match{Score: 3, Exact: exact}
	}
	if len(firstOnly) > 0 || len(lastOnly) > 0 {
		return Match{Score: 2, FirstOnly: firstOnly, LastOnly: lastOnly}
	}
	return Match{Score: 1}
}

// Groups возвращает имена групп ровно как в БД, отсортированные.
func (i *Index) Groups() []string {
	data := i.data.Load()
	if data == nil {
		return nil
	}
	out := make([]string, len(data.groups))
	copy(out, data.groups)
	return out
}

// StreamForGroup принимает имя группы ровно как в БД (точное сравнение).
func (i *Index) StreamForGroup(group string) string {
	data := i.data.Load()
	if data == nil {
		return ""
	}
	return data.streamByGroup[group]
}

func (i *Index) Len() int {
	data := i.data.Load()
	if data == nil {
		return 0
	}
	return data.totalStudents
}

var cyrillicNameRe = regexp.MustCompile(`^[А-Яа-яЁё][А-Яа-яЁё\- ]*$`)

func IsValidCyrillicName(s string) bool {
	s = strings.TrimSpace(s)
	if len([]rune(s)) < 2 || len([]rune(s)) > 50 {
		return false
	}
	return cyrillicNameRe.MatchString(s)
}

// normalizeName используется ТОЛЬКО для сравнения имён/фамилий в Find.
// Для отображения и записи всегда используется оригинал (FullName, имена групп как в БД).
func normalizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "ё", "е")
	s = strings.Join(strings.Fields(s), " ")
	return s
}
