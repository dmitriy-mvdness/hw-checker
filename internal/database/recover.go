package database

import (
	"context"
	"fmt"
	"os"
	"time"

	"go.uber.org/zap"
)

const recoveryTimeout = 60 * time.Second

// RecoverSnapshot приводит файлы snapshot в согласованное состояние ДО открытия
// пула: бот мог упасть между двумя rename, и боевого файла тогда нет.
//
// Файлы .new.broken* не трогаем никогда — их смотрит админ.
func RecoverSnapshot(log *zap.Logger, livePath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), recoveryTimeout)
	defer cancel()

	sp := newSwapPaths(livePath)

	if _, err := os.Stat(sp.live); err == nil {
		if _, oerr := os.Stat(sp.old); oerr == nil {
			log.Warn("snapshot: найден .old после сбоя — оставляю как страховку, удалится при следующей успешной замене",
				zap.String("path", sp.old))
		}
		return nil
	}

	if _, err := os.Stat(sp.old); err == nil {
		if rerr := renameWithRetry(ctx, sp.old, sp.live); rerr != nil {
			return fmt.Errorf("восстановить snapshot из .old: %w", rerr)
		}
		log.Warn("восстановлен snapshot.db из .old после сбоя",
			zap.String("path", sp.live))
		return nil
	}

	if _, err := os.Stat(sp.incoming); err == nil {
		if _, verr := validateSnapshotFile(ctx, sp.incoming); verr != nil {
			log.Error("snapshot.db отсутствует, а .new не прошёл проверку — оставляю файл как есть",
				zap.String("path", sp.incoming), zap.Error(verr))
			return nil
		}
		if rerr := renameWithRetry(ctx, sp.incoming, sp.live); rerr != nil {
			return fmt.Errorf("восстановить snapshot из .new: %w", rerr)
		}
		log.Warn("восстановлен snapshot.db из .new после сбоя",
			zap.String("path", sp.live))
		return nil
	}

	// Ни одного файла нет: дальше openSnapshotDB выдаст штатное
	// «файл не найден (сделайте выгрузку из 1С)».
	return nil
}
