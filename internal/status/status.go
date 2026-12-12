package status

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/dmitriy-mvdness/hw-checker/internal/config"
	"github.com/dmitriy-mvdness/hw-checker/internal/database"
	"github.com/dmitriy-mvdness/hw-checker/internal/network"
	"github.com/dmitriy-mvdness/hw-checker/internal/service"
	"github.com/dmitriy-mvdness/hw-checker/internal/version"
)

// staleThreshold — сколько статус-файл считается свежим.
const staleThreshold = 35 * time.Second

// RuntimeCounters — сериализуемое представление счётчиков для status.json.
type RuntimeCounters struct {
	Submissions     int64 `json:"submissions"`
	Logins          int64 `json:"logins"`
	SupportRequests int64 `json:"support_requests"`
	RateLimited     int64 `json:"rate_limited"`
	NetworkErrors   int64 `json:"network_errors"`
}

// State — состояние работающего бота, записываемое в status.json.
type State struct {
	StartedAt time.Time       `json:"started_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Counters  RuntimeCounters `json:"counters"`
}

// WriteLoop периодически пишет текущие значения счётчиков в status.json.
// Завершается при отмене ctx.
func WriteLoop(
	ctx context.Context,
	path string,
	svc *service.Counters,
	net *network.NetworkCounters,
	startedAt time.Time,
) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	writeOnce(path, svc, net, startedAt)
	for {
		select {
		case <-ctx.Done():
			// Файл удаляется, чтобы статус не показывал «работает»
			// после штатной остановки.
			_ = os.Remove(path)
			return
		case <-ticker.C:
			writeOnce(path, svc, net, startedAt)
		}
	}
}

func writeOnce(
	path string,
	svc *service.Counters,
	net *network.NetworkCounters,
	startedAt time.Time,
) {
	state := State{StartedAt: startedAt, UpdatedAt: time.Now()}
	if svc != nil {
		state.Counters.Submissions = svc.Submissions.Load()
		state.Counters.Logins = svc.Logins.Load()
		state.Counters.SupportRequests = svc.SupportRequests.Load()
	}
	if net != nil {
		state.Counters.RateLimited = net.RateLimited.Load()
		state.Counters.NetworkErrors = net.NetworkErrors.Load()
	}
	_ = WriteState(path, state)
}

// WriteState атомарно записывает состояние в файл через temp + rename.
func WriteState(path string, state State) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".status-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := json.NewEncoder(tmp).Encode(state); err != nil {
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
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// ReadState читает состояние из status.json.
// Возвращает (nil, nil), если файл отсутствует.
func ReadState(path string) (*State, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var state State
	if err := json.NewDecoder(f).Decode(&state); err != nil {
		return nil, err
	}
	return &state, nil
}

// StatusFilePath возвращает путь к status.json рядом со storage.db.
func StatusFilePath(storageDBPath string) string {
	return filepath.Join(filepath.Dir(storageDBPath), "status.json")
}

// Report — полный отчёт для вывода человеком или машиной (--json).
type Report struct {
	Running       bool             `json:"running"`
	Stale         bool             `json:"stale"`
	StartedAt     *time.Time       `json:"started_at,omitempty"`
	UptimeSeconds *int64           `json:"uptime_seconds,omitempty"`
	UpdatedAt     *time.Time       `json:"updated_at,omitempty"`
	Version       string           `json:"version"`
	Snapshot      SnapshotReport   `json:"snapshot"`
	Storage       StorageReport    `json:"storage"`
	Counters      *RuntimeCounters `json:"counters,omitempty"`
	Backup        BackupReport     `json:"backup"`
}

type SnapshotReport struct {
	Available  bool   `json:"available"`
	Error      string `json:"error,omitempty"`
	AgeSeconds int64  `json:"age_seconds"`
	SizeBytes  int64  `json:"size_bytes"`
	Students   int64  `json:"students"`
	Groups     int64  `json:"groups"`
}

type StorageReport struct {
	Available     bool   `json:"available"`
	Error         string `json:"error,omitempty"`
	SizeBytes     int64  `json:"size_bytes"`
	Accounts      int64  `json:"accounts"`
	Submissions   int64  `json:"submissions"`
	PendingReview int64  `json:"pending_review"`
	LoginRequests int64  `json:"login_requests"`
}

type BackupReport struct {
	Enabled       bool       `json:"enabled"`
	LastDBAt      *time.Time `json:"last_db_at,omitempty"`
	LastUploadsAt *time.Time `json:"last_uploads_at,omitempty"`
}

// Run собирает отчёт и печатает его: человекочитаемо или в JSON при jsonOutput.
// Миграции не применяются, записи в БД нет — только чтение.
func Run(jsonOutput bool) error {
	cfg := config.Load()
	if cfg.Database.SnapshotPath == "" || cfg.Database.StoragePath == "" {
		return errors.New("пути к базам не заданы (SNAPSHOT_DB_PATH / STORAGE_DB_PATH)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rep := collectReport(ctx, cfg)
	if jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	printHuman(rep)
	return nil
}

func collectReport(ctx context.Context, cfg *config.Config) *Report {
	rep := &Report{Version: version.Version}

	statusPath := StatusFilePath(cfg.Database.StoragePath)
	state, _ := ReadState(statusPath)
	if state != nil {
		started := state.StartedAt
		updated := state.UpdatedAt
		if updated.IsZero() {
			if fi, err := os.Stat(statusPath); err == nil {
				updated = fi.ModTime()
			}
		}
		rep.StartedAt = &started
		rep.UpdatedAt = &updated
		rep.Counters = &state.Counters
		if time.Since(updated) <= staleThreshold {
			rep.Running = true
			secs := int64(time.Since(started).Seconds())
			rep.UptimeSeconds = &secs
		} else {
			rep.Stale = true
		}
	}

	fillSnapshot(ctx, cfg.Database.SnapshotPath, &rep.Snapshot)

	var storageDB *sql.DB
	if _, err := os.Stat(cfg.Database.StoragePath); err == nil {
		if db, oerr := openStorage(cfg.Database.StoragePath); oerr == nil {
			storageDB = db
			defer func() { _ = storageDB.Close() }()
		}
	}
	fillStorage(ctx, cfg, storageDB, &rep.Storage)
	fillBackup(ctx, cfg, storageDB, &rep.Backup)
	return rep
}

func fillSnapshot(ctx context.Context, path string, rep *SnapshotReport) {
	fi, err := os.Stat(path)
	if err != nil {
		rep.Error = "файл недоступен"
		return
	}
	rep.SizeBytes = fi.Size()
	rep.AgeSeconds = int64(time.Since(fi.ModTime()).Seconds())

	db, err := openReadOnly(path)
	if err != nil {
		rep.Error = err.Error()
		return
	}
	defer func() { _ = db.Close() }()

	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM students`).Scan(&rep.Students); err != nil {
		rep.Error = "нет таблицы students"
		return
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "groups"`).Scan(&rep.Groups); err != nil {
		rep.Error = "нет таблицы groups"
		return
	}
	rep.Available = true
}

func fillStorage(ctx context.Context, cfg *config.Config, db *sql.DB, rep *StorageReport) {
	rep.LoginRequests = int64(countLoginRequests(cfg.Files.HomeworkDir))
	fi, err := os.Stat(cfg.Database.StoragePath)
	if err != nil {
		rep.Error = "файл недоступен"
		return
	}
	rep.SizeBytes = fi.Size()
	if db == nil {
		rep.Error = "не удалось открыть БД"
		return
	}
	var accounts int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts`).Scan(&accounts); err != nil {
		rep.Error = "storage не инициализирован"
		return
	}
	rep.Available = true
	rep.Accounts = accounts

	var submissions int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions`).Scan(&submissions); err == nil {
		rep.Submissions = submissions
	}

	var pendingReview int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM submissions WHERE review_status = 1`).Scan(&pendingReview); err == nil {
		rep.PendingReview = pendingReview
	}
}

