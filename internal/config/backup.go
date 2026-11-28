package config

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// validateBackupDirs запрещает совпадение и вложенность каталогов в обе стороны:
// backup внутри uploads попадёт в собственный бэкап, uploads внутри backup —
// копирование каталога в самого себя.
func validateBackupDirs(backupDir, uploadsDir string) error {
	if backupDir == "" || uploadsDir == "" {
		return fmt.Errorf("BACKUP_DIR и UPLOADS_DIR должны быть заданы")
	}
	if pathsOverlap(absClean(backupDir), absClean(uploadsDir)) {
		return fmt.Errorf(
			"BACKUP_DIR (%s) и UPLOADS_DIR (%s) не должны совпадать или находиться внутри друг друга",
			backupDir, uploadsDir)
	}
	return nil
}

// absClean возвращает абсолютный очищенный путь; при ошибке — исходный очищенный.
func absClean(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	return filepath.Clean(abs)
}

// pathsOverlap сообщает, совпадают ли пути или один вложен в другой (без учёта регистра на Windows).
func pathsOverlap(a, b string) bool {
	if runtime.GOOS == "windows" {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	return a == b || isInside(a, b) || isInside(b, a)
}

// isInside сообщает, лежит ли child внутри parent.
func isInside(parent, child string) bool {
	return strings.HasPrefix(child, parent+string(filepath.Separator))
}
