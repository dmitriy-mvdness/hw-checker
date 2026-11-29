// Package service содержит бизнес-логику бота: вход по коду, сдача ДЗ,
// обращения в поддержку, синхронизация новостей, верификация при
// запросе кода. Сервис работает через интерфейсы репозиториев.
package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/identity"
)

// maxCodeLen отсекает заведомо неверный ввод, не обращаясь к базе.
const maxCodeLen = 32

// ServiceConfig — лимиты и правила, которые сервис получает из конфига.
type ServiceConfig struct {
	MaxSubmissions int
	MaxFileSize    int64
	AllowedExts    []string
}

// VerificationData — данные анкеты «Запрос кода», введённые студентом.
type VerificationData struct {
	FirstName string
	LastName  string
	Group     string
	TgName    string
	Username  string
}

// VerificationResult — результат верификации.
type VerificationResult struct {
	Score  int
	Stream string
	Match  identity.Match
}

// Service связывает репозитории, файловое хранилище и конфиг.
type Service struct {
	accounts    AccountRepository
	students    StudentRepository
	homework    HomeworkRepository
	legacy      LegacySubmissionRepository
	submissions SubmissionRepository
	news        NewsRepository
	files       FileStorage
	identity    IdentityIndex

	loginLimiter LoginLimiter

	log *zap.Logger

	maxSubmissions int
	maxFileSize    int64

	allowedExts map[string]bool
}

// New собирает сервис и нормализует список разрешённых расширений.
func New(
	accounts AccountRepository,
	students StudentRepository,
	homework HomeworkRepository,
	legacy LegacySubmissionRepository,
	submissions SubmissionRepository,
	news NewsRepository,
	files FileStorage,
	identityIdx IdentityIndex,
	loginLimiter LoginLimiter,
	log *zap.Logger,
	cfg ServiceConfig,
) *Service {
	exts := make(map[string]bool, len(cfg.AllowedExts))
	for _, e := range cfg.AllowedExts {
		exts[strings.ToLower(strings.TrimPrefix(e, "."))] = true
	}
	return &Service{
		accounts:       accounts,
		students:       students,
		homework:       homework,
		legacy:         legacy,
		submissions:    submissions,
		news:           news,
		files:          files,
		identity:       identityIdx,
		loginLimiter:   loginLimiter,
		log:            log,
		maxSubmissions: cfg.MaxSubmissions,
		maxFileSize:    cfg.MaxFileSize,
		allowedExts:    exts,
	}
}

// MaxFileSize возвращает размер одного файла в байтах.
func (s *Service) MaxFileSize() int64 { return s.maxFileSize }

// MaxFileSizeMB возвращает лимит размера файла в мегабайтах.
func (s *Service) MaxFileSizeMB() int64 {
	return s.maxFileSize / (1024 * 1024)
}

// AllowedExtsDisplay возвращает список разрешённых расширений строкой.
func (s *Service) AllowedExtsDisplay() string {
	exts := make([]string, 0, len(s.allowedExts))
	for ext := range s.allowedExts {
		exts = append(exts, ext)
	}
	sort.Strings(exts)
	return strings.Join(exts, ", ")
}

// MaxSubmissions возвращает лимит попыток на тему.
func (s *Service) MaxSubmissions() int { return s.maxSubmissions }

// ValidateExt проверяет расширение файла по белому списку.
func (s *Service) ValidateExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	ext = strings.TrimPrefix(ext, ".")
	return s.allowedExts[ext]
}

// SubmissionCount возвращает, сколько попыток студент уже сделал по теме.
func (s *Service) SubmissionCount(ctx context.Context, userID int64, themeCode string) (int, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return 0, err
	}
	return s.submissions.CountByTheme(ctx, student.Code, themeCode)
}

