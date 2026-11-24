// reg_input.go — анкета «Запрос кода»: 4 шага (имя, фамилия, группа,
// подтверждение). Сама логика верификации — в сервисе, здесь только
// UI и накопление данных в session.
package handler

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/dmitriy-mvdness/hw-checker/internal/identity"
	"github.com/dmitriy-mvdness/hw-checker/internal/keyboard"
	"github.com/dmitriy-mvdness/hw-checker/internal/service"
	"github.com/dmitriy-mvdness/hw-checker/internal/session"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// handleRegText — реакция на текст, пока юзер в анкете. Различает шаги
// по session.State. TakeRegStep защищает от двойной обработки.
func (h *Handler) handleRegText(
	ctx context.Context,
	b *bot.Bot,
	update *models.Update,
) {
	msg := update.Message
	userID := msg.From.ID
	chatID := msg.Chat.ID

	// Сообщение убираем из чата: код/имя в переписке не нужны.
	if err := h.deleteMessage(ctx, b, chatID, msg.ID); err != nil {
		h.log.Debug("не удалось удалить сообщение пользователя",
			zap.Int64("user_id", userID), zap.Error(err))
	}

	sess := h.states.Get(userID)

	switch sess.State {
	case session.StateWaitingRegFirstName:
		h.handleRegFirstName(ctx, b, userID, chatID, msg.Text)
	case session.StateWaitingRegLastName:
		h.handleRegLastName(ctx, b, userID, chatID, msg.Text)
	case session.StateWaitingRegGroup, session.StateWaitingRegConfirm:
		// На этих шагах ждём кнопку, а не текст. Молча игнорируем:
		// сообщение уже удалено, состояние и экран не трогаем —
		// юзер сам нажмёт кнопку на актуальном экране.
	default:
		// Состояние сменилось (отмена, параллельный апдейт) — игнор.
	}
}

// handleRegFirstName обрабатывает ввод шага 1/4 (имя). При валидном
// вводе показывает экран шага 2/4 (фамилия). При невалидном — остаётся
// на шаге 1 с подсказкой про кириллицу.
func (h *Handler) handleRegFirstName(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	text string,
) {
	sess, ok := h.states.TakeRegStep(userID, session.StateWaitingRegFirstName)
	if !ok {
		return
	}

	firstName := strings.TrimSpace(text)
	if !identity.IsValidCyrillicName(firstName) {
		// Возвращаем в тот же шаг с ошибкой.
		h.states.WaitRegFirstName(userID, sess.MessageID, sess.RegTgName, sess.RegUsername)
		h.showRegError(ctx, b, chatID, sess.MessageID,
			"⚠️ <b>Нужна кириллица</b>\n\n"+
				"Введи имя русскими буквами (без латиницы и символов).\n\n"+
				"<b>Пример:</b> <code>Дмитрий</code>",
			keyboard.RegCancelKeyboard())
		return
	}

	text = "🔍 <b>Проверочка</b>\n\n" +
		"<b>Шаг [2/4]</b> — Введи свою <b>фамилию</b>.\n" +
		"<b>Важно</b>: кириллица + именительный падеж\n\n" +
		"<b>Например:</b> <code>Соколов</code>"

	if err := h.editMessage(ctx, b, chatID, sess.MessageID, text,
		keyboard.RegCancelKeyboard(), models.ParseModeHTML); err != nil {
		h.log.Warn("не удалось показать шаг 2/4",
			zap.Int64("user_id", userID), zap.Error(err))
	}

	h.states.WaitRegLastName(userID, sess.MessageID, firstName, sess.RegTgName, sess.RegUsername)
}

