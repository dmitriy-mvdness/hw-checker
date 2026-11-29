package applock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrAlreadyRunning — уже работает другой экземпляр приложения.
var ErrAlreadyRunning = errors.New("уже запущен другой экземпляр")

// Lock — эксклюзивная блокировка процесса на файле. Не даёт поднять
// второй экземпляр бота на тех же данных.
//
// Блокировка снимается ОС автоматически при завершении процесса,
// в том числе аварийном, поэтому «протухших» замков не бывает.
type Lock struct {
	file *os.File
	path string
}

// New создаёт файл замка. Сама блокировка ещё не захвачена — нужен TryLock.
func New(path string) (*Lock, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("applock: mkdir %s: %w", dir, err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("applock: open %s: %w", path, err)
	}
	return &Lock{file: f, path: path}, nil
}

// TryLock пытается захватить блокировку. Если файл уже удерживает другой
// процесс, возвращает ErrAlreadyRunning.
func (l *Lock) TryLock() error {
	if err := lockFile(l.file); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrAlreadyRunning, l.path, err)
	}
	return nil
}

// Release снимает блокировку и закрывает файл. Идемпотентен.
func (l *Lock) Release() error {
	if l.file == nil {
		return nil
	}
	_ = unlockFile(l.file)
	err := l.file.Close()
	l.file = nil
	return err
}