// SubmitHomework сохраняет файл и записывает сдачу.
func (s *Service) SubmitHomework(
	ctx context.Context,
	userID int64,
	themeCode, originalName string,
	data []byte,
) (domain.Submission, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return domain.Submission{}, err
	}

	theme, err := s.homework.GetTheme(ctx, student.Code, themeCode)
	if err != nil {
		return domain.Submission{}, err
	}

	if !s.ValidateExt(originalName) {
		return domain.Submission{}, domain.ErrBadFileType
	}
	if int64(len(data)) > s.maxFileSize {
		return domain.Submission{}, domain.ErrFileTooLarge
	}

	status, err := s.themeStatus(ctx, userID, student, themeCode)
	if err != nil {
		return domain.Submission{}, err
	}
	if status == domain.ReviewAccepted {
		return domain.Submission{}, domain.ErrThemeAccepted
	}

	count, err := s.submissions.CountByTheme(ctx, student.Code, themeCode)
	if err != nil {
		return domain.Submission{}, err
	}
	if count >= s.maxSubmissions {
		return domain.Submission{}, domain.ErrTooManyAttempts
	}

	attempt := count + 1
	relPath, err := s.files.SaveHomework(student, theme, attempt, originalName, data)
	if err != nil {
		return domain.Submission{}, err
	}

	sub := domain.Submission{
		StudentCode:  student.Code,
		ThemeCode:    themeCode,
		Attempt:      attempt,
		FilePath:     relPath,
		OriginalName: originalName,
		ReviewStatus: domain.ReviewSubmitted,
	}
	id, err := s.submissions.Create(ctx, sub)
	if err != nil {
		if rerr := s.files.Remove(relPath); rerr != nil {
			s.log.Error("не удалось удалить файл после ошибки БД",
				zap.Int64("user_id", userID),
				zap.String("path", relPath),
				zap.NamedError("remove_error", rerr),
				zap.NamedError("db_error", err),
			)
		}
		return domain.Submission{}, err
	}
	sub.ID = id
	return sub, nil
}

// Login проверяет персональный код и привязывает его к Telegram-аккаунту.
func (s *Service) Login(ctx context.Context, userID int64, code string) (domain.Student, error) {
	if !s.loginLimiter.Allow(userID) {
		return domain.Student{}, domain.ErrTooManyAttempts
	}

	code = strings.TrimSpace(code)
	if code == "" || len(code) > maxCodeLen {
		return domain.Student{}, domain.ErrNotFound
	}

	student, err := s.students.GetByPersonalCode(ctx, code)
	if err != nil {
		return domain.Student{}, err
	}

	if err := s.accounts.Create(ctx, userID, code); err != nil {
		return domain.Student{}, err
	}

	if err := s.files.RemoveLoginRequest(userID); err != nil {
		s.log.Debug("не удалось удалить заявку на код после входа",
			zap.Int64("user_id", userID),
			zap.Error(err),
		)
	}

	s.loginLimiter.Reset(userID)

	return student, nil
}

