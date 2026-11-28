package database

// BuildDSN собирает SQLite DSN для файлового пути: экранирует спецсимволы
// и добавляет параметры. Публичная обёртка над buildDSN — единая точка правды
// для всех пакетов, которым нужен DSN (бэкап открывает снимок read-only).
//
// Параметры передаются без '&': "mode=ro", "_pragma=busy_timeout(5000)".
func BuildDSN(path string, params ...string) string {
	return buildDSN(path, params...)
}
