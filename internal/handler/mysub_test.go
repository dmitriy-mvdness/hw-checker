package handler

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

func TestPaginateMySubBlocks_FitsOnePage(t *testing.T) {
	blocks := []mySubBlock{
		{header: "h1", lines: []string{"a"}, size: 10},
		{header: "h2", lines: []string{"b"}, size: 10},
	}
	pages := paginateMySubBlocks(blocks, 21)
	require.Len(t, pages, 1)
	assert.Len(t, pages[0], 2)
}

func TestPaginateMySubBlocks_OverflowStartsNewPage(t *testing.T) {
	blocks := []mySubBlock{
		{size: 10}, {size: 10}, {size: 10},
	}
	pages := paginateMySubBlocks(blocks, 21)
	require.Len(t, pages, 2)
	assert.Len(t, pages[0], 2, "третий блок перевесил — ушёл на следующую страницу")
	assert.Len(t, pages[1], 1)
}

func TestPaginateMySubBlocks_OversizedBlockGetsOwnPage(t *testing.T) {
	blocks := []mySubBlock{
		{size: 5}, {size: 100}, {size: 5},
	}
	pages := paginateMySubBlocks(blocks, 50)
	require.Len(t, pages, 3)
	assert.Len(t, pages[1], 1)
}

func TestPaginateMySubBlocks_Empty(t *testing.T) {
	assert.Empty(t, paginateMySubBlocks(nil, 100))
}

func TestSplitMySubBlock_NoSplit(t *testing.T) {
	blocks := splitMySubBlock("Математика", []string{"т1", "т2"}, 1000)
	require.Len(t, blocks, 1)
	assert.Equal(t, "📘 <b>Математика:</b>", blocks[0].header)
	assert.Len(t, blocks[0].lines, 2)
}

func TestSplitMySubBlock_SplitsWithContinuation(t *testing.T) {
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = "строка"
	}
	blocks := splitMySubBlock("Предмет", lines, 40)
	require.Greater(t, len(blocks), 1)
	assert.Equal(t, "📘 <b>Предмет:</b>", blocks[0].header)
	for _, blk := range blocks[1:] {
		assert.Equal(t, "📘 <b>Предмет (продолжение):</b>", blk.header)
	}
	total := 0
	for _, blk := range blocks {
		total += len(blk.lines)
		assert.LessOrEqual(t, blk.size, 40)
	}
	assert.Equal(t, 10, total, "все темы должны остаться")
}

func TestBuildMySubBlocks_GroupsSubjects(t *testing.T) {
	summaries := []domain.SubmissionSummary{
		{SubjectCode: 1, SubjectName: "A", ThemeName: "Тема 1. раз", Status: domain.ReviewNone},
		{SubjectCode: 1, SubjectName: "A", ThemeName: "Тема 2. два", Status: domain.ReviewAccepted},
		{SubjectCode: 2, SubjectName: "B", ThemeName: "Тема 3. три", Status: domain.ReviewSubmitted},
	}
	blocks := buildMySubBlocks(summaries, 1000)
	require.Len(t, blocks, 2)
	assert.Len(t, blocks[0].lines, 2)
	assert.Len(t, blocks[1].lines, 1)
	assert.Contains(t, blocks[0].lines[1], "🟢")
	assert.Contains(t, blocks[1].lines[0], "🟡")
}

func TestAssembleMySubPage_Layout(t *testing.T) {
	blocks := []mySubBlock{
		{header: "📘 <b>A:</b>", lines: []string{"x"}},
		{header: "📘 <b>B:</b>", lines: []string{"y"}},
	}
	text := assembleMySubPage("H\n", "L\n", "\nF", blocks)
	assert.Equal(t, "H\nL\n📘 <b>A:</b>\nx\n\n📘 <b>B:</b>\ny\n\nF", text)
}

func TestMySubmissionsFooter(t *testing.T) {
	assert.Contains(t, mySubmissionsFooter(2, 5), "2 из 5")
	assert.Contains(t, mySubmissionsFooter(5, 5), "Всё принято!")
}

func TestMySubmissionsPages_FitBudget(t *testing.T) {
	var summaries []domain.SubmissionSummary
	for s := int64(1); s <= 12; s++ {
		for i := 0; i < 8; i++ {
			summaries = append(summaries, domain.SubmissionSummary{
				SubjectCode: s,
				SubjectName: fmt.Sprintf("Предмет %d с достаточно длинным названием", s),
				ThemeName:   fmt.Sprintf("Тема %d. Длинное название темы номер %d", i, i),
				Status:      domain.ReviewStatus(i % 4),
			})
		}
	}
	const header = "📊 <b>Мои сдачи</b>\n"
	const legend = "⚪ не сдано ✦ 🟡 на проверке ✦ 🔴 пересдать ✦ 🟢 принято"
	footer := mySubmissionsFooter(0, len(summaries))
	budget := mySubmissionsPageSize - runeLen(header) - runeLen(legend) - runeLen(footer)
	pages := paginateMySubBlocks(buildMySubBlocks(summaries, budget), budget)
	require.NotEmpty(t, pages)
	for _, pg := range pages {
		text := assembleMySubPage(header, legend, footer, pg)
		assert.LessOrEqual(t, runeLen(text), mySubmissionsPageSize)
	}
}
