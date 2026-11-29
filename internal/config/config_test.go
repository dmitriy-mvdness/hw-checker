package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unsetAll сбрасывает все переменные окружения, читаемые Load.
func unsetAll(t *testing.T) {
	t.Helper()
	keys := []string{
		"TELEGRAM_TOKEN", "PROXY_URL",
		"APP_ENV", "LOG_LEVEL", "LOG_ENABLED", "LOG_DIR",
		"LOG_MAX_SIZE_MB", "LOG_MAX_FILES", "LOG_MAX_AGE_DAYS", "LOG_COMPRESS",
		"SNAPSHOT_DB_PATH", "STORAGE_DB_PATH",
		"SNAPSHOT_WATCH_ENABLED", "SNAPSHOT_WATCH_INTERVAL_SECONDS",
		"UPLOADS_DIR", "MAX_FILE_SIZE_MB", "ALLOWED_FILE_EXTS",
		"MAX_SUBMISSIONS_PER_THEME",
		"SUPPORT_USERNAME", "SNAPSHOT_MAX_AGE_HOURS",
		"BACKUP_ENABLED", "BACKUP_DIR", "BACKUP_INTERVAL_HOURS",
		"BACKUP_KEEP_DAYS", "BACKUP_UPLOADS",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
}

func TestLoad_Defaults(t *testing.T) {
	unsetAll(t)
	cfg := Load()

	require.NotNil(t, cfg)
	assert.Equal(t, "", cfg.TelegramToken)
	assert.Equal(t, "", cfg.ProxyURL)

	assert.Equal(t, "production", cfg.Logger.Environment)
	assert.Equal(t, "info", cfg.Logger.Level)
	assert.True(t, cfg.Logger.Enabled)
	assert.Equal(t, "data/logs", cfg.Logger.Dir)
	assert.Equal(t, 10, cfg.Logger.MaxSizeMB)
	assert.Equal(t, 7, cfg.Logger.MaxFiles)
	assert.Equal(t, 30, cfg.Logger.MaxAgeDays)
	assert.True(t, cfg.Logger.Compress)

	assert.Equal(t, "", cfg.SupportUsername)
	assert.Equal(t, 72, cfg.Database.SnapshotMaxAgeHours)
	assert.Equal(t, "data/snapshot.db", cfg.Database.SnapshotPath)
	assert.Equal(t, "data/storage.db", cfg.Database.StoragePath)

	assert.Equal(t, "data/uploads/", cfg.Files.HomeworkDir)
	assert.EqualValues(t, 20*1024*1024, cfg.Files.MaxFileSizeBytes)
	assert.Equal(t,
		[]string{"pdf", "doc", "docx", "xls", "xlsx", "zip", "rar", "7z"},
		cfg.Files.AllowedExts,
	)
	assert.Equal(t, 3, cfg.Files.MaxSubmissionsPerTheme)
}

func TestLoad_FromEnv(t *testing.T) {
	unsetAll(t)
	t.Setenv("TELEGRAM_TOKEN", "abc:123")
	t.Setenv("PROXY_URL", "socks5://127.0.0.1:9150")
	t.Setenv("APP_ENV", "development")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_ENABLED", "false")
	t.Setenv("LOG_DIR", "/tmp/logs")
	t.Setenv("LOG_MAX_SIZE_MB", "5")
	t.Setenv("LOG_MAX_FILES", "3")
	t.Setenv("LOG_MAX_AGE_DAYS", "14")
	t.Setenv("LOG_COMPRESS", "no")
	t.Setenv("SNAPSHOT_DB_PATH", "/var/data/snap.db")
	t.Setenv("STORAGE_DB_PATH", "/var/data/stor.db")
	t.Setenv("UPLOADS_DIR", "/var/uploads")
	t.Setenv("MAX_FILE_SIZE_MB", "5")
	t.Setenv("ALLOWED_FILE_EXTS", "PDF, DocX")
	t.Setenv("MAX_SUBMISSIONS_PER_THEME", "10")
	t.Setenv("SUPPORT_USERNAME", "teacher_user")
	t.Setenv("SNAPSHOT_MAX_AGE_HOURS", "24")

	cfg := Load()

	assert.Equal(t, "abc:123", cfg.TelegramToken)
	assert.Equal(t, "socks5://127.0.0.1:9150", cfg.ProxyURL)
	assert.Equal(t, "development", cfg.Logger.Environment)
	assert.Equal(t, "debug", cfg.Logger.Level)
	assert.False(t, cfg.Logger.Enabled)
	assert.Equal(t, "/tmp/logs", cfg.Logger.Dir)
	assert.Equal(t, 5, cfg.Logger.MaxSizeMB)
	assert.Equal(t, 3, cfg.Logger.MaxFiles)
	assert.Equal(t, 14, cfg.Logger.MaxAgeDays)
	assert.False(t, cfg.Logger.Compress)
	assert.Equal(t, "teacher_user", cfg.SupportUsername)
	assert.Equal(t, 24, cfg.Database.SnapshotMaxAgeHours)
	assert.Equal(t, "/var/data/snap.db", cfg.Database.SnapshotPath)
	assert.Equal(t, "/var/data/stor.db", cfg.Database.StoragePath)
	assert.Equal(t, "/var/uploads", cfg.Files.HomeworkDir)
	assert.EqualValues(t, 5*1024*1024, cfg.Files.MaxFileSizeBytes)
	assert.Equal(t, []string{"pdf", "docx"}, cfg.Files.AllowedExts)
	assert.Equal(t, 10, cfg.Files.MaxSubmissionsPerTheme)
}

func TestLoad_FallbackOnGarbage(t *testing.T) {
	unsetAll(t)
	t.Setenv("LOG_MAX_FILES", "abc")
	t.Setenv("LOG_MAX_SIZE_MB", "-1")
	t.Setenv("LOG_ENABLED", "maybe")
	t.Setenv("MAX_FILE_SIZE_MB", "0")
	t.Setenv("MAX_SUBMISSIONS_PER_THEME", "xx")

	cfg := Load()

	assert.Equal(t, 7, cfg.Logger.MaxFiles)
	assert.Equal(t, 10, cfg.Logger.MaxSizeMB)
	assert.True(t, cfg.Logger.Enabled)
	assert.EqualValues(t, 20*1024*1024, cfg.Files.MaxFileSizeBytes)
	assert.Equal(t, 3, cfg.Files.MaxSubmissionsPerTheme)
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(cfg *Config)
		wantSub string // подстрока ожидаемой ошибки; "" == ошибки быть не должно
	}{
		{
			name:    "всё задано",
			mutate:  func(cfg *Config) {},
			wantSub: "",
		},
		{
			name: "нет токена",
			mutate: func(cfg *Config) {
				cfg.TelegramToken = ""
			},
			wantSub: "TELEGRAM_TOKEN",
		},
		{
			name: "нет snapshot",
			mutate: func(cfg *Config) {
				cfg.Database.SnapshotPath = ""
			},
			wantSub: "пути к базам",
		},
		{
			name: "нет storage",
			mutate: func(cfg *Config) {
				cfg.Database.StoragePath = ""
			},
			wantSub: "пути к базам",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsetAll(t)
			t.Setenv("TELEGRAM_TOKEN", "tok")
			cfg := Load()
			tt.mutate(cfg)

			err := cfg.Validate()
			if tt.wantSub == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantSub)
		})
	}
}

