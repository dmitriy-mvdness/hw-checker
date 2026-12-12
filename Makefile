# Makefile — точки входа для разработки бота.
#
# `.env` подключаем опционально (дефис = не падать, если файла нет),
# переменные экспортируем в окружение для go run / go test.
-include .env
export

.PHONY: run check test test-v build build-windows build-linux build-linux-arm64 clean tidy fmt fix

# --- Кроссплатформенные команды -----------------------------------------
ifeq ($(OS),Windows_NT)
	MKDIR = if not exist bin mkdir bin
	RMDIR = if exist bin rmdir /s /q bin
	BIN_EXT = .exe
else
	MKDIR = mkdir -p bin
	RMDIR = rm -rf bin
	BIN_EXT =
endif

# Общие флаги для всех релизных сборок.
# -trimpath        убирает абсолютные пути из бинаря (воспроизводимость)
# -buildvcs=false  не вшивает git-инфу (нет C:\Users\Name\... в бинаре)
# -ldflags "-s -w" вырезает symbol table и DWARF (экономия ~30% размера)
VERSION ?= dev
RELEASE_FLAGS := -trimpath -buildvcs=false -ldflags "-s -w -X github.com/dmitriy-mvdness/hw-checker/internal/version.Version=$(VERSION)"

# --- Пакеты с тестами ---------------------------------------------------
# Явный список вместо ./... — чтобы в выводе не было [no test files].
# При добавлении тестов в новый пакет допиши сюда одну строку.
TEST_PKGS = \
	./internal/backup/... \
	./internal/config/... \
	./internal/database/... \
	./internal/handler/... \
	./internal/identity/... \
	./internal/keyboard/... \
	./internal/network/... \
	./internal/ratelimit/... \
	./internal/repository/... \
	./internal/review/... \
	./internal/service/... \
	./internal/session/... \
	./internal/status/... \
	./internal/storage/... \
	./internal/lifecycle/... \
	./internal/utils/...


# --- Проверка сборки ----------------------------------------------------
# Быстро. Гоняется перед build — нужно, чтобы не собирать сломанный код.
check:
	@echo Checking...
	@go build ./...
	@go vet ./...

# --- Тесты --------------------------------------------------------------
# -race         детектор гонок (session, ratelimit конкурентные)
# -count=1      отключает кеш — иначе повторный запуск вернёт (cached)
# -timeout 60s  вместо дефолтных 10 минут: зависон увидим быстрее
test:
	@echo Testing...
	@go test $(TEST_PKGS) -race -count=1 -timeout 60s

# Verbose-версия: тот же прогон + -v, чтобы видеть каждый подтест.
# Полезно при разборе одного упавшего кейса.
test-v:
	@echo Testing (verbose)...
	@go test $(TEST_PKGS) -race -count=1 -timeout 60s -v

# --- Запуск и сборка ----------------------------------------------------
run:
	@echo Starting the program...
	@go run ./cmd/bot

build: check
	@echo Building the program...
	@$(MKDIR)
	@go build $(RELEASE_FLAGS) -o bin/hw-checker$(BIN_EXT) ./cmd/bot

build-windows: export GOOS := windows
build-windows: export GOARCH := amd64
build-windows: export CGO_ENABLED := 0
build-windows: check
	@echo Building for Windows (amd64)...
	@$(MKDIR)
	@go build $(RELEASE_FLAGS) -o bin/hw-checker.exe ./cmd/bot

build-linux: export GOOS := linux
build-linux: export GOARCH := amd64
build-linux: export CGO_ENABLED := 0
build-linux: export GOAMD64 := v2
build-linux: check
	@echo Building for Linux (amd64, v2)...
	@$(MKDIR)
	@go build $(RELEASE_FLAGS) -o bin/hw-checker ./cmd/bot

build-linux-arm64: export GOOS := linux
build-linux-arm64: export GOARCH := arm64
build-linux-arm64: export CGO_ENABLED := 0
build-linux-arm64: check
	@echo Building for Linux (arm64)...
	@$(MKDIR)
	@go build $(RELEASE_FLAGS) -o bin/hw-checker-arm64 ./cmd/bot

# --- Уборка и зависимости ----------------------------------------------
clean:
	@echo Cleaning...
ifeq ($(OS),Windows_NT)
	@if exist bin rmdir /s /q bin
else
	rm -rf bin
endif

tidy:
	@echo Updating dependencies...
	@go mod tidy

# --- Форматирование -----------------------------------------------------
# goimports — форк gofmt из golang.org/x/tools. Делает всё, что gofmt,
# плюс:
#   - сортирует импорты в три группы (stdlib / third-party / local),
#   - удаляет неиспользуемые,
#   - добавляет недостающие (если модуль уже в go.mod или в кэше).
#
# Установка (один раз):
#   go install golang.org/x/tools/cmd/goimports@latest
# Убедись, что $GOPATH/bin в PATH.
fmt:
	@echo Formatting...
	@goimports -w .

# Полная проверка: обновляет go.mod/go.sum, потом форматирует и прогоняет
# check + test. Можно использовать перед коммитом или деплоем.
fix: tidy fmt check test
	@echo Done.


# --- Линтинг ------------------------------------------------------------
# golangci-lint — это мета-линтер. Он запускает под капотом сразу десятки 
# проверок (errcheck, staticcheck, revive, gosimple и др.). 
# В отличие от `go vet` (который встроен в check), он ловит не только 
# ошибки компиляции, но и плохие практики, необработанные ошибки, 
# потенциальные паники и грязный код.
#
# Установка (один раз):
#   go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
# Убедись, что $GOPATH/bin в PATH.
lint:
	@echo Linting...
	@golangci-lint run

lint-fix: fix
	@echo Linting after fix...
	@golangci-lint run

# --- Полный CI-чек -----------------------------------------------------------
ci: tidy fmt lint check test
	@echo CI checks passed

# --- Сборка всех платформ ----------------------------------------------------
build-all: build-windows build-linux build-linux-arm64
	@echo All platforms built
	@ls -lh bin/