package backup

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Допуск на грубую гранулярность mtime (FAT/exFAT — 2 с).
// Файлы в uploads иммутабельны (writeAtomic), ложных пропусков не будет.
const mtimeTolerance = 2 * time.Second

type fileTask struct {
	rel   string
	size  int64
	mtime time.Time
}

type uploadPlan struct {
	tasks      []fileTask // что нужно скопировать
	pending    int64      // суммарный размер задач
	totalSize  int64      // размер всех файлов uploads
	totalFiles int
}

type copyStats struct {
	copied  int
	skipped int
	bytes   int64
}

// planUploads обходит uploads и формирует план копирования недостающих файлов.
func (b *Backuper) planUploads() (uploadPlan, error) {
	var p uploadPlan
	root := b.cfg.UploadsDir

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if os.IsNotExist(werr) && path == root {
				return nil
			}
			return werr
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".tmp-") {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}

		p.totalFiles++
		p.totalSize += info.Size()

		dst := filepath.Join(b.uploadsDir(), rel)
		if di, serr := os.Stat(dst); serr == nil &&
			di.Size() == info.Size() && mtimeClose(di.ModTime(), info.ModTime()) {
			return nil
		}

		p.tasks = append(p.tasks, fileTask{rel: rel, size: info.Size(), mtime: info.ModTime()})
		p.pending += info.Size()
		return nil
	})
	if err != nil {
		return uploadPlan{}, err
	}
	return p, nil
}

// mtimeClose сравнивает mtime с учётом допуска mtimeTolerance.
func mtimeClose(a, b time.Time) bool {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	return d <= mtimeTolerance
}

// copyUploads копирует файлы из плана, прерываясь по ctx.
func (b *Backuper) copyUploads(ctx context.Context, plan uploadPlan) (copyStats, error) {
	st := copyStats{skipped: plan.totalFiles - len(plan.tasks)}
	for _, t := range plan.tasks {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		src := filepath.Join(b.cfg.UploadsDir, t.rel)
		dst := filepath.Join(b.uploadsDir(), t.rel)
		if err := copyFile(src, dst, t.mtime); err != nil {
			return st, fmt.Errorf("копирование %s: %w", t.rel, err)
		}
		st.copied++
		st.bytes += t.size
	}
	return st, nil
}

// copyFile — стриминг + temp + rename + сохранение mtime. Прерванный запуск
// не оставляет «готовых» полуфайлов, следующий Run докачивает недостающее.
func copyFile(src, dst string, mtime time.Time) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := io.Copy(tmp, in); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chtimes(tmpPath, mtime, mtime); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