func fillBackup(ctx context.Context, cfg *config.Config, db *sql.DB, rep *BackupReport) {
	rep.Enabled = cfg.Backup.Enabled
	if db == nil {
		return
	}
	rep.LastDBAt = readMetaTime(ctx, db, "last_backup_db_at")
	rep.LastUploadsAt = readMetaTime(ctx, db, "last_backup_uploads_at")
}

func readMetaTime(ctx context.Context, db *sql.DB, key string) *time.Time {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err != nil || v == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	return &t
}

// openReadOnly открывает snapshot только для чтения.
func openReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", database.BuildDSN(path,
		"mode=ro",
		"_pragma=busy_timeout(5000)",
	))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// openStorage открывает БД бота. Только SELECT-запросы: в WAL-режиме
// чтение безопасно параллельно с работающим ботом.
func openStorage(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", database.BuildDSN(path,
		"_pragma=busy_timeout(5000)",
	))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// loginRequestTTL — срок активности заявки на код (как в storage.Files)
const loginRequestTTL = 30 * 24 * time.Hour

// countLoginRequests считает только активные заявки:
// папка-дата не старше TTL и mtime файла не старше TTL.
func countLoginRequests(uploadsDir string) int {
	loginDir := filepath.Join(uploadsDir, "support", "login")
	dates, err := os.ReadDir(loginDir)
	if err != nil {
		return 0
	}
	cutoff := time.Now().Add(-loginRequestTTL)
	cutoffDate := cutoff.Format("2006-01-02")
	count := 0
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
		entries, eerr := os.ReadDir(filepath.Join(loginDir, d.Name()))
		if eerr != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
				continue
			}
			info, ierr := e.Info()
			if ierr != nil || info.ModTime().Before(cutoff) {
				continue
			}
			count++
		}
	}
	return count
}

