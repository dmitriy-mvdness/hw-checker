package backup

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
)

// rotate удаляет снимки старше Keep, но всегда оставляет самый свежий
// валидный — иначе после простоя дольше Keep удалятся все бэкапы.
// .BAD ротируется тем же правилом. Файлы uploads не удаляются никогда.
// Keep == 0 — ротация отключена.
func (b *Backuper) rotate() error {
	if b.cfg.Keep <= 0 {
		return nil
	}
	entries, err := os.ReadDir(b.dbDir())
	if err != nil {
		return err
	}

	type snap struct {
		path  string
		mtime time.Time
		bad   bool
	}
	var snaps []snap
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "storage-") {
			continue
		}
		bad := strings.HasSuffix(name, ".db.BAD")
		if !bad && !strings.HasSuffix(name, ".db") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		snaps = append(snaps, snap{
			path:  filepath.Join(b.dbDir(), name),
			mtime: info.ModTime(),
			bad:   bad,
		})
	}

	var newest *snap
	for i := range snaps {
		if snaps[i].bad {
			continue
		}
		if newest == nil || snaps[i].mtime.After(newest.mtime) {
			newest = &snaps[i]
		}
	}

	cutoff := b.now().Add(-b.cfg.Keep)
	deleted, kept := 0, 0
	var oldest time.Time

	for i := range snaps {
		s := &snaps[i]
		if s != newest && s.mtime.Before(cutoff) {
			if rerr := os.Remove(s.path); rerr != nil {
				b.log.Warn("backup: не удалось удалить старый снимок",
					zap.String("path", s.path), zap.Error(rerr))
			} else {
				deleted++
				continue
			}
		}
		kept++
		if oldest.IsZero() || s.mtime.Before(oldest) {
			oldest = s.mtime
		}
	}

	fields := []zap.Field{
		zap.Int("deleted", deleted),
		zap.Int("kept", kept),
	}
	if !oldest.IsZero() {
		fields = append(fields, zap.Time("oldest", oldest))
	}
	b.log.Debug("backup: ротация", fields...)
	return nil
}
