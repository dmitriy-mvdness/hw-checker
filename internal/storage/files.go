// Package storage отвечает за файловое хранилище сдач: раскладку по
// папкам, безопасные имена и атомарную запись через temp + rename.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

// loginRequestTTL — сколько заявка на код считается активной.
const loginRequestTTL = 30 * 24 * time.Hour

// Files раскладывает сдачи по диску.
type Files struct {
	base string

	now func() time.Time
}

// NewFiles создаёт файловое хранилище с указанной корневой папкой.
func NewFiles(base string) *Files {
	return &Files{base: base, now: time.Now}
}

// SaveHomework сохраняет файл сдачи и возвращает путь относительно base.
func (f *Files) SaveHomework(
	student domain.Student,
	theme domain.Theme,
	attempt int,
	originalName string,
	data []byte,
) (string, error) {
	ext := strings.ToLower(filepath.Ext(originalName))
	if ext == "" {
		return "", fmt.Errorf("файл без расширения")
	}

	group := sanitize(student.GroupName)
	if group == "" {
		group = "_no_group"
	}

	themeDir := sanitize(fmt.Sprintf("%s %s", theme.Code, theme.Name))
	ts := f.now().Format("2006-01-02_15-04-05")
	name := fmt.Sprintf("%s_v%d_%s_%s%s",
		ts, attempt,
		sanitize(student.Name),
		sanitize(student.PersonalCode),
		ext,
	)

	relDir := filepath.Join("homework", group, themeDir)
	relPath := filepath.Join(relDir, name)
	absDir := filepath.Join(f.base, relDir)
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", absDir, err)
	}

	tmp, err := os.CreateTemp(absDir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmp.Name()

	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return "", fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close temp: %w", err)
	}

	absPath := filepath.Join(f.base, relPath)
	if err := os.Rename(tmpPath, absPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("rename: %w", err)
	}

	return relPath, nil
}

// Remove удаляет файл по относительному пути.
func (f *Files) Remove(relPath string) error {
	if relPath == "" {
		return nil
	}
	return os.Remove(filepath.Join(f.base, relPath))
}

// sanitize режет по рунам, а не по байтам: кириллица — 2 байта на символ,
// байтовая обрезка могла расколоть букву (битый UTF-8 в имени файла).
// После обрезки убираем хвостовые точки/пробелы: Windows их молча
// отбрасывает, и имя на диске разошлось бы с путём, записанным в БД.
func sanitize(s string) string {
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		`\`, "_", `/`, "_", `:`, "_", `*`, "_", `?`, "_",
		`"`, "_", `<`, "_", `>`, "_", `|`, "_",
	)
	s = replacer.Replace(s)
	s = strings.TrimSpace(s)
	s = strings.Trim(s, ".")

	const maxLen = 60
	r := []rune(s)
	if len(r) > maxLen {
		r = r[:maxLen]
	}
	s = string(r)
	return strings.TrimRight(s, ". ")
}

// loginFileMatches сообщает, является ли имя файла заявкой пользователя.
// Поддерживает три формата:
//   - <score>-3_tg<ID>_DUPLICATE.txt (префикс со score + DUBLICATE);
//   - <score>-3_tg<ID>.txt (префикс со score);
//   - tg<ID>.txt (без префикса, обратная совместимость).
func loginFileMatches(name string, telegramID int64) bool {
	if !strings.HasSuffix(name, ".txt") {
		return false
	}
	nameNoExt := strings.TrimSuffix(name, ".txt")
	base := fmt.Sprintf("tg%d", telegramID)
	// базовый, минимальный: tg<ID>.txt
	if nameNoExt == base {
		return true
	}
	// по умолчанию:<score>-3_tg<ID>.txt
	if strings.HasSuffix(nameNoExt, "_"+base) {
		return true
	}
	// ток в опредленной ситуации: <score>-3_tg<ID>_DUPLICATE.txt
	if strings.HasSuffix(nameNoExt, "_"+base+"_DUPLICATE") {
		return true
	}
	return false
}

