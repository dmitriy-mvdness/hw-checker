// Package main — точка входа Telegram-бота.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/go-telegram/bot"
	"github.com/joho/godotenv"
	"go.uber.org/zap"

	"github.com/dmitriy-mvdness/hw-checker/internal/applock"
	"github.com/dmitriy-mvdness/hw-checker/internal/backup"
	"github.com/dmitriy-mvdness/hw-checker/internal/config"
	"github.com/dmitriy-mvdness/hw-checker/internal/database"
	"github.com/dmitriy-mvdness/hw-checker/internal/handler"
	"github.com/dmitriy-mvdness/hw-checker/internal/identity"
	"github.com/dmitriy-mvdness/hw-checker/internal/lifecycle"
	"github.com/dmitriy-mvdness/hw-checker/internal/logger"
	"github.com/dmitriy-mvdness/hw-checker/internal/network"
	"github.com/dmitriy-mvdness/hw-checker/internal/ratelimit"
	"github.com/dmitriy-mvdness/hw-checker/internal/repository"
	"github.com/dmitriy-mvdness/hw-checker/internal/review"
	"github.com/dmitriy-mvdness/hw-checker/internal/service"
	"github.com/dmitriy-mvdness/hw-checker/internal/session"
	"github.com/dmitriy-mvdness/hw-checker/internal/status"
	"github.com/dmitriy-mvdness/hw-checker/internal/storage"
)

const loginAttemptsPerMinute = 10
const logSyncInterval = 1 * time.Minute
const fatalErrorThreshold = 3

// identityReloadInterval — как часто перезагружаем индекс студентов.
const identityReloadInterval = 12 * time.Hour