// CurrentStudent возвращает студента, к которому привязан аккаунт.
func (s *Service) CurrentStudent(ctx context.Context, userID int64) (domain.Student, error) {
	acc, err := s.accounts.GetByTelegramID(ctx, userID)
	if err != nil {
		return domain.Student{}, err
	}

	student, err := s.students.GetByPersonalCode(ctx, acc.PersonalCode)
	if errors.Is(err, domain.ErrNotFound) {
		if derr := s.accounts.DeleteByTelegramID(ctx, userID); derr != nil {
			return domain.Student{}, fmt.Errorf("reset stale account: %w", derr)
		}
		return domain.Student{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Student{}, err
	}

	return student, nil
}

// Logout удаляет аккаунт пользователя.
func (s *Service) Logout(ctx context.Context, userID int64) error {
	return s.accounts.DeleteByTelegramID(ctx, userID)
}

// themeStatus — текущий статус темы: вердикт по последней своей попытке,
// либо accepted для legacy-сдачи, если своих сдач нет.
func (s *Service) themeStatus(
	ctx context.Context,
	userID int64,
	student domain.Student,
	themeCode string,
) (domain.ReviewStatus, error) {
	statuses, err := s.submissions.LatestStatusByThemeCodes(ctx, student.Code, []string{themeCode})
	if err != nil {
		return domain.ReviewNone, err
	}
	s.mergeLegacyAccepted(ctx, userID, student.PersonalCode, statuses, []string{themeCode})
	return statuses[themeCode], nil
}

// mergeLegacyAccepted проставляет accepted темам, сданным в старой системе.
// Legacy спрашивается только про темы без своих сдач (ReviewNone):
// если свои сдачи есть, вердикт по последней попытке важнее legacy.
// Ошибка legacy — Warn, операцию не роняем (как и на экранах).
func (s *Service) mergeLegacyAccepted(
	ctx context.Context,
	userID int64,
	personalCode string,
	statuses map[string]domain.ReviewStatus,
	themeCodes []string,
) {
	if s.legacy == nil || len(themeCodes) == 0 {
		return
	}
	var missing []string
	for _, code := range themeCodes {
		if statuses[code] == domain.ReviewNone {
			missing = append(missing, code)
		}
	}
	if len(missing) == 0 {
		return
	}
	legacy, err := s.legacy.SubmittedThemeCodes(ctx, personalCode, missing)
	if err != nil {
		s.log.Warn("не удалось прочитать исторические сдачи",
			zap.Int64("user_id", userID),
			zap.Error(err),
		)
		return
	}
	for code := range legacy {
		statuses[code] = domain.ReviewAccepted
	}
}

// Subjects возвращает предметы студента.
func (s *Service) Subjects(ctx context.Context, userID int64) ([]domain.Subject, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.homework.ListSubjects(ctx, student.Code)
}

// Themes возвращает темы предмета.
func (s *Service) Themes(ctx context.Context, userID int64, subjectCode int64) ([]domain.Theme, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return nil, err
	}
	themes, err := s.homework.ListThemes(ctx, student.Code, subjectCode)
	if err != nil {
		return nil, err
	}
	if len(themes) == 0 {
		return themes, nil
	}
	codes := make([]string, len(themes))
	for i, t := range themes {
		codes[i] = t.Code
	}
	statuses, err := s.submissions.LatestStatusByThemeCodes(ctx, student.Code, codes)
	if err != nil {
		return nil, err
	}
	s.mergeLegacyAccepted(ctx, userID, student.PersonalCode, statuses, codes)
	for i := range themes {
		themes[i].Status = statuses[themes[i].Code]
	}
	return themes, nil
}

// Theme возвращает одну тему.
func (s *Service) Theme(ctx context.Context, userID int64, themeCode string) (domain.Theme, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return domain.Theme{}, err
	}
	theme, err := s.homework.GetTheme(ctx, student.Code, themeCode)
	if err != nil {
		return domain.Theme{}, err
	}
	status, err := s.themeStatus(ctx, userID, student, theme.Code)
	if err != nil {
		return domain.Theme{}, err
	}
	theme.Status = status
	return theme, nil
}

// SubmissionSummaries возвращает все темы студента.
func (s *Service) SubmissionSummaries(ctx context.Context, userID int64) ([]domain.SubmissionSummary, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return nil, err
	}
	themes, err := s.homework.ListAllThemesByStudent(ctx, student.Code)
	if err != nil {
		return nil, err
	}
	if len(themes) == 0 {
		return nil, nil
	}
	codes := make([]string, len(themes))
	for i, t := range themes {
		codes[i] = t.Code
	}
	attempts, err := s.submissions.AttemptsByThemeCodes(ctx, student.Code, codes)
	if err != nil {
		return nil, err
	}
	statuses, err := s.submissions.LatestStatusByThemeCodes(ctx, student.Code, codes)
	if err != nil {
		return nil, err
	}
	s.mergeLegacyAccepted(ctx, userID, student.PersonalCode, statuses, codes)

	result := make([]domain.SubmissionSummary, 0, len(themes))
	for _, t := range themes {
		result = append(result, domain.SubmissionSummary{
			SubjectCode: t.SubjectCode,
			SubjectName: t.SubjectName,
			ThemeCode:   t.Code,
			ThemeName:   t.Name,
			Attempts:    attempts[t.Code],
			Status:      statuses[t.Code],
		})
	}
	return result, nil
}

