// Package domain содержит сущности и ошибки, общие для всех слоёв.
// Он ничего не знает ни про SQL, ни про Telegram.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Ошибки домена, общие для всех слоёв.
var (
	ErrNotFound             = errors.New("не найдено")
	ErrCodeTaken            = errors.New("код уже привязан к другому аккаунту")
	ErrAccountExists        = errors.New("аккаунт уже существует")
	ErrBadFileType          = errors.New("недопустимый тип файла")
	ErrFileTooLarge         = errors.New("файл слишком большой")
	ErrTooManyAttempts      = errors.New("достигнут лимит попыток")
	ErrSupportRequestExists = errors.New("запрос уже отправлен")
	ErrThemeAccepted        = errors.New("тема уже принята, пересдача закрыта")
)

// ReviewStatus — статус проверки сдачи. Это не оценка:
// только «проверено / не проверено» и «годится / не годится».
type ReviewStatus int

const (
	ReviewNone      ReviewStatus = 0 // нет сдачи (в БД не хранится)
	ReviewSubmitted ReviewStatus = 1 // сдано, не проверено
	ReviewRejected  ReviewStatus = 2 // проверено, не годится — пересдать
	ReviewAccepted  ReviewStatus = 3 // проверено, годится — тема закрыта
)

func (s ReviewStatus) String() string {
	switch s {
	case ReviewSubmitted:
		return "submitted"
	case ReviewRejected:
		return "rejected"
	case ReviewAccepted:
		return "accepted"
	default:
		return "pending"
	}
}

// ParseReviewStatus разбирает статус из слова или числа.
// "0"/"pending" намеренно не принимается: отсутствие сдачи нельзя выставить.
func ParseReviewStatus(v string) (ReviewStatus, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "submitted":
		return ReviewSubmitted, nil
	case "2", "rejected":
		return ReviewRejected, nil
	case "3", "accepted":
		return ReviewAccepted, nil
	}
	return ReviewNone, fmt.Errorf(
		"недопустимый статус %q: ожидается submitted/rejected/accepted или 1/2/3", v)
}

// Причины обращения в поддержку.
const (
	SupportReasonLogin    = "login"
	SupportReasonBug      = "bug"
	SupportReasonIdeas    = "ideas"
	SupportReasonHomework = "homework"
	SupportReasonOther    = "other"
)

// Account — привязка Telegram-аккаунта к студенту.
// Читается из storage.db, таблица accounts.
type Account struct {
	TelegramID   int64
	PersonalCode string
	CreatedAt    time.Time
}

// Student — данные студента из выгрузки 1С.
// Читается из snapshot.db, таблица students.
type Student struct {
	Code         int64
	Name         string
	PersonalCode string
	GroupName    string
	StreamName   string
}

// Subject — предмет из выгрузки 1С.
type Subject struct {
	Code int64
	Name string
}

// Theme — тема по предмету. Бот показывает только темы с has_homework = 1.
type Theme struct {
	Code        string
	Name        string
	SubjectName string
	SubjectCode int64
	HasHomework bool
	Status      ReviewStatus // статус последней попытки; ReviewNone — не сдано
}

// Submission — запись о сдаче в storage.db, таблица submissions.
type Submission struct {
	ID           int64
	StudentCode  int64
	ThemeCode    string
	Attempt      int
	FilePath     string // относительно HOMEWORK_DIR
	OriginalName string
	CreatedAt    time.Time
	ReviewStatus ReviewStatus
}

// SubmissionSummary — тема студента и количество попыток по ней.
// Собирается в сервисе из трёх источников: список тем (snapshot.db),
// счётчики из submissions (storage.db) и факт исторической сдачи
// из homework (snapshot.db, старый бот).
type SubmissionSummary struct {
	SubjectCode int64
	SubjectName string
	ThemeCode   string
	ThemeName   string
	Attempts    int
	Status      ReviewStatus
}

// SupportReasonTitle возвращает человекочитаемое название причины.
func SupportReasonTitle(code string) string {
	switch code {
	case SupportReasonLogin:
		return "Запрос кода"
	case SupportReasonBug:
		return "Баг в боте"
	case SupportReasonIdeas:
		return "Идея для бота"
	case SupportReasonHomework:
		return "Проблема с ДЗ"
	case SupportReasonOther:
		return "Другое"
	default:
		return code
	}
}

// SupportRequest — данные для файла обращения.
type SupportRequest struct {
	Reason       string
	Text         string
	StudentName  string
	GroupName    string
	StreamName   string
	TelegramID   int64
	TelegramName string
	Username     string
	Link         string
}

// NewsItem — запись о новой теме из storage.db, таблица news.
type NewsItem struct {
	ThemeCode string
	CreatedAt time.Time
}

// NewsEntry — готовая новость для отображения студенту.
type NewsEntry struct {
	ThemeCode   string
	ThemeName   string
	SubjectName string
	CreatedAt   time.Time
}

// IsSupportReason сообщает, является ли код допустимой причиной
// обращения в техподдержку.
func IsSupportReason(code string) bool {
	switch code {
	case SupportReasonBug, SupportReasonIdeas, SupportReasonHomework, SupportReasonOther:
		return true
	default:
		return false
	}
}
