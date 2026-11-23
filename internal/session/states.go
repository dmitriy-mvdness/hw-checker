// Package session хранит состояние пользователей в памяти: кто сейчас
// вводит персональный код, кто ждёт файл для сдачи ДЗ, кто заполняет
// анкету для запроса кода. Состояние живёт только в памяти: после
// перезапуска бота режимы сбрасываются, а аккаунт лежит в storage.db,
// файлы — на диске.
package session

import (
	"sync"
	"time"
)

// fileWaitTTL — сколько режим ожидания файла считается активным. После
// этого срока состояние считается протухшим: юзер кликнул тему, отвлёкся,
// вернулся — и не должен натыкаться на «пришли файл» посреди другого
// сценария. Отсчёт с момента клика по теме.
//
// TTL применяется только к StateWaitingFile. Для StateWaitingCode,
// StateWaitingSupport и reg-состояний он был бы регрессией: юзер может
// вернуться к вводу кода или к анкете через час, и состояние должно
// его дождаться.
const fileWaitTTL = 30 * time.Minute

// lastThemeTTL — сколько помним «последнюю открытую тему». Если юзер
// кликнул тему, ушёл, WaitingFile протух, а потом прислал файл вне
// контекста — предложим вернуться к этой теме. Через 6 часов это уже
// «другая сессия», напоминать странно.
const lastThemeTTL = 10 * time.Hour

// State — режим, в котором находится пользователь.
type State int

// Режимы пользователя. Порядок важен для iota: StateNone — нулевое
// значение, поэтому отсутствие записи трактуется как «обычный режим».
//
// Reg-состояния идут подряд: IsWaitingReg проверяет диапазон.
const (
	StateNone State = iota
	StateWaitingCode
	StateWaitingFile
	StateWaitingSupport

	StateWaitingRegFirstName
	StateWaitingRegLastName
	StateWaitingRegGroup
	StateWaitingRegConfirm
)

// Session описывает текущее состояние пользователя.
type Session struct {
	State State // режим, в котором пользователь

	// MessageID — сообщение с экраном, которое бот редактирует, чтобы
	// показать результат (например, «код неверный» или «файл принят»).
	MessageID int

	ThemeCode     string // код темы (только StateWaitingFile)
	SupportReason string // код причины (только StateWaitingSupport)

	// Reg* — накопленные данные анкеты «Запрос кода». Заполняются по
	// шагам: FirstName → LastName → Group → Confirm. На Confirm все
	// четыре заполнены, Tg* — с момента старта анкеты.
	RegFirstName string
	RegLastName  string
	RegGroup     string
	RegTgName    string
	RegUsername  string

	// updatedAt — момент последней установки состояния. Используется
	// только для TTL режима ожидания файла.
	updatedAt time.Time
}

// lastThemeEntry — «последняя открытая тема» пользователя.
type lastThemeEntry struct {
	code      string
	setAt     time.Time
	msgID     int
	hintShown bool
}

// States — потокобезопасное хранилище состояний по ID пользователя.
type States struct {
	mu         sync.RWMutex
	m          map[int64]Session
	lastThemes map[int64]lastThemeEntry

	// now подменяется в тестах, чтобы не ждать реальные 30 минут.
	now func() time.Time
}

// NewStates создаёт пустое хранилище состояний.
func NewStates() *States {
	return &States{
		m:          make(map[int64]Session),
		lastThemes: make(map[int64]lastThemeEntry),
		now:        time.Now,
	}
}

// newStatesWithClockFn создаёт States с подменяемыми часами. Нужен
// только тестам.
func newStatesWithClockFn(now func() time.Time) *States {
	return &States{
		m:          make(map[int64]Session),
		lastThemes: make(map[int64]lastThemeEntry),
		now:        now,
	}
}

// Get возвращает сессию пользователя. Если записи нет — нулевое значение.
// Если сессия ждёт файл и протухла — тоже нулевое.
func (s *States) Get(userID int64) Session {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sess := s.m[userID]
	if sess.State == StateWaitingFile && s.now().Sub(sess.updatedAt) > fileWaitTTL {
		return Session{}
	}
	return sess
}

// IsWaitingCode сообщает, ждёт ли бот код от этого пользователя.
func (s *States) IsWaitingCode(userID int64) bool {
	return s.Get(userID).State == StateWaitingCode
}

// IsWaitingFile сообщает, ждёт ли бот файл от этого пользователя.
func (s *States) IsWaitingFile(userID int64) bool {
	return s.Get(userID).State == StateWaitingFile
}

// IsWaitingSupport сообщает, ждёт ли бот обращение в поддержку.
func (s *States) IsWaitingSupport(userID int64) bool {
	return s.Get(userID).State == StateWaitingSupport
}

