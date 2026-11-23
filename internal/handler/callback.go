// callback.go — точка входа и маршрутизация callback-нажатий.
package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/keyboard"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// callbackHandlerFunc — обработчик точного маршрута.
type callbackHandlerFunc func(ctx context.Context, b *bot.Bot, userID, chatID int64, messageID int) error

// callbackPrefixHandlerFunc — обработчик префиксного маршрута.
type callbackPrefixHandlerFunc func(ctx context.Context, b *bot.Bot, userID, chatID int64, messageID int, arg string) error

// protectedRoutes — экраны, доступные только после входа. Ключи — точные.
var protectedRoutes = map[string]bool{
	keyboard.CbMainMenu:      true,
	keyboard.CbProfile:       true,
	keyboard.CbLogout:        true,
	keyboard.CbLogoutConfirm: true,
	keyboard.CbHomework:      true,
	keyboard.CbSupport:       true,
	keyboard.CbSupportTech:   true,
	keyboard.CbSupportHelp:   true,
	keyboard.CbMySubmissions: true,
	keyboard.CbNews:          true,
	keyboard.CbCancelResume:  true,
}

// handleCallback — точка входа для всех callback-нажатий.
func (h *Handler) handleCallback(
	ctx context.Context,
	b *bot.Bot,
	update *models.Update,
) {
	if update.CallbackQuery == nil {
		return
	}

	data := update.CallbackQuery.Data
	userID := update.CallbackQuery.From.ID

	// Регистрируем обработчики reg-маршрутов. В protectedRoutes их нет —
	// анкета доступна неавторизованным.
	isBack := strings.HasPrefix(data, keyboard.BackCallbackPrefix)
	isRequestCode := data == keyboard.CbRequestCode
	isRegRoute := strings.HasPrefix(data, keyboard.PrefixRegGroupPick) ||
		strings.HasPrefix(data, keyboard.PrefixRegGroupPage) ||
		data == keyboard.CbRegConfirm ||
		data == keyboard.CbRegCancel

	// 1. СРАЗУ отвечаем на callback, чтобы уложиться в таймаут Telegram.
	safeGo(h.log, func() {
		params := &bot.AnswerCallbackQueryParams{CallbackQueryID: update.CallbackQuery.ID}

		waitingCode := h.states.IsWaitingCode(userID)
		waitingReg := h.states.IsWaitingReg(userID)

		if waitingCode && !isBack && !isRequestCode {
			params.Text = "Сначала введи код или нажми «Назад»"
			params.ShowAlert = true
		}
		if waitingReg && !isRegRoute && !isBack && !isRequestCode {
			params.Text = "Сначала заверши проверку или нажми «Отмена»"
			params.ShowAlert = true
		}

		if _, err := b.AnswerCallbackQuery(ctx, params); err != nil {
			h.log.Warn("не удалось ответить на callback",
				zap.Int64("user_id", userID), zap.Error(err))
		}
	})

	// 2. Сообщение могло стать недоступным.
	if update.CallbackQuery.Message.Message == nil {
		return
	}

	chatID := update.CallbackQuery.Message.Message.Chat.ID
	messageID := update.CallbackQuery.Message.Message.ID

	// Блокировка основной логики.
	waitingCode := h.states.IsWaitingCode(userID)
	waitingReg := h.states.IsWaitingReg(userID)

	blocked := (waitingCode && !isBack && !isRequestCode) ||
		(waitingReg && !isRegRoute && !isBack && !isRequestCode)
	if blocked {
		return
	}

	if isRegRoute && !waitingReg {
		safeGo(h.log, func() {
			_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{
				CallbackQueryID: update.CallbackQuery.ID,
				Text:            "Сессия истекла. Начни заново.",
				ShowAlert:       true,
			})
		})
		return
	}

	if isBack || isRequestCode {
		h.states.Clear(userID)
	}

	route := strings.TrimPrefix(data, keyboard.BackCallbackPrefix)

	// Ранний выход для кнопок-заглушек.
	if route == keyboard.CbIgnore {
		return
	}

	if h.isProtected(route) {
		_, err := h.svc.CurrentStudent(ctx, userID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			if err := h.editMessage(ctx, b, chatID, messageID, notLoggedText,
				keyboard.AuthKeyboard(), models.ParseModeHTML); err != nil {
				h.log.Warn("не удалось показать экран входа",
					zap.Int64("user_id", userID), zap.Error(err))
			}
			return
		case err != nil:
			h.log.Error("не удалось проверить авторизацию",
				zap.Int64("user_id", userID), zap.Error(err))
			return
		}
	}

	if err := h.dispatch(ctx, b, userID, chatID, messageID, route); err != nil {
		h.log.Error("ошибка обработки callback",
			zap.Int64("user_id", userID),
			zap.String("data", data),
			zap.String("route", route),
			zap.Error(err),
		)
	}
}

// dispatch выбирает обработчик: сначала точное, затем префиксное.
func (h *Handler) dispatch(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
	route string,
) error {
	if fn, ok := h.callbackRoutes[route]; ok {
		return fn(ctx, b, userID, chatID, messageID)
	}
	for _, pr := range h.callbackPrefixRoutes {
		if strings.HasPrefix(route, pr.prefix) {
			return pr.fn(ctx, b, userID, chatID, messageID, strings.TrimPrefix(route, pr.prefix))
		}
	}
	return fmt.Errorf("unknown callback: %s", route)
}

// isProtected проверяет, требует ли маршрут входа в аккаунт.
func (h *Handler) isProtected(route string) bool {
	if protectedRoutes[route] {
		return true
	}
	for _, pr := range h.callbackPrefixRoutes {
		if strings.HasPrefix(route, pr.prefix) {
			// Reg-маршруты не требуют авторизации.
			if pr.prefix == keyboard.PrefixRegGroupPick ||
				pr.prefix == keyboard.PrefixRegGroupPage {
				return false
			}
			return true
		}
	}
	return false
}
