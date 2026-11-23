// callback_auth.go — экраны авторизации: меню входа, запрос кода,
// подтверждение и выполнение выхода.
package handler

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/keyboard"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"go.uber.org/zap"
)

// cbAuthMenu показывает меню авторизации с кнопками действий.
func (h *Handler) cbAuthMenu(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	text := "🔑 <b>Меню авторизации</b>\n\n<b>Выбери нужный раздел 👇</b>"

	parseMode := models.ParseModeHTML

	return h.editMessage(ctx, b, chatID, messageID, text, keyboard.AuthKeyboard(), parseMode)
}

// cbUserAuth показывает экран входа и переводит пользователя в режим
// ввода кода. Если пользователь уже вошёл, режим не включается.
func (h *Handler) cbUserAuth(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	parseMode := models.ParseModeHTML

	student, err := h.svc.CurrentStudent(ctx, userID)
	switch {
	case err == nil:
		text := fmt.Sprintf("ℹ️  <b>Ты уже авторизован</b>\n\n"+
			"Сейчас активен аккаунт: <b>%s</b>\n\n"+
			"Если это не ты — выйди из аккаунта через меню 👇",
			html.EscapeString(student.Name))
		return h.editMessage(ctx, b, chatID, messageID, text, keyboard.MenuButton(), parseMode)

	case !errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("current student: %w", err)
	}

	text := "🔐 <b>Вход в аккаунт</b>\n\n" +
		"Введи свой <b>персональный код</b> в этот чат, чтобы войти.\n" +
		"Например: <code>A9b8C7d6</code>\n\n" +
		"Чтобы отменить, нажми «Назад»."

	markup := keyboard.AddBackButton(keyboard.Empty(), "auth_menu")

	// Режим включаем только после того, как экран показан: иначе при
	// ошибке редактирования пользователь застрянет в режиме без подсказки.
	if err := h.editMessage(ctx, b, chatID, messageID, text, markup, parseMode); err != nil {
		return err
	}

	h.states.WaitCode(userID, messageID)

	return nil
}