// SubmitSupportText сохраняет текстовое обращение.
func (s *Service) SubmitSupportText(
	ctx context.Context,
	userID int64,
	reason, text, tgName, username string,
) error {
	req := s.buildSupportRequest(ctx, userID, reason, text, tgName, username)
	_, err := s.files.SaveSupportText(req)
	return err
}

// SubmitSupportFile сохраняет файл-обращение (плюс .txt с метаданными).
func (s *Service) SubmitSupportFile(
	ctx context.Context,
	userID int64,
	reason, originalName, text string,
	data []byte,
	tgName, username string,
) error {
	req := s.buildSupportRequest(ctx, userID, reason, text, tgName, username)
	_, err := s.files.SaveSupportFile(req, originalName, data)
	return err
}

// buildSupportRequest собирает данные для файла обращения.
func (s *Service) buildSupportRequest(
	ctx context.Context,
	userID int64,
	reason, text, tgName, username string,
) domain.SupportRequest {
	req := domain.SupportRequest{
		Reason:       reason,
		Text:         text,
		TelegramID:   userID,
		TelegramName: tgName,
		Username:     username,
		Link:         telegramLink(userID, username),
	}

	student, err := s.CurrentStudent(ctx, userID)
	if err == nil {
		req.StudentName = student.Name
		req.GroupName = student.GroupName
		req.StreamName = student.StreamName
	}
	return req
}

// telegramLink строит ссылку на пользователя: через username, а если
// его нет — через tg://user?id=<ID>.
func telegramLink(userID int64, username string) string {
	if username != "" {
		return "https://t.me/" + username
	}
	return fmt.Sprintf("tg://user?id=%d", userID)
}

// NewsSyncResult — сколько тем добавлено и удалено за синхронизацию.
// Нужно для лога горячей замены snapshot.
type NewsSyncResult struct {
	Added   int
	Removed int
}

// SyncNews синхронизирует темы из snapshot.db с seen_themes в storage.db.
func (s *Service) SyncNews(ctx context.Context) error {
	_, err := s.SyncNewsDetailed(ctx)
	return err
}

// SyncNewsDetailed — то же, что SyncNews, но со счётчиками применённых изменений.
// Счётчик заполняется только после успешной записи в БД.
func (s *Service) SyncNewsDetailed(ctx context.Context) (NewsSyncResult, error) {
	var res NewsSyncResult

	current, err := s.homework.ListAllHomeworkThemes(ctx)
	if err != nil {
		return res, err
	}

	currentSet := make(map[string]bool, len(current))
	for _, c := range current {
		currentSet[c] = true
	}

	initialized, err := s.news.IsInitialized(ctx)
	if err != nil {
		return res, err
	}
	if !initialized {
		if err := s.news.MarkSeen(ctx, current); err != nil {
			return res, err
		}
		return res, s.news.SetInitialized(ctx)
	}

	seen, err := s.news.ListSeen(ctx)
	if err != nil {
		return res, err
	}

	var added, removed []string
	for _, c := range current {
		if !seen[c] {
			added = append(added, c)
		}
	}
	for c := range seen {
		if !currentSet[c] {
			removed = append(removed, c)
		}
	}

	if len(added) > 0 {
		if err := s.news.AddTopics(ctx, added); err != nil {
			return res, err
		}
		if err := s.news.MarkSeen(ctx, added); err != nil {
			return res, err
		}
		res.Added = len(added)
	}

	if len(removed) > 0 {
		if err := s.news.RemoveTopics(ctx, removed); err != nil {
			return res, err
		}
		res.Removed = len(removed)
	}

	return res, nil
}

