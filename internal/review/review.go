package review

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/dmitriy-mvdness/hw-checker/internal/config"
	"github.com/dmitriy-mvdness/hw-checker/internal/database"
	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/repository"
)

const setUsage = `Отметка проверки сдачи (админ).

Использование:
  hw-checker review --submission 42 --status accepted
  hw-checker review --code CODE1 --theme T-1 --status rejected [--attempt 2]

Статусы: submitted (1) — на проверке, rejected (2) — пересдать, accepted (3) — принято.
Без --attempt отмечается последняя попытка.
Очередь на проверку: hw-checker review list --status submitted
`

const listUsage = `Список сдач для проверки (TSV, старые сверху).

Колонки: ID, STATUS, ATTEMPT, STUDENT_CODE, PERSONAL_CODE, STUDENT_NAME,
GROUP_NAME, SUBJECT_NAME, THEME, THEME_NAME, CREATED_AT, FILE.

Использование:
  hw-checker review list [--status submitted] [--code CODE1] [--theme T-1] [--limit 50]

--limit 0 — без ограничения (вся очередь).
FILE — путь относительно UPLOADS_DIR (по умолчанию data/uploads).
Без --status показываются все статусы.
`

// Run — точка входа CLI: hw-checker review ... / hw-checker review list ...
func Run(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "list" {
		return runList(args[1:], out)
	}
	return runSet(args, out)
}

type setOptions struct {
	submissionID int64
	code         string
	theme        string
	attempt      int
	status       domain.ReviewStatus
}

func parseSetArgs(args []string) (setOptions, error) {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	id := fs.Int64("submission", 0, "id сдачи")
	code := fs.String("code", "", "персональный код пользователя")
	theme := fs.String("theme", "", "код темы")
	attempt := fs.Int("attempt", 0, "номер попытки (0 — последняя)")
	statusStr := fs.String("status", "", "submitted|rejected|accepted или 1|2|3")
	if err := fs.Parse(args); err != nil {
		return setOptions{}, err
	}
	if fs.NArg() > 0 {
		return setOptions{}, fmt.Errorf("лишние аргументы: %s", strings.Join(fs.Args(), " "))
	}

	byID := *id > 0
	byCode := *code != "" || *theme != ""
	switch {
	case *id < 0:
		return setOptions{}, errors.New("--submission должен быть >= 1")
	case byID && byCode:
		return setOptions{}, errors.New("--submission и --code/--theme одновременно нельзя")
	case !byID && !byCode:
		return setOptions{}, errors.New("укажи --submission или пару --code + --theme")
	case byCode && (*code == "" || *theme == ""):
		return setOptions{}, errors.New("--code и --theme должны быть вместе")
	case byID && *attempt != 0:
		return setOptions{}, errors.New("--attempt работает только с --code + --theme")
	case *attempt < 0:
		return setOptions{}, errors.New("--attempt должен быть >= 0")
	}
	if strings.TrimSpace(*statusStr) == "" {
		return setOptions{}, errors.New("--status обязателен: submitted|rejected|accepted (или 1|2|3)")
	}
	status, err := domain.ParseReviewStatus(*statusStr)
	if err != nil {
		return setOptions{}, err
	}
	return setOptions{
		submissionID: *id,
		code:         *code,
		theme:        *theme,
		attempt:      *attempt,
		status:       status,
	}, nil
}

func runSet(args []string, out io.Writer) error {
	if len(args) == 0 {
		_, _ = fmt.Fprint(out, setUsage)
		return nil
	}
	opts, err := parseSetArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprint(out, setUsage)
		return nil
	}
	if err != nil {
		return err
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	subs := repository.NewSubmissions(db.Storage)
	var sub domain.Submission
	if opts.submissionID > 0 {
		sub, err = subs.GetByID(ctx, opts.submissionID)
		if errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("сдача #%d не найдена", opts.submissionID)
		}
	} else {
		student, serr := repository.NewStudents(db.Snapshot).GetByPersonalCode(ctx, opts.code)
		if errors.Is(serr, domain.ErrNotFound) {
			return fmt.Errorf("пользователь с кодом %q не найден в выгрузке", opts.code)
		}
		if serr != nil {
			return serr
		}
		sub, err = subs.GetByTheme(ctx, student.Code, opts.theme, opts.attempt)
		if errors.Is(err, domain.ErrNotFound) {
			if opts.attempt > 0 {
				return fmt.Errorf("сдача не найдена: код %q, тема %q, попытка %d",
					opts.code, opts.theme, opts.attempt)
			}
			return fmt.Errorf("сдача не найдена: код %q, тема %q (последняя попытка); "+
				"если работа сдана только в старой системе, записи в базе нет", opts.code, opts.theme)
		}
	}
	if err != nil {
		return err
	}

	if err := subs.SetReviewStatus(ctx, sub.ID, opts.status); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "OK #%d: тема %s, попытка %d: %s → %s\n",
		sub.ID, sub.ThemeCode, sub.Attempt, sub.ReviewStatus, opts.status)
	return nil
}

type listOptions struct {
	code   string
	theme  string
	status domain.ReviewStatus
	limit  int
}

