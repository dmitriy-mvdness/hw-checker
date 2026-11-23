// reg.go — клавиатуры анкеты «Запрос кода».
package keyboard

import (
	"fmt"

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

	if totalPages > 1 {
		var navRow []models.InlineKeyboardButton
		if page > 0 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: "⬅️", CallbackData: CallbackRegGroupPage(page - 1),
			})
		} else {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: " ", CallbackData: CbIgnore,
			})
		}
		navRow = append(navRow, models.InlineKeyboardButton{
			Text: fmt.Sprintf("%d/%d", page+1, totalPages), CallbackData: CbIgnore,
		})
		if page < totalPages-1 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: "➡️", CallbackData: CallbackRegGroupPage(page + 1),
			})
		} else {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: " ", CallbackData: CbIgnore,
			})
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, navRow)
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
