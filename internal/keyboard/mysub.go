package keyboard

import (
	"fmt"

	"github.com/go-telegram/bot/models"
)

// MySubmissionsNavKeyboard — клавиатура экрана «Мои сдачи»:
// строка навигации по страницам и возврат в главное меню.
func MySubmissionsNavKeyboard(page, totalPages int) *models.InlineKeyboardMarkup {
	kb := Empty()
	if totalPages > 1 {
		var navRow []models.InlineKeyboardButton
		if page > 0 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: "⬅️", CallbackData: CallbackMySubPage(page - 1),
			})
		} else {
			navRow = append(navRow, models.InlineKeyboardButton{Text: " ", CallbackData: CbIgnore})
		}
		navRow = append(navRow, models.InlineKeyboardButton{
			Text: fmt.Sprintf("%d/%d", page+1, totalPages), CallbackData: CbIgnore,
		})
		if page < totalPages-1 {
			navRow = append(navRow, models.InlineKeyboardButton{
				Text: "➡️", CallbackData: CallbackMySubPage(page + 1),
			})
		} else {
			navRow = append(navRow, models.InlineKeyboardButton{Text: " ", CallbackData: CbIgnore})
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, navRow)
	}
	return AddBackButton(kb, CbMainMenu)
}