// LoginRequestExists — есть ли у пользователя АКТИВНЫЙ запрос кода.
// Проверка по папке-дате и mtime — как раньше, формат файла теперь
// может быть <score>-3_tg<ID>.txt или старый tg<ID>.txt.
func (f *Files) LoginRequestExists(telegramID int64) (bool, error) {
	loginDir := filepath.Join(f.base, "support", "login")
	dates, err := os.ReadDir(loginDir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read login dir: %w", err)
	}

	cutoff := f.now().Add(-loginRequestTTL)
	// Папку-дату сравниваем на уровне дней: полночь папки против now-30d
	// «протушила» бы заявку до суток раньше срока. Точный TTL решает mtime.
	cutoffDate := cutoff.Format("2006-01-02")

	for _, d := range dates {
		if !d.IsDir() {
			continue
		}
		if _, perr := time.Parse("2006-01-02", d.Name()); perr != nil {
			continue
		}
		if d.Name() < cutoffDate {
			continue
		}

		dateDir := filepath.Join(loginDir, d.Name())
		entries, eerr := os.ReadDir(dateDir)
		if eerr != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if !loginFileMatches(e.Name(), telegramID) {
				continue
			}
			info, serr := e.Info()
			if serr != nil {
				continue
			}
			if info.ModTime().Before(cutoff) {
				continue
			}
			return true, nil
		}
	}
	return false, nil
}

// SaveLoginRequest сохраняет заявку на код:
//
//	support/login/<YYYY-MM-DD>/<score>-3_tg<ID>.txt
//
// score — 1, 2 или 3 (результат верификации). score определяет имя
// файла — препод сразу видит приоритет. content — готовый текст,
// собирает сервис (он знает про domain и identity).
//
// Один пользователь — один активный файл: антиспам не даёт создать
// второй, пока не истёк loginRequestTTL.
func (f *Files) SaveLoginRequest(telegramID int64, score int, duplicate bool, content string) (string, error) {
	if score < 1 || score > 3 {
		score = 1
	}
	date := f.now().Format("2006-01-02")
	relDir := filepath.Join("support", "login", date)
	suffix := "DUPLICATE"
	if !duplicate {
		suffix = ""
	}
	var fileName string
	if suffix == "" {
		fileName = fmt.Sprintf("%d-3_tg%d.txt", score, telegramID)
	} else {
		fileName = fmt.Sprintf("%d-3_tg%d_%s.txt", score, telegramID, suffix)
	}
	relPath := filepath.Join(relDir, fileName)
	absPath := filepath.Join(f.base, relPath)
	if err := writeAtomic(absPath, []byte(content)); err != nil {
		return "", err
	}
	return relPath, nil
}

// RemoveLoginRequest удаляет заявку кода во всех датовых папках.
// Поддерживает новый и старый формат имён. Идемпотентна.
func (f *Files) RemoveLoginRequest(telegramID int64) error {
	loginDir := filepath.Join(f.base, "support", "login")
	dates, err := os.ReadDir(loginDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read login dir: %w", err)
	}

	for _, d := range dates {
		if !d.IsDir() {
			continue
		}
		dateDir := filepath.Join(loginDir, d.Name())
		entries, eerr := os.ReadDir(dateDir)
		if eerr != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !loginFileMatches(e.Name(), telegramID) {
				continue
			}
			_ = os.Remove(filepath.Join(dateDir, e.Name()))
		}
		// Если датовая папка опустела — убираем её.
		if remaining, _ := os.ReadDir(dateDir); len(remaining) == 0 {
			_ = os.Remove(dateDir)
		}
	}
	return nil
}