func parseListArgs(args []string) (listOptions, error) {
	fs := flag.NewFlagSet("review list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	code := fs.String("code", "", "персональный код пользователя")
	theme := fs.String("theme", "", "код темы")
	statusStr := fs.String("status", "", "фильтр: submitted|rejected|accepted")
	limit := fs.Int("limit", 50, "максимум строк")
	if err := fs.Parse(args); err != nil {
		return listOptions{}, err
	}
	if fs.NArg() > 0 {
		return listOptions{}, fmt.Errorf("лишние аргументы: %s", strings.Join(fs.Args(), " "))
	}
	if *limit < 0 {
		return listOptions{}, errors.New("--limit должен быть >= 1 или 0 — без ограничения")
	}
	status := domain.ReviewNone
	if strings.TrimSpace(*statusStr) != "" {
		var err error
		status, err = domain.ParseReviewStatus(*statusStr)
		if err != nil {
			return listOptions{}, err
		}
	}
	return listOptions{code: *code, theme: *theme, status: status, limit: *limit}, nil
}

func runList(args []string, out io.Writer) error {
	opts, err := parseListArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprint(out, listUsage)
		return nil
	}
	if err != nil {
		return err
	}

	db, err := openDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	filter := repository.ReviewFilter{
		ThemeCode: opts.theme,
		Status:    opts.status,
		Limit:     opts.limit,
	}
	if opts.code != "" {
		student, serr := repository.NewStudents(db.Snapshot).GetByPersonalCode(ctx, opts.code)
		if errors.Is(serr, domain.ErrNotFound) {
			return fmt.Errorf("пользователь с кодом %q не найден в выгрузке", opts.code)
		}
		if serr != nil {
			return serr
		}
		filter.StudentCode = student.Code
	}

	subs, err := repository.NewSubmissions(db.Storage).ListForReview(ctx, filter)
	if err != nil {
		return err
	}
	rows, err := enrichRows(ctx, db, subs)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintln(out, "ID\tSTATUS\tATTEMPT\tSTUDENT_CODE\tPERSONAL_CODE\tSTUDENT_NAME\t"+
		"GROUP_NAME\tSUBJECT_NAME\tTHEME\tTHEME_NAME\tCREATED_AT\tFILE")
	for _, s := range rows {
		_, _ = fmt.Fprintf(out, "%d\t%s\t%d\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			s.ID, s.ReviewStatus, s.Attempt, s.StudentCode,
			tsvField(s.PersonalCode), tsvField(s.StudentName),
			tsvField(s.GroupName), tsvField(s.SubjectName),
			tsvField(s.ThemeCode), tsvField(s.ThemeName),
			s.CreatedAt.Format("2006-01-02 15:04:05"), tsvField(s.FilePath))
	}
	return nil
}

// openDB открывает обе базы по конфигу из .env/окружения. Токен не нужен.
// Миграции прогоняются и здесь: CLI работает даже если бот ещё не
// перезапускался после обновления (колонка review_status уже есть).
func openDB() (*database.DB, error) {
	cfg := config.Load()
	if cfg.Database.SnapshotPath == "" || cfg.Database.StoragePath == "" {
		return nil, errors.New("пути к базам не заданы (SNAPSHOT_DB_PATH / STORAGE_DB_PATH)")
	}
	log := zap.NewNop()
	if err := database.RunMigrations(log, cfg.Database.StoragePath); err != nil {
		return nil, fmt.Errorf("миграции: %w", err)
	}
	return database.Open(log, cfg.Database.SnapshotPath, cfg.Database.StoragePath)
}

// listRow — сдача, обогащённая именами из snapshot для админ-списка.
type listRow struct {
	domain.Submission
	PersonalCode string
	StudentName  string
	GroupName    string
	SubjectName  string
	ThemeName    string
}

// enrichRows подтягивает имена студентов/групп/предметов/тем из snapshot
// двумя батч-запросами. Пропавшие из выгрузки сущности не роняют список:
// имена остаются пустыми, скрипт покажет коды.
func enrichRows(ctx context.Context, db *database.DB, subs []domain.Submission) ([]listRow, error) {
	studentSet := make(map[int64]bool)
	themeSet := make(map[string]bool)
	var studentCodes []int64
	var themeCodes []string
	for _, s := range subs {
		if !studentSet[s.StudentCode] {
			studentSet[s.StudentCode] = true
			studentCodes = append(studentCodes, s.StudentCode)
		}
		if !themeSet[s.ThemeCode] {
			themeSet[s.ThemeCode] = true
			themeCodes = append(themeCodes, s.ThemeCode)
		}
	}

	students, err := repository.NewStudents(db.Snapshot).ListByCodes(ctx, studentCodes)
	if err != nil {
		return nil, err
	}
	themes, err := repository.NewHomework(db.Snapshot).ThemesByCodes(ctx, themeCodes)
	if err != nil {
		return nil, err
	}
	byStudent := make(map[int64]domain.Student, len(students))
	for _, st := range students {
		byStudent[st.Code] = st
	}
	byTheme := make(map[string]domain.Theme, len(themes))
	for _, t := range themes {
		byTheme[t.Code] = t
	}

	rows := make([]listRow, 0, len(subs))
	for _, s := range subs {
		r := listRow{Submission: s}
		if st, ok := byStudent[s.StudentCode]; ok {
			r.PersonalCode = st.PersonalCode
			r.StudentName = st.Name
			r.GroupName = st.GroupName
		}
		if t, ok := byTheme[s.ThemeCode]; ok {
			r.ThemeName = t.Name
			r.SubjectName = t.SubjectName
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// tsvField защищает TSV от табов и переносов строк внутри значений.
func tsvField(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