// handleRegLastName обрабатывает ввод шага 2/4 (фамилия). При валидном
// вводе показывает экран шага 3/4 (выбор группы кнопками). При
// невалидном — остаётся на шаге 2 с подсказкой.
func (h *Handler) handleRegLastName(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	text string,
) {
	sess, ok := h.states.TakeRegStep(userID, session.StateWaitingRegLastName)
	if !ok {
		return
	}

	lastName := strings.TrimSpace(text)
	if !identity.IsValidCyrillicName(lastName) {
		h.states.WaitRegLastName(userID, sess.MessageID, sess.RegFirstName, sess.RegTgName, sess.RegUsername)
		h.showRegError(ctx, b, chatID, sess.MessageID,
			"⚠️ <b>Ошибка ввода</b>\n\n"+
				"Фамилия должна состоять только из русских букв.\n"+
				"Убедись, что в ней нет лишних символов, цифр или латиницы.\n\n"+
				"<b>Пример:</b> <code>Соколов</code>",
			keyboard.RegCancelKeyboard())
		return
	}

	groups := h.svc.GroupsForSelection()
	if len(groups) == 0 {
		h.states.Clear(userID)
		h.showRegError(ctx, b, chatID, sess.MessageID,
			"😕 <b>Сервис временно недоступен</b>\n\nПопробуй позже.",
			keyboard.AddBackButton(keyboard.Empty(), "auth_menu"))
		return
	}

	text = "🔍 <b>Проверочка</b>\n\n" +
		"<b>Шаг [3/4]</b> — Выбери <b>свою группу</b> из списка\n"

	if err := h.editMessage(ctx, b, chatID, sess.MessageID, text,
		keyboard.RegGroupsKeyboard(groups, 0), models.ParseModeHTML); err != nil {
		h.log.Warn("не удалось показать шаг 3/4",
			zap.Int64("user_id", userID), zap.Error(err))
	}

	h.states.WaitRegGroup(userID, sess.MessageID,
		sess.RegFirstName, lastName, sess.RegTgName, sess.RegUsername)
}

// cbRegGroupPage — пагинация по группам на шаге 3/4. Экран остаётся
// тем же (шаг 3/4), меняется только страница списка групп.
//
// messageID не используется: правим sess.MessageID. Когда callback
// приходит, значения совпадают, но полагаться на это не нужно.
func (h *Handler) cbRegGroupPage(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	_ int,
	arg string,
) error {
	page := 0
	if _, err := fmt.Sscanf(arg, "%d", &page); err != nil {
		page = 0
	}

	sess, ok := h.states.TakeRegStep(userID, session.StateWaitingRegGroup)
	if !ok {
		// Stale callback или другое состояние — тихо игнор.
		return nil
	}

	groups := h.svc.GroupsForSelection()
	if len(groups) == 0 {
		h.states.Clear(userID)
		return h.editMessage(ctx, b, chatID, sess.MessageID,
			"😕 <b>Сервис временно недоступен</b>",
			keyboard.AddBackButton(keyboard.Empty(), "auth_menu"), models.ParseModeHTML)
	}

	text := "🔍 <b>Проверочка</b>\n\n" +
		"<b>Шаг [3/4]</b> — Выбери <b>свою группу</b> из списка\n"

	if err := h.editMessage(ctx, b, chatID, sess.MessageID, text,
		keyboard.RegGroupsKeyboard(groups, page), models.ParseModeHTML); err != nil {
		h.log.Warn("не удалось показать страницу групп",
			zap.Int64("user_id", userID), zap.Error(err))
	}

	h.states.WaitRegGroup(userID, sess.MessageID,
		sess.RegFirstName, sess.RegLastName, sess.RegTgName, sess.RegUsername)
	return nil
}

// cbRegGroupPick обрабатывает выбор группы на шаге 3/4 и показывает
// экран шага 4/4 — сводку с кнопками «Да / Отмена».
//
// messageID не используется: правим sess.MessageID.
func (h *Handler) cbRegGroupPick(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	_ int,
	groupName string,
) error {
	sess, ok := h.states.TakeRegStep(userID, session.StateWaitingRegGroup)
	if !ok {
		return nil
	}

	stream := h.svc.StreamForGroup(groupName)
	text := h.regSummaryText(sess.RegFirstName, sess.RegLastName, groupName, stream)

	if err := h.editMessage(ctx, b, chatID, sess.MessageID, text,
		keyboard.RegConfirmKeyboard(), models.ParseModeHTML); err != nil {
		h.log.Warn("не удалось показать сводку",
			zap.Int64("user_id", userID), zap.Error(err))
	}

	h.states.WaitRegConfirm(userID, sess.MessageID,
		sess.RegFirstName, sess.RegLastName, groupName,
		sess.RegTgName, sess.RegUsername)
	return nil
}