// SaveSupportText сохраняет текстовое обращение.
func (f *Files) SaveSupportText(req domain.SupportRequest) (string, error) {
	ts := f.now().Format("2006-01-02_15-04-05")
	relDir := filepath.Join("support", req.Reason,
		fmt.Sprintf("%s_tg%d", ts, req.TelegramID))

	infoPath := filepath.Join(f.base, relDir, "info.txt")
	content := buildSupportText(req, "", f.now())
	if err := writeAtomic(infoPath, []byte(content)); err != nil {
		return "", err
	}
	return filepath.Join(relDir, "info.txt"), nil
}

// SaveSupportFile сохраняет файл-обращение.
// Порядок: сначала вложение, потом info.txt. Наоборот — при ошибке
// записи файла оставался info.txt, утверждающий, что вложение есть.
// Если info.txt не записался — вложение удаляем, сирот не оставляем.
func (f *Files) SaveSupportFile(req domain.SupportRequest, originalName string, data []byte) (string, error) {
	ts := f.now().Format("2006-01-02_15-04-05")

	origExt := filepath.Ext(originalName)
	ext := strings.ToLower(origExt)

	relDir := filepath.Join("support", req.Reason,
		fmt.Sprintf("%s_tg%d", ts, req.TelegramID))

	base := strings.TrimSuffix(filepath.Base(originalName), origExt)
	fileName := sanitize(base) + ext
	if fileName == ext {
		fileName = "file" + ext
	}
	filePath := filepath.Join(f.base, relDir, fileName)
	if err := writeAtomic(filePath, data); err != nil {
		return "", err
	}

	infoContent := buildSupportText(req, originalName, f.now())
	infoPath := filepath.Join(f.base, relDir, "info.txt")
	if err := writeAtomic(infoPath, []byte(infoContent)); err != nil {
		_ = os.Remove(filePath)
		return "", err
	}

	return filepath.Join(relDir, "info.txt"), nil
}

// writeAtomic пишет файл через временный с последующим rename.
func writeAtomic(absPath string, data []byte) error {
	dir := filepath.Dir(absPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Rename(tmpPath, absPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// buildSupportText собирает info.txt для обращения в поддержку.
//
// Писалось с расчётом на анализатор writestring: литералы и переменные
// идут раздельными WriteString, чтобы не триггерить "Inefficient string
// concatenation". По смыслу то же самое.
func buildSupportText(req domain.SupportRequest, attached string, now time.Time) string {
	var b strings.Builder

	b.WriteString("Причина: ")
	b.WriteString(domain.SupportReasonTitle(req.Reason))
	b.WriteString("\nДата: ")
	b.WriteString(now.Format("2006-01-02 15:04:05"))
	b.WriteString("\n\n")

	if req.StudentName != "" {
		b.WriteString("Студент:\n")
		b.WriteString("  Имя: ")
		b.WriteString(req.StudentName)
		b.WriteString("\n")
		if req.GroupName != "" {
			b.WriteString("  Группа: ")
			b.WriteString(req.GroupName)
			b.WriteString("\n")
		}
		if req.StreamName != "" {
			b.WriteString("  Поток: ")
			b.WriteString(req.StreamName)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("Telegram:\n")
	if req.TelegramName != "" {
		b.WriteString("  Имя: ")
		b.WriteString(req.TelegramName)
		b.WriteString("\n")
	}
	b.WriteString(fmt.Sprintf("  ID: %d\n", req.TelegramID))
	if req.Username != "" {
		b.WriteString("  Username: @")
		b.WriteString(req.Username)
		b.WriteString("\n")
	}
	b.WriteString("  Ссылка: ")
	b.WriteString(req.Link)
	b.WriteString("\n\n")

	if req.Text != "" {
		b.WriteString("Текст обращения:\n")
		b.WriteString(req.Text)
		b.WriteString("\n")
	}
	if attached != "" {
		b.WriteString("Вложение: ")
		b.WriteString(attached)
		b.WriteString("\n")
	}
	return b.String()
}
