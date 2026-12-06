// homework.go — клавиатуры экранов сдачи ДЗ.
package keyboard

import (
	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/utils"
	"github.com/go-telegram/bot/models"
)

// Тексты кнопок домашнего задания.
const (
	BtnHomework = "📚 Домашнее задание"
)

// themesPerPage — сколько тем показываем на одной странице.
const themesPerPage = 5

// StatusIcon — иконка статуса проверки: ⚪ не сдано, 🟡 на проверке,
// 🔴 не годится, 🟢 принято. Общая для списка тем и «Моих сдач».
func StatusIcon(s domain.ReviewStatus) string {
	switch s {
	case domain.ReviewSubmitted:
		return "🟡"
	case domain.ReviewRejected:
		return "🔴"
	case domain.ReviewAccepted:
		return "🟢"
	default:
		return "⚪"
	}
}

// SubjectsKeyboard строит список предметов студента.
func SubjectsKeyboard(subjects []domain.Subject) *models.InlineKeyboardMarkup {
	kb := Empty()
	for _, s := range subjects {
		kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{
			// При клике на предмет всегда открываем 0-ю страницу
			{Text: utils.CleanSubjectName(s.Name), CallbackData: CallbackSubject(s.Code, 0)},
		})
	}
	return AddBackButton(kb, CbMainMenu)
}

// ThemesKeyboard строит список тем предмета. Слева у каждой темы иконка
// статуса проверки (см. StatusIcon).
// Добавляет кнопки пагинации, если тем больше, чем themesPerPage.
func ThemesKeyboard(themes []domain.Theme, subjectCode int64, page int) *models.InlineKeyboardMarkup {
	kb := Empty()
	totalPages := (len(themes) + themesPerPage - 1) / themesPerPage
	if totalPages == 0 {
		totalPages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	start := page * themesPerPage
	end := start + themesPerPage
	if end > len(themes) {
		end = len(themes)
	}
	for _, t := range themes[start:end] {
		kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{
			{Text: StatusIcon(t.Status) + " " + utils.CapitalizeAfterThemePrefix(t.Name), CallbackData: CallbackTheme(t.Code)},
		})
	}
	if row := NavRow(page, totalPages, func(p int) string { return CallbackSubject(subjectCode, p) }); row != nil {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row)
	}
	return AddBackButton(kb, CbHomework)
}