func TestLoad_BackupDefaults(t *testing.T) {
	unsetAll(t)
	cfg := Load()
	assert.True(t, cfg.Backup.Enabled)
	assert.Equal(t, "backup", cfg.Backup.Dir)
	assert.Equal(t, 24, cfg.Backup.IntervalHours)
	assert.Equal(t, 14, cfg.Backup.KeepDays)
	assert.True(t, cfg.Backup.Uploads)
}

func TestLoad_BackupFromEnv(t *testing.T) {
	unsetAll(t)
	t.Setenv("BACKUP_ENABLED", "false")
	t.Setenv("BACKUP_DIR", "D:/backups")
	t.Setenv("BACKUP_INTERVAL_HOURS", "12")
	t.Setenv("BACKUP_KEEP_DAYS", "7")
	t.Setenv("BACKUP_UPLOADS", "false")

	cfg := Load()
	assert.False(t, cfg.Backup.Enabled)
	assert.Equal(t, "D:/backups", cfg.Backup.Dir)
	assert.Equal(t, 12, cfg.Backup.IntervalHours)
	assert.Equal(t, 7, cfg.Backup.KeepDays)
	assert.False(t, cfg.Backup.Uploads)
}

func TestLoad_BackupKeepZero(t *testing.T) {
	unsetAll(t)
	t.Setenv("BACKUP_KEEP_DAYS", "0")
	cfg := Load()
	assert.Equal(t, 0, cfg.Backup.KeepDays, "0 — валидное значение: не ротировать")
}