// News возвращает последние новости о новых темах, доступных студенту.
func (s *Service) News(ctx context.Context, userID int64) ([]domain.NewsEntry, error) {
	student, err := s.CurrentStudent(ctx, userID)
	if err != nil {
		return nil, err
	}

	latest, err := s.news.ListLatest(ctx, 10)
	if err != nil {
		return nil, err
	}
	if len(latest) == 0 {
		return nil, nil
	}

	themes, err := s.homework.ListAllThemesByStudent(ctx, student.Code)
	if err != nil {
		return nil, err
	}
	themeByCode := make(map[string]domain.Theme, len(themes))
	for _, t := range themes {
		themeByCode[t.Code] = t
	}

	var result []domain.NewsEntry
	for _, n := range latest {
		t, ok := themeByCode[n.ThemeCode]
		if !ok {
			continue
		}
		result = append(result, domain.NewsEntry{
			ThemeCode:   t.Code,
			ThemeName:   t.Name,
			SubjectName: t.SubjectName,
			CreatedAt:   n.CreatedAt,
		})
		if len(result) == 3 {
			break
		}
	}
	return result, nil
}

// LoginRequestExists сообщает, есть ли у пользователя активная заявка
// на код (TTL 30 дней).
func (s *Service) LoginRequestExists(userID int64) (bool, error) {
	return s.files.LoginRequestExists(userID)
}

// GroupsForSelection возвращает имена групп для кнопок (по алфавиту).
func (s *Service) GroupsForSelection() []string {
	return s.identity.Groups()
}

// StreamForGroup возвращает имя потока для группы. Пустая строка —
// поток не задан или группа неизвестна.
func (s *Service) StreamForGroup(group string) string {
	return s.identity.StreamForGroup(group)
}

// Тип DuplicateInfo для удобной работы с SubmitVerificationRequest
type DuplicateInfo struct {
	PersonalCode string
	StudentName  string
}

// SubmitVerificationRequest сверяет введённые данные с индексом,
// собирает .txt и сохраняет заявку. Всегда сохраняет (даже score=1) —
// препод сам решает, кому отвечать.
func (s *Service) SubmitVerificationRequest(
	ctx context.Context,
	userID int64,
	data VerificationData,
) (VerificationResult, error) {
	match := s.identity.Find(data.FirstName, data.LastName, data.Group)
	stream := s.identity.StreamForGroup(data.Group)

	// Проверяем дубль: если score=3 и хотя бы один совпавший уже авторизован
	var duplicateInfo *DuplicateInfo
	if match.Score == 3 {
		for _, st := range match.Exact {
			if st.PersonalCode == "" {
				continue
			}
			exists, err := s.accounts.ExistsByPersonalCode(ctx, st.PersonalCode)
			if err != nil {
				s.log.Warn("не удалось проверить дубль по personal_code",
					zap.String("personal_code", st.PersonalCode),
					zap.Error(err),
				)
				continue
			}
			if exists {
				// Ищем telegram_id этого аккаунта для отчёта
				duplicateInfo = &DuplicateInfo{
					PersonalCode: st.PersonalCode,
					StudentName:  st.FullName,
				}
				// Пробуем найти telegram_id — это опционально для отчёта
				break
			}
		}
	}

	content := buildVerificationText(userID, data, match, stream, time.Now(), duplicateInfo)
	duplicate := duplicateInfo != nil
	if _, err := s.files.SaveLoginRequest(userID, match.Score, duplicate, content); err != nil {
		return VerificationResult{}, err
	}
	s.log.Info("заявка на код сохранена",
		zap.Int64("user_id", userID),
		zap.Int("score", match.Score),
		zap.Bool("duplicate", duplicate),
		zap.String("group", data.Group),
	)
	return VerificationResult{Score: match.Score, Stream: stream, Match: match}, nil
}

