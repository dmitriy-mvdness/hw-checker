package utils

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNaturalLess(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{"числа по значению", "Тема 8. Сокеты", "Тема 10.1 Сервисы", true},
		{"обратное направление", "Тема 10.1 Сервисы", "Тема 8. Сокеты", false},
		{"подтемы", "Тема 10.1", "Тема 10.2", true},
		{"цифра перед буквой", "Тема 10.2 Интеграция", "Тема 10.П Предзачетная", true},
		{"регистр не важен", "тема 9. DLL часть 1", "Тема 10.1 Сервисы", true},
		{"регистр равенство", "тема 9. x", "Тема 9. x", false},
		{"часть по номеру", "Тема 9. DLL часть 1", "Тема 9. DLL часть 2", true},
		{"равные строки", "Тема 1", "Тема 1", false},
		{"короче раньше", "Тема 8", "Тема 8. Сокеты", true},
		{"ведущие нули", "Тема 08", "Тема 9", true},
		{"пустая строка", "", "Тема 1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NaturalLess(tt.a, tt.b))
		})
	}
}

func TestNaturalLess_SortRealList(t *testing.T) {
	names := []string{
		"Тема 10.1 Сервисы Windows",
		"Тема 10.2 Интеграция сервиса в проект",
		"Тема 10.П Предзачетная",
		"Тема 8. Сокеты (повторение)",
		"тема 9. DLL часть 1",
		"тема 9. DLL часть 2",
	}
	sort.Slice(names, func(i, j int) bool { return NaturalLess(names[i], names[j]) })
	assert.Equal(t, []string{
		"Тема 8. Сокеты (повторение)",
		"тема 9. DLL часть 1",
		"тема 9. DLL часть 2",
		"Тема 10.1 Сервисы Windows",
		"Тема 10.2 Интеграция сервиса в проект",
		"Тема 10.П Предзачетная",
	}, names)
}