func TestLoad_BackupGarbageFallsBack(t *testing.T) {
	unsetAll(t)
	t.Setenv("BACKUP_ENABLED", "maybe")
	t.Setenv("BACKUP_INTERVAL_HOURS", "0")
	t.Setenv("BACKUP_KEEP_DAYS", "-3")
	t.Setenv("BACKUP_UPLOADS", "wat")

	cfg := Load()
	assert.True(t, cfg.Backup.Enabled)
	assert.Equal(t, 24, cfg.Backup.IntervalHours)
	assert.Equal(t, 14, cfg.Backup.KeepDays)
	assert.True(t, cfg.Backup.Uploads)
}

func TestValidate_BackupDirs(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(cfg *Config)
		wantErr bool
	}{
		{"дефолты", func(*Config) {}, false},
		{"backup внутри uploads", func(c *Config) {
			c.Backup.Dir = filepath.Join(c.Files.HomeworkDir, "backup")
		}, true},
		{"uploads внутри backup", func(c *Config) {
			c.Files.HomeworkDir = filepath.Join(c.Backup.Dir, "uploads")
		}, true},
		{"равны", func(c *Config) {
			c.Backup.Dir = c.Files.HomeworkDir
		}, true},
		{"рядом — ок", func(c *Config) {
			c.Backup.Dir = "data/backup"
		}, false},
		{"похожий префикс — ок", func(c *Config) {
			c.Backup.Dir = "data/uploads-backup"
		}, false},
		{"выключен — не проверяем", func(c *Config) {
			c.Backup.Enabled = false
			c.Backup.Dir = c.Files.HomeworkDir
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsetAll(t)
			t.Setenv("TELEGRAM_TOKEN", "tok")
			cfg := Load()
			tt.mutate(cfg)

			err := cfg.Validate()
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "BACKUP_DIR")
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestLoad_SnapshotWatchDefaults(t *testing.T) {
	unsetAll(t)
	cfg := Load()
	assert.True(t, cfg.Database.WatchEnabled)
	assert.Equal(t, 60, cfg.Database.WatchIntervalSeconds)
}

func TestLoad_SnapshotWatchFromEnv(t *testing.T) {
	unsetAll(t)
	t.Setenv("SNAPSHOT_WATCH_ENABLED", "false")
	t.Setenv("SNAPSHOT_WATCH_INTERVAL_SECONDS", "120")
	cfg := Load()
	assert.False(t, cfg.Database.WatchEnabled)
	assert.Equal(t, 120, cfg.Database.WatchIntervalSeconds)
}

func TestLoad_SnapshotWatchGarbage(t *testing.T) {
	unsetAll(t)
	t.Setenv("SNAPSHOT_WATCH_ENABLED", "maybe")
	t.Setenv("SNAPSHOT_WATCH_INTERVAL_SECONDS", "abc")
	cfg := Load()
	assert.True(t, cfg.Database.WatchEnabled)
	assert.Equal(t, 60, cfg.Database.WatchIntervalSeconds)
}