// cbRegConfirm обрабатывает нажатие «Да, отправить» на шаге 4/4:
// собирает VerificationData, зовёт сервис, показывает результат.
// При ошибке сохранения — остаётся на шаге 4/4 с подсказкой, чтобы
// юзер мог нажать «Да» повторно.
func (h *Handler) cbRegConfirm(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	sess, ok := h.states.TakeRegStep(userID, session.StateWaitingRegConfirm)
	if !ok {
		return nil
	}

	if sess.MessageID != messageID {
		h.states.WaitRegConfirm(userID, sess.MessageID,
			sess.RegFirstName, sess.RegLastName, sess.RegGroup,
			sess.RegTgName, sess.RegUsername)
		return nil
	}

	data := service.VerificationData{
		FirstName: sess.RegFirstName,
		LastName:  sess.RegLastName,
		Group:     sess.RegGroup,
		TgName:    sess.RegTgName,
		Username:  sess.RegUsername,
	}

	_, err := h.svc.SubmitVerificationRequest(ctx, userID, data)
	if err != nil {
		h.log.Error("не удалось сохранить заявку на код",
			zap.Int64("user_id", userID), zap.Error(err))
		// Восстанавливаем confirm, чтобы юзер мог нажать Да повторно.
		h.states.WaitRegConfirm(userID, sess.MessageID,
			sess.RegFirstName, sess.RegLastName, sess.RegGroup,
			sess.RegTgName, sess.RegUsername)
		h.showRegError(ctx, b, chatID, sess.MessageID,
			"😕 <b>Что-то пошло не так</b>\n\nПопробуй ещё раз чуть позже.",
			keyboard.RegConfirmKeyboard())
		return nil
	}

	h.states.Clear(userID)

	text := "✅ <b>Заявка отправлена</b>\n\n" +
		"⚠️ <b>Важно:</b> чтобы получить код, убедись, что в настройках Telegram " +
		"у тебя разрешено писать тебе в ЛС " +
		"(настройка «Кто может отправлять сообщения» → «Все»).\n\n"

	if h.cfg.SupportUsername != "" {
		u := html.EscapeString(h.cfg.SupportUsername)
		text += fmt.Sprintf("Или добавь преподавателя в контакты: "+
			"<b><a href=\"https://t.me/%s\">@%s</a>\n\n</b>", u, u)
	}

	text += "😟 Иначе тебе не смогут прислать код..."

	return h.editMessage(ctx, b, chatID, sess.MessageID, text,
		keyboard.AddBackButton(keyboard.Empty(), "auth_menu"), models.ParseModeHTML)
}

// cbRegCancel — «Отмена» на любом шаге.
func (h *Handler) cbRegCancel(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	sess := h.states.Get(userID)

	// Кнопка от устаревшего сообщения — состояние принадлежит другому
	// экрану, не трогаем его.
	if sess.MessageID != messageID {
		return nil
	}

	h.states.Clear(userID)

	text := "🔑 <b>Меню авторизации</b>\n\n<b>Выбери нужный раздел 👇</b>"
	return h.editMessage(ctx, b, chatID, messageID, text,
		keyboard.AuthKeyboard(), models.ParseModeHTML)
}

// regSummaryText собирает экран подтверждения.
func (h *Handler) regSummaryText(firstName, lastName, group, stream string) string {
	if stream == "" {
		stream = "не задан"
	}
	return fmt.Sprintf(
		"🔍 <b>Проверочка</b>\n\n"+
			"Убедись, что всё заполнено верно:\n\n"+
			"<b>Имя:</b> %s\n"+
			"<b>Фамилия:</b> %s\n"+
			"<b>Группа:</b> %s\n"+
			"<b>Поток:</b> %s\n\n"+
			"⚠️ <b>Ошибка в данных задержит получение кода.</b>\n\n"+
			"<b>Всё верно?</b>",
		html.EscapeString(firstName),
		html.EscapeString(lastName),
		html.EscapeString(group),
		html.EscapeString(stream),
	)
}

// showRegError редактирует текущий экран, показывая ошибку.
func (h *Handler) showRegError(
	ctx context.Context,
	b *bot.Bot,
	chatID int64,
	messageID int,
	text string,
	markup models.ReplyMarkup,
) {
	if err := h.editMessage(ctx, b, chatID, messageID, text, markup, models.ParseModeHTML); err != nil {
		h.log.Warn("не удалось показать ошибку reg-шага",
			zap.Int64("chat_id", chatID), zap.Error(err))
	}
}