func printHuman(rep *Report) {
	switch {
	case rep.Running:
		fmt.Printf("🤖 Бот работает %s (с %s)\n",
			formatUptime(time.Duration(*rep.UptimeSeconds)*time.Second),
			rep.StartedAt.Format("02.01.2006 15:04"))
	case rep.Stale:
		fmt.Printf("🤖 Бот не отвечает (последние данные %s)\n",
			formatAge(time.Since(*rep.UpdatedAt)))
	default:
		fmt.Println("🤖 Бот сейчас не запущен")
	}
	fmt.Printf("Версия: %s\n\n", rep.Version)

	if rep.Snapshot.Available {
		fmt.Printf("📸 Snapshot: обновлён %s назад, размер %s\n",
			formatAge(time.Duration(rep.Snapshot.AgeSeconds)*time.Second),
			formatBytes(rep.Snapshot.SizeBytes))
		fmt.Printf("   Студентов: %d, групп: %d\n", rep.Snapshot.Students, rep.Snapshot.Groups)
	} else {
		fmt.Printf("📸 Snapshot: недоступен (%s)\n", rep.Snapshot.Error)
	}
	fmt.Println()

	if rep.Storage.Available {
		fmt.Printf("💾 Storage: %s\n", formatBytes(rep.Storage.SizeBytes))
		fmt.Printf("   Аккаунтов: %d, сдач: %d, на проверке: %d, заявок на код: %d\n",
			rep.Storage.Accounts, rep.Storage.Submissions,
			rep.Storage.PendingReview, rep.Storage.LoginRequests)
	} else {
		fmt.Printf("💾 Storage: %s, заявок на код: %d\n",
			rep.Storage.Error, rep.Storage.LoginRequests)
	}
	fmt.Println()

	if rep.Counters != nil {
		fmt.Println("📊 С момента запуска:")
		fmt.Printf("   Сдач: %d, входов: %d, обращений: %d\n",
			rep.Counters.Submissions, rep.Counters.Logins, rep.Counters.SupportRequests)
		fmt.Printf("   429 от Telegram: %d, сетевых ошибок: %d\n",
			rep.Counters.RateLimited, rep.Counters.NetworkErrors)
		fmt.Println()
	}

	switch {
	case rep.Backup.LastDBAt != nil:
		fmt.Printf("💾 Последний бэкап: %s (%s назад)\n",
			rep.Backup.LastDBAt.Format("02.01.2006 15:04"),
			formatAge(time.Since(*rep.Backup.LastDBAt)))
	case rep.Backup.Enabled:
		fmt.Println("💾 Последний бэкап: ещё не было")
	default:
		fmt.Println("💾 Бэкап: отключён")
	}
}

func formatUptime(d time.Duration) string {
	total := int(d.Seconds())
	days := total / 86400
	hours := (total % 86400) / 3600
	if days > 0 {
		return fmt.Sprintf("%d д %d ч", days, hours)
	}
	mins := (total % 3600) / 60
	if hours > 0 {
		return fmt.Sprintf("%d ч %d мин", hours, mins)
	}
	return fmt.Sprintf("%d мин", mins)
}

func formatAge(d time.Duration) string {
	if d < time.Minute {
		return "только что"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d мин", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d ч", int(d.Hours()))
	}
	return fmt.Sprintf("%d д", int(d.Hours())/24)
}

func formatBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f ГБ", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f МБ", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f КБ", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d Б", n)
	}
}