// buildVerificationText собирает .txt для заявки на код.
func buildVerificationText(
	userID int64,
	data VerificationData,
	match identity.Match,
	stream string,
	now time.Time,
	dup *DuplicateInfo,
) string {
	var b strings.Builder

	b.WriteString("Причина: Запрос кода\n")
	fmt.Fprintf(&b, "Оценка: %d/3\n", match.Score)
	b.WriteString("Дата: ")
	b.WriteString(now.Format("2006-01-02 15:04:05"))
	b.WriteString("\n")

	if dup != nil {
		b.WriteString("\n")
		b.WriteString("⚠️ ДУБЛЬ: студент с этими данными УЖЕ авторизован в системе\n")
		b.WriteString("   Код студента: ")
		b.WriteString(dup.PersonalCode)
		b.WriteString("\n")
		b.WriteString("   Имя в БД: ")
		b.WriteString(dup.StudentName)
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString("Заявленные данные:\n")
	b.WriteString("  Имя: ")
	b.WriteString(data.FirstName)
	b.WriteString("\n")
	b.WriteString("  Фамилия: ")
	b.WriteString(data.LastName)
	b.WriteString("\n")
	b.WriteString("  Группа: ")
	b.WriteString(data.Group)
	b.WriteString("\n")
	b.WriteString("  Поток: ")
	if stream == "" {
		b.WriteString("не задан\n")
	} else {
		b.WriteString(stream)
		b.WriteString("\n")
	}
	b.WriteString("\n")

	b.WriteString("Результат проверки:\n")
	switch match.Score {
	case 3:
		if len(match.Exact) == 1 {
			b.WriteString("  В БД найден: ")
			b.WriteString(match.Exact[0].FullName)
			b.WriteString(", ")
			b.WriteString(data.Group)
			b.WriteString("\n")
		} else {
			names := make([]string, len(match.Exact))
			for i, s := range match.Exact {
				names[i] = s.FullName
			}
			b.WriteString("  Найдено несколько: ")
			b.WriteString(strings.Join(names, "; "))
			b.WriteString(" — требуется уточнение\n")
		}
	case 2:
		var parts []string
		if len(match.FirstOnly) > 0 {
			names := make([]string, len(match.FirstOnly))
			for i, s := range match.FirstOnly {
				names[i] = s.FullName
			}
			parts = append(parts, fmt.Sprintf(
				"совпало имя: в группе есть «%s» (%s)",
				data.FirstName, strings.Join(names, ", ")))
		}
		if len(match.LastOnly) > 0 {
			names := make([]string, len(match.LastOnly))
			for i, s := range match.LastOnly {
				names[i] = s.FullName
			}
			parts = append(parts, fmt.Sprintf(
				"совпала фамилия: в группе есть «%s» (%s)",
				data.LastName, strings.Join(names, ", ")))
		}
		b.WriteString("  ")
		b.WriteString(strings.Join(parts, "\n  "))
		b.WriteString("\n")
	default:
		fmt.Fprintf(&b, "  В группе %s нет студентов с именем «%s» или фамилией «%s»\n",
			data.Group, data.FirstName, data.LastName)
	}
	b.WriteString("\n")

	b.WriteString("Telegram:\n")
	if data.TgName != "" {
		b.WriteString("  Имя: ")
		b.WriteString(data.TgName)
		b.WriteString("\n")
	}
	if data.Username != "" {
		b.WriteString("  Username: @")
		b.WriteString(data.Username)
		b.WriteString("\n")
	}
	b.WriteString("  Ссылка: ")
	b.WriteString(telegramLink(userID, data.Username))
	b.WriteString("\n")

	return b.String()
}

// LoginRetryAfter возвращает, сколько осталось до конца окна лимитера,
// если пользователь сейчас заблокирован. Если не заблокирован — 0.
func (s *Service) LoginRetryAfter(userID int64) time.Duration {
	return s.loginLimiter.RetryAfter(userID)
}