// IsWaitingReg сообщает, находится ли пользователь в анкете «Запрос кода»
// на любом из шагов (FirstName..Confirm).
func (s *States) IsWaitingReg(userID int64) bool {
	st := s.Get(userID).State
	return st >= StateWaitingRegFirstName && st <= StateWaitingRegConfirm
}

// WaitCode переводит пользователя в режим ввода кода.
func (s *States) WaitCode(userID int64, messageID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:     StateWaitingCode,
		MessageID: messageID,
		updatedAt: s.now(),
	}
}

// WaitFile переводит пользователя в режим ожидания файла по теме.
func (s *States) WaitFile(userID int64, themeCode string, messageID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:     StateWaitingFile,
		MessageID: messageID,
		ThemeCode: themeCode,
		updatedAt: s.now(),
	}
}

// WaitSupport переводит пользователя в режим ожидания текста/файла
// по выбранной причине обращения.
func (s *States) WaitSupport(userID int64, reason string, messageID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:         StateWaitingSupport,
		MessageID:     messageID,
		SupportReason: reason,
		updatedAt:     s.now(),
	}
}

// WaitRegFirstName — шаг 1/4: ждём имя.
func (s *States) WaitRegFirstName(userID int64, messageID int, tgName, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:       StateWaitingRegFirstName,
		MessageID:   messageID,
		RegTgName:   tgName,
		RegUsername: username,
		updatedAt:   s.now(),
	}
}

// WaitRegLastName — шаг 2/4: ждём фамилию, имя уже есть.
func (s *States) WaitRegLastName(userID int64, messageID int, firstName, tgName, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:        StateWaitingRegLastName,
		MessageID:    messageID,
		RegFirstName: firstName,
		RegTgName:    tgName,
		RegUsername:  username,
		updatedAt:    s.now(),
	}
}

// WaitRegGroup — шаг 3/4: выбор группы кнопками.
func (s *States) WaitRegGroup(userID int64, messageID int, firstName, lastName, tgName, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:        StateWaitingRegGroup,
		MessageID:    messageID,
		RegFirstName: firstName,
		RegLastName:  lastName,
		RegTgName:    tgName,
		RegUsername:  username,
		updatedAt:    s.now(),
	}
}

// WaitRegConfirm — шаг 4/4: сводка и Да/Отмена.
func (s *States) WaitRegConfirm(userID int64, messageID int, firstName, lastName, group, tgName, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = Session{
		State:        StateWaitingRegConfirm,
		MessageID:    messageID,
		RegFirstName: firstName,
		RegLastName:  lastName,
		RegGroup:     group,
		RegTgName:    tgName,
		RegUsername:  username,
		updatedAt:    s.now(),
	}
}

// TakeRegStep атомарно забирает сессию, если её State совпадает с
// expected. Возвращает (Session, true) только одному вызову; остальные
// получают (Session{}, false). Защита от двойной обработки (юзер дважды
// кликнул «Отправить», старый callback после смены шага и т.п.).
func (s *States) TakeRegStep(userID int64, expected State) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.m[userID]
	if !ok || sess.State != expected {
		return Session{}, false
	}
	delete(s.m, userID)
	return sess, true
}

// TakeFile атомарно забирает сессию, если пользователь ждёт файл.
func (s *States) TakeFile(userID int64) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.m[userID]
	if !ok || sess.State != StateWaitingFile {
		return Session{}, false
	}
	if s.now().Sub(sess.updatedAt) > fileWaitTTL {
		delete(s.m, userID)
		return Session{}, false
	}
	delete(s.m, userID)
	return sess, true
}

// TakeSupport атомарно забирает сессию поддержки.
func (s *States) TakeSupport(userID int64) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.m[userID]
	if !ok || sess.State != StateWaitingSupport {
		return Session{}, false
	}
	delete(s.m, userID)
	return sess, true
}

// Clear выводит пользователя из любого режима и забывает последнюю тему.
func (s *States) Clear(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, userID)
	delete(s.lastThemes, userID)
}

// RememberTheme запоминает тему, которую юзер только что открыл.
func (s *States) RememberTheme(userID int64, code string, msgID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastThemes[userID] = lastThemeEntry{
		code:  code,
		setAt: s.now(),
		msgID: msgID,
	}
}

// LastTheme возвращает последнюю открытую тему, если она свежая.
func (s *States) LastTheme(userID int64) (code string, msgID int, hintShown bool, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	e, found := s.lastThemes[userID]
	if !found {
		return "", 0, false, false
	}
	if s.now().Sub(e.setAt) > lastThemeTTL {
		return "", 0, false, false
	}
	return e.code, e.msgID, e.hintShown, true
}

// MarkThemeHintShown помечает, что экран темы превращён в подсказку.
func (s *States) MarkThemeHintShown(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.lastThemes[userID]
	if !ok {
		return
	}
	e.hintShown = true
	s.lastThemes[userID] = e
}

// ClearLastTheme забывает «последнюю открытую тему».
func (s *States) ClearLastTheme(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.lastThemes, userID)
}
