// reg.go — клавиатуры анкеты «Запрос кода».
package keyboard

import (
	"github.com/go-telegram/bot/models"
)

// groupsPerPage — сколько групп показываем на одной странице.
const groupsPerPage = 10

// RegCancelKeyboard — клавиатура с единственной кнопкой «Отмена».
// Используется на шагах ввода имени/фамилии.
func RegCancelKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{{Text: "⬅️ Отмена", CallbackData: CbRegCancel}},
		},
	}
}

// RegGroupsKeyboard — список групп по алфавиту с пагинацией и отменой.
// page — 0-based.
func RegGroupsKeyboard(groups []string, page int) *models.InlineKeyboardMarkup {
	kb := Empty()
	totalPages := (len(groups) + groupsPerPage - 1) / groupsPerPage
	if totalPages == 0 {
		totalPages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	start := page * groupsPerPage
	end := start + groupsPerPage
	if end > len(groups) {
		end = len(groups)
	}
	for _, g := range groups[start:end] {
		kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{
			{Text: g, CallbackData: CallbackRegGroupPick(g)},
		})
	}
	if row := NavRow(page, totalPages, CallbackRegGroupPage); row != nil {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row)
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{
		{Text: "⬅️ Отмена", CallbackData: CbRegCancel},
	})
	return kb
}

// RegConfirmKeyboard — кнопки финальной сводки.
func RegConfirmKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{{Text: "✅ Да", CallbackData: CbRegConfirm}},
			{{Text: "❌ Нет", CallbackData: CbRegCancel}},
		},
	}
}