// cbUserRequestCode запускает анкету «Запрос кода». Перед стартом
// проверяем: не авторизован ли уже, нет ли активной заявки. Сама
// анкета — в reg_input.go, потому что занимает 4 шага.
func (h *Handler) cbUserRequestCode(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	parseMode := models.ParseModeHTML

	// Если у юзера висит старая анкета в другом сообщении — удаляем его
	// и чистим состояние. Иначе на старом сообщении остаётся активная
	// «Отмена», которая убьёт новую анкету.
	// Снимок снимаем ДО Clear и до всех проверок: callback.go чистит
	// состояние только на back, поэтому сбросом владеет этот обработчик
	// (иначе old.MessageID всегда 0 и удаление — мёртвый код).
	old := h.states.Get(userID)
	h.states.Clear(userID)
	if old.MessageID > 0 && old.MessageID != messageID {
		if err := h.deleteMessage(ctx, b, chatID, old.MessageID); err != nil {
			h.log.Debug("не удалось удалить старое сообщение анкеты",
				zap.Int64("user_id", userID),
				zap.Int("message_id", old.MessageID),
				zap.Error(err),
			)
		}
	}

	// Уже вошёл — код не нужен.
	student, err := h.svc.CurrentStudent(ctx, userID)
	switch {
	case err == nil:
		text := fmt.Sprintf("ℹ️  <b>Ты уже авторизован</b>\n\n"+
			"Сейчас активен аккаунт: <b>%s</b>\n\n"+
			"Зачем тебе тогда код? 😀",
			html.EscapeString(student.Name))
		return h.editMessage(ctx, b, chatID, messageID, text, keyboard.MenuButton(), parseMode)

	case !errors.Is(err, domain.ErrNotFound):
		return fmt.Errorf("current student: %w", err)
	}

	// Заявка уже есть — не плодим.
	exists, err := h.svc.LoginRequestExists(userID)
	if err != nil {
		return fmt.Errorf("login request exists: %w", err)
	}
	if exists {
		text := "📩 <b>Заявка уже отправлена</b>\n\n" +
			"Всё ещё ждём код... Терпение, друг! 🧘‍♂️\n\n" +
			"Если ответа нет слишком долго, проверь настройки ЛС (вдруг препод не может до тебя достучаться) или нажми «Назад» и попробуй позже."
		return h.editMessage(ctx, b, chatID, messageID, text,
			keyboard.AddBackButton(keyboard.Empty(), "auth_menu"), parseMode)
	}

	// Группы для кнопок. Пусто — что-то не так с индексом, анкету не
	// начинаем (иначе юзер застрянет на шаге без вариантов).
	if len(h.svc.GroupsForSelection()) == 0 {
		h.log.Error("индекс групп пуст, анкета невозможна", zap.Int64("user_id", userID))
		text := "😕 <b>Сервис временно недоступен</b>\n\nПопробуй ещё раз чуть позже или напиши в поддержку."
		return h.editMessage(ctx, b, chatID, messageID, text,
			keyboard.AddBackButton(keyboard.Empty(), "auth_menu"), parseMode)
	}

	// Имя/username из Telegram — для .txt.
	chat, err := b.GetChat(ctx, &bot.GetChatParams{ChatID: userID})
	if err != nil {
		// Ошибку не возвращаем наверх: там она только залогируется,
		// а юзер увидит неизменный экран. Показываем понятный экран с «Назад».
		h.log.Warn("не удалось получить чат для анкеты",
			zap.Int64("user_id", userID), zap.Error(err))
		text := "😕 <b>Не удалось получить данные чата</b>\n\nПопробуй ещё раз чуть позже."
		return h.editMessage(ctx, b, chatID, messageID, text,
			keyboard.AddBackButton(keyboard.Empty(), "auth_menu"), parseMode)
	}
	tgName := strings.TrimSpace(chat.FirstName + " " + chat.LastName)
	username := chat.Username

	text := "🔍 <b>Проверочка</b>\n\n" +
		"<b>Шаг [1/4]</b> — Введи своё <b>полное имя</b>\n" +
		"<b>Важно:</b> кириллица + именительный падеж\n\n" +
		"<b>Пример:</b> <code>Дмитрий</code>"

	if err := h.editMessage(ctx, b, chatID, messageID, text,
		keyboard.RegCancelKeyboard(), parseMode); err != nil {
		return err
	}

	h.states.WaitRegFirstName(userID, messageID, tgName, username)
	return nil
}

// cbLogoutConfirm показывает экран подтверждения выхода.
// Аккаунт на этом шаге ещё не удаляется.
func (h *Handler) cbLogoutConfirm(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	parseMode := models.ParseModeHTML

	student, err := h.svc.CurrentStudent(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return h.editMessage(ctx, b, chatID, messageID, notLoggedText, keyboard.AuthKeyboard(), parseMode)
	}
	if err != nil {
		return fmt.Errorf("current student: %w", err)
	}

	text := fmt.Sprintf(
		"🚪 <b>Выход</b>\n\n"+
			"Ты точно хочешь выйти из аккаунта '<b>%s</b>'?\n\n"+
			"<i>Чтобы войти снова, понадобится персональный код.</i>",
		html.EscapeString(student.Name),
	)

	kb := &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{
			{
				{Text: "✅ Да, выйти", CallbackData: "logout_confirm"},
				{Text: "⬅️ Отмена", CallbackData: "main_menu"},
			},
		},
	}

	return h.editMessage(ctx, b, chatID, messageID, text, kb, parseMode)
}

// cbLogout выполняет выход: удаляет аккаунт и возвращает меню авторизации.
func (h *Handler) cbLogout(
	ctx context.Context,
	b *bot.Bot,
	userID, chatID int64,
	messageID int,
) error {
	if err := h.svc.Logout(ctx, userID); err != nil {
		return fmt.Errorf("logout: %w", err)
	}

	text := "👋 <b>Ты успешно вышел из аккаунта</b>\n\nВойди снова или запроси код 👇"

	return h.editMessage(ctx, b, chatID, messageID, text, keyboard.AuthKeyboard(), models.ParseModeHTML)
}
