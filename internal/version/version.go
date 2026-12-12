package version

// Version устанавливается через -ldflags при сборке.
// Значение по умолчанию — "dev" для локальных запусков без Makefile.
var Version = "dev"
