// Тесты с навигациями
package keyboard

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

func testPageCb(page int) string {
	return fmt.Sprintf("page:%d", page)
}

func TestNavRow_SinglePage(t *testing.T) {
	assert.Nil(t, NavRow(0, 1, testPageCb))
	assert.Nil(t, NavRow(0, 0, testPageCb))
}

func TestNavRow_MiddlePage(t *testing.T) {
	row := NavRow(1, 3, testPageCb)
	require.Len(t, row, 3)
	assert.Equal(t, "⬅️", row[0].Text)
	assert.Equal(t, "page:0", row[0].CallbackData)
	assert.Equal(t, "2/3", row[1].Text)
	assert.Equal(t, CbIgnore, row[1].CallbackData)
	assert.Equal(t, "➡️", row[2].Text)
	assert.Equal(t, "page:2", row[2].CallbackData)
}

func TestNavRow_FirstPage(t *testing.T) {
	row := NavRow(0, 2, testPageCb)
	require.Len(t, row, 3)
	assert.Equal(t, " ", row[0].Text)
	assert.Equal(t, CbIgnore, row[0].CallbackData)
	assert.Equal(t, "1/2", row[1].Text)
	assert.Equal(t, "➡️", row[2].Text)
	assert.Equal(t, "page:1", row[2].CallbackData)
}

func TestNavRow_LastPage(t *testing.T) {
	row := NavRow(1, 2, testPageCb)
	require.Len(t, row, 3)
	assert.Equal(t, "⬅️", row[0].Text)
	assert.Equal(t, "page:0", row[0].CallbackData)
	assert.Equal(t, "2/2", row[1].Text)
	assert.Equal(t, " ", row[2].Text)
	assert.Equal(t, CbIgnore, row[2].CallbackData)
}

func TestNavRow_ClampsOutOfRange(t *testing.T) {
	row := NavRow(9, 3, testPageCb)
	require.Len(t, row, 3)
	assert.Equal(t, "3/3", row[1].Text)
	assert.Equal(t, CbIgnore, row[2].CallbackData)

	row = NavRow(-4, 3, testPageCb)
	require.Len(t, row, 3)
	assert.Equal(t, "1/3", row[1].Text)
	assert.Equal(t, CbIgnore, row[0].CallbackData)
}

func TestThemesKeyboard_Pagination(t *testing.T) {
	themes := make([]domain.Theme, themesPerPage+1)
	for i := range themes {
		themes[i] = domain.Theme{
			Code:        fmt.Sprintf("T-%d", i),
			Name:        fmt.Sprintf("Тема %d", i),
			SubjectCode: 7,
		}
	}
	kb := ThemesKeyboard(themes, 7, 0)
	require.Len(t, kb.InlineKeyboard, themesPerPage+2, "темы + навигация + назад")
	nav := kb.InlineKeyboard[themesPerPage]
	require.Len(t, nav, 3)
	assert.Equal(t, CbIgnore, nav[0].CallbackData)
	assert.Equal(t, "1/2", nav[1].Text)
	assert.Equal(t, CallbackSubject(7, 1), nav[2].CallbackData)
	back := kb.InlineKeyboard[themesPerPage+1]
	assert.Equal(t, BackCallbackPrefix+CbHomework, back[0].CallbackData)
}

func TestRegGroupsKeyboard_Pagination(t *testing.T) {
	groups := make([]string, groupsPerPage*2+1)
	for i := range groups {
		groups[i] = fmt.Sprintf("Г-%d", i)
	}
	kb := RegGroupsKeyboard(groups, 1)
	require.Len(t, kb.InlineKeyboard, groupsPerPage+2, "группы + навигация + отмена")
	nav := kb.InlineKeyboard[groupsPerPage]
	require.Len(t, nav, 3)
	assert.Equal(t, CallbackRegGroupPage(0), nav[0].CallbackData)
	assert.Equal(t, "2/3", nav[1].Text)
	assert.Equal(t, CallbackRegGroupPage(2), nav[2].CallbackData)
	cancel := kb.InlineKeyboard[groupsPerPage+1]
	assert.Equal(t, CbRegCancel, cancel[0].CallbackData)
}

func TestMySubmissionsNavKeyboard_SinglePage(t *testing.T) {
	kb := MySubmissionsNavKeyboard(0, 1)
	require.Len(t, kb.InlineKeyboard, 1, "одна страница — только «Назад»")
	assert.Equal(t, BackCallbackPrefix+CbMainMenu, kb.InlineKeyboard[0][0].CallbackData)
}
