package keyboard

import "github.com/go-telegram/bot/models"

// MySubmissionsNavKeyboard — клавиатура экрана «Мои сдачи»:
// строка навигации по страницам и возврат в главное меню.
func MySubmissionsNavKeyboard(page, totalPages int) *models.InlineKeyboardMarkup {
	kb := Empty()
	if row := NavRow(page, totalPages, CallbackMySubPage); row != nil {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row)
	}
	return AddBackButton(kb, CbMainMenu)
}
