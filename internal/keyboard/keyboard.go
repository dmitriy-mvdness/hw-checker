// Package keyboard собирает inline-клавиатуры для экранов бота:
// главное меню, авторизация, предметы и темы, поддержка. Кнопки
// возвращают callback-данные, которые разбирает handler.
package keyboard

import (
	"fmt"

	"github.com/go-telegram/bot/models"
)

// BackButton возвращает кнопку "Назад" с callback-данными
// "back:<callback>". Префикс объявлен в callbacks.go.
func BackButton(callback string) models.InlineKeyboardButton {
	return models.InlineKeyboardButton{
		Text:         "⬅️ Назад",
		CallbackData: BackCallbackPrefix + callback,
	}
}

// AddBackButton добавляет к клавиатуре ряд с кнопкой "Назад".
func AddBackButton(
	kb *models.InlineKeyboardMarkup,
	callback string,
) *models.InlineKeyboardMarkup {
	kb.InlineKeyboard = append(
		kb.InlineKeyboard,
		[]models.InlineKeyboardButton{
			BackButton(callback),
		},
	)
	return kb
}

// Empty возвращает пустую inline-клавиатуру.
func Empty() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{},
	}
}

// NavRow — строка навигации по страницам: ⬅️, счётчик, ➡️.
// Стрелки строят callback_data через pageCb с номером соседней страницы,
// на краях вместо стрелки ставится заглушка. Возвращает nil, если страница одна.
func NavRow(page, totalPages int, pageCb func(page int) string) []models.InlineKeyboardButton {
	if totalPages <= 1 {
		return nil
	}
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	row := make([]models.InlineKeyboardButton, 0, 3)
	if page > 0 {
		row = append(row, models.InlineKeyboardButton{
			Text: "⬅️", CallbackData: pageCb(page - 1),
		})
	} else {
		row = append(row, models.InlineKeyboardButton{Text: " ", CallbackData: CbIgnore})
	}
	row = append(row, models.InlineKeyboardButton{
		Text: fmt.Sprintf("%d/%d", page+1, totalPages), CallbackData: CbIgnore,
	})
	if page < totalPages-1 {
		row = append(row, models.InlineKeyboardButton{
			Text: "➡️", CallbackData: pageCb(page + 1),
		})
	} else {
		row = append(row, models.InlineKeyboardButton{Text: " ", CallbackData: CbIgnore})
	}
	return row
}