func main() {
	_ = godotenv.Load()

	if len(os.Args) > 1 && os.Args[1] == "review" {
		if err := review.Run(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "review:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "stop" {
		if err := lifecycle.RequestStop(lifecycle.DefaultStopFilePath); err != nil {
			fmt.Fprintln(os.Stderr, "stop:", err)
			os.Exit(1)
		}
		fmt.Println("запрос остановки отправлен: бот корректно завершится в течение минуты")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "status" {
		jsonOutput := len(os.Args) > 2 && os.Args[2] == "--json"
		if err := status.Run(jsonOutput); err != nil {
			fmt.Fprintln(os.Stderr, "status:", err)
			os.Exit(1)
		}
		return
	}

	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}

	log, err := logger.New(cfg.Logger)
	if err != nil {
		fmt.Fprintln(os.Stderr, "logger:", err)
		os.Exit(1)
	}

	lifecycle.ClearStale(lifecycle.DefaultStopFilePath)

	err = run(cfg, log)
	if err != nil {
		log.Error("приложение завершилось с ошибкой", zap.Error(err))
	}
	_ = log.Sync()

	if err != nil {
		os.Exit(1)
	}
}

// run собирает зависимости и запускает бота. Возвращает ошибку, чтобы
// main мог залогировать её и выставить код выхода.
func run(cfg *config.Config, log *zap.Logger) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	startTime := time.Now()

	stopWatcher := lifecycle.NewStopWatcher(log, lifecycle.DefaultStopFilePath, cancel)
	go stopWatcher.Start(ctx)

	// Защита от двойного запуска: второй экземпляр не сможет работать
	// с теми же данными. Замок снимается сам при выходе процесса.
	lock, err := applock.New(cfg.Database.StoragePath + ".lock")
	if err != nil {
		return fmt.Errorf("applock: %w", err)
	}
	if err := lock.TryLock(); err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	// Периодически сбрасываем лог на диск, чтобы при падении не потерять хвост.
	go func() {
		ticker := time.NewTicker(logSyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = log.Sync()
			}
		}
	}()

	networkCounters := network.NewNetworkCounters()
	httpClient, err := network.NewHTTPClient(cfg.ProxyURL, log, networkCounters)
	if err != nil {
		return fmt.Errorf("http client: %w", err)
	}
	if cfg.ProxyURL == "" {
		log.Info("прокси не задан, идём напрямую")
	} else {
		log.Info("используем прокси", zap.String("url", cfg.ProxyURL))
	}

	if err := database.RunMigrations(log, cfg.Database.StoragePath); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}

	// Если бот упал между rename при горячей замене — приводим файлы в порядок.
	if err := database.RecoverSnapshot(log, cfg.Database.SnapshotPath); err != nil {
		return fmt.Errorf("snapshot recovery: %w", err)
	}
	db, err := database.Open(log, cfg.Database.SnapshotPath, cfg.Database.StoragePath)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = db.Close() }()

	database.CheckSnapshotFreshness(log, cfg.Database.SnapshotPath,
		time.Duration(cfg.Database.SnapshotMaxAgeHours)*time.Hour)

	identityIdx, err := identity.Load(db.Snapshot, log)
	if err != nil {
		return fmt.Errorf("identity index: %w", err)
	}
	log.Info("индекс студентов загружен",
		zap.Int("students", identityIdx.Len()),
		zap.Int("groups", len(identityIdx.Groups())),
	)

	// Фоновая перезагрузка индекса.
	go func() {
		ticker := time.NewTicker(identityReloadInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rctx, rcancel := context.WithTimeout(ctx, 60*time.Second)
				if err := identityIdx.Reload(rctx); err != nil {
					log.Warn("не удалось перезагрузить индекс студентов", zap.Error(err))
				} else {
					log.Info("индекс студентов перезагружен",
						zap.Int("students", identityIdx.Len()),
						zap.Int("groups", len(identityIdx.Groups())),
					)
				}
				rcancel()
			}
		}
	}()

	accounts := repository.NewAccounts(db.Storage)
	students := repository.NewStudents(db.Snapshot)
	homework := repository.NewHomework(db.Snapshot)
	submissions := repository.NewSubmissions(db.Storage)
	news := repository.NewNews(db.Storage)
	files := storage.NewFiles(cfg.Files.HomeworkDir)
	authStates := session.NewStates()
	loginLimiter := ratelimit.New(loginAttemptsPerMinute)
	defer loginLimiter.Close()

	svc := service.New(
		accounts, students, homework, submissions, news, files,
		identityIdx, loginLimiter, log,
		service.ServiceConfig{
			MaxSubmissions: cfg.Files.MaxSubmissionsPerTheme,
			MaxFileSize:    cfg.Files.MaxFileSizeBytes,
			AllowedExts:    cfg.Files.AllowedExts,
		},
	)

	statusPath := status.StatusFilePath(cfg.Database.StoragePath)
	go status.WriteLoop(ctx, statusPath, svc.Counters(), networkCounters, startTime)

	h := handler.New(svc, authStates, log, httpClient, cfg)

	// Таймаут 120с — для long-polling API-запросов бота (getUpdates до 50с).
	fw := newFatalWatcher(log, cancel, fatalErrorThreshold)

	b, err := bot.New(cfg.TelegramToken,
		bot.WithHTTPClient(120*time.Second, httpClient),
		bot.WithErrorsHandler(fw.wrap(logger.BotErrorsHandler(log))),
		bot.WithDebugHandler(logger.BotDebugHandler(log)),
	)
	if err != nil {
		return fmt.Errorf("telegram bot: %w", err)
	}
	h.Register(b)

	// Не критично: без команд бот работает, просто не будет списка в кнопке "Меню".
	if err := h.SetCommands(ctx, b); err != nil {
		log.Warn("не удалось зарегистрировать команды", zap.Error(err))
	}

	// Синхронизация новостей: что нового появилось в snapshot с прошлого запуска.
	if err := svc.SyncNews(ctx); err != nil {
		log.Warn("не удалось синхронизировать новости", zap.Error(err))
	}

	var watcher *database.SnapshotWatcher
	if cfg.Database.WatchEnabled {
		watcher = database.NewSnapshotWatcher(
			db.Snapshot,
			repository.NewMeta(db.Storage),
			log,
			database.WatchConfig{
				Path:     cfg.Database.SnapshotPath,
				Interval: time.Duration(cfg.Database.WatchIntervalSeconds) * time.Second,
				MaxAge:   time.Duration(cfg.Database.SnapshotMaxAgeHours) * time.Hour,
			},
			func(ctx context.Context) (database.SwapStats, error) {
				if err := identityIdx.Reload(ctx); err != nil {
					return database.SwapStats{}, fmt.Errorf("reload индекса: %w", err)
				}
				stats := database.SwapStats{
					Students: identityIdx.Len(),
					Groups:   len(identityIdx.Groups()),
				}
				res, err := svc.SyncNewsDetailed(ctx)
				stats.NewsAdded = res.Added
				stats.NewsRemoved = res.Removed
				if err != nil {
					return stats, fmt.Errorf("синхронизация новостей: %w", err)
				}
				return stats, nil
			},
		)
		watcher.Start(ctx)
	} else {
		log.Info("snapshot watcher: отключён (SNAPSHOT_WATCH_ENABLED=false)")
	}

	var bk *backup.Backuper
	if cfg.Backup.Enabled {
		bk = backup.New(db.Storage, repository.NewMeta(db.Storage), log, backup.Config{
			Dir:             cfg.Backup.Dir,
			UploadsDir:      cfg.Files.HomeworkDir,
			StorageDBPath:   cfg.Database.StoragePath,
			Interval:        time.Duration(cfg.Backup.IntervalHours) * time.Hour,
			UploadsInterval: time.Duration(cfg.Backup.UploadsIntervalHours) * time.Hour,
			Keep:            time.Duration(cfg.Backup.KeepDays) * 24 * time.Hour,
			Uploads:         cfg.Backup.Uploads,
			CleanupAccepted: cfg.Backup.CleanupAccepted,
		})
		bk.Start(ctx)
	} else {
		log.Info("backup: отключён (BACKUP_ENABLED=false)")
	}

	log.Info("бот запущен", zap.String("env", cfg.Logger.Environment))
	b.Start(ctx)

	// Дренаж: b.Start вернулся, ждём уже начатые обработчики.
	shutdownCtx, cancelShutdown := context.WithTimeout(
		context.Background(), 60*time.Second)
	defer cancelShutdown()

	var shutdownWG sync.WaitGroup
	shutdownWG.Add(1)
	go func() {
		defer shutdownWG.Done()
		h.Shutdown(shutdownCtx)
	}()
	if bk != nil {
		shutdownWG.Add(1)
		go func() {
			defer shutdownWG.Done()
			bk.Wait(shutdownCtx)
		}()
	}
	if watcher != nil {
		shutdownWG.Add(1)
		go func() {
			defer shutdownWG.Done()
			watcher.Wait(shutdownCtx)
		}()
	}
	shutdownWG.Wait()

	httpClient.CloseIdleConnections()
	log.Info("бот остановлен")

	if ferr := fw.fatalError(); ferr != nil {
		return fmt.Errorf("бот остановлен из-за фатальных ошибок: %w", ferr)
	}
	return nil
}
