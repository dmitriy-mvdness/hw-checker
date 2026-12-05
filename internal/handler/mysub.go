package handler

import (
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
	"github.com/dmitriy-mvdness/hw-checker/internal/keyboard"
	"github.com/dmitriy-mvdness/hw-checker/internal/utils"
)

// mySubmissionsPageSize — максимальный размер страницы «Моих сдач» в рунах
// вместе с шапкой, легендой и итогом.
const mySubmissionsPageSize = 942

// mySubIndent — отступ строк тем (неразрывные пробелы, как в остальных экранах).
const mySubIndent = "\u00A0\u00A0\u00A0"

// mySubBlock — отрендеренный фрагмент одного предмета: заголовок и строки тем.
// В size учтены сами строки и их переводы строк.
type mySubBlock struct {
	header string
	lines  []string
	size   int
}

// runeLen — длина строки в рунах.
func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

// lineCost — длина строки вместе с завершающим переводом строки.
func lineCost(s string) int {
	return runeLen(s) + 1
}

// mySubmissionsFooter — итог, который выводится внизу каждой страницы.
func mySubmissionsFooter(accepted, total int) string {
	if accepted == total {
		return "\n🎉 <b>Всё принято!</b>\n\n" + html.EscapeString(pickKindWord(fullProgressKindWords))
	}
	return fmt.Sprintf("\n📈 <b>Принято:</b> %d из %d", accepted, total)
}

// buildMySubBlocks собирает блоки предметов из сводок сдач,
// разрезая предметы, которые не влезают в бюджет страницы.
func buildMySubBlocks(summaries []domain.SubmissionSummary, budget int) []mySubBlock {
	var blocks []mySubBlock
	var currentSubject int64 = -1
	var subjectName string
	var lines []string
	flush := func() {
		if len(lines) == 0 {
			return
		}
		blocks = append(blocks, splitMySubBlock(subjectName, lines, budget)...)
		lines = nil
	}
	for _, s := range summaries {
		if s.SubjectCode != currentSubject {
			flush()
			currentSubject = s.SubjectCode
			subjectName = s.SubjectName
		}
		lines = append(lines, fmt.Sprintf("%s%s %s",
			mySubIndent,
			keyboard.StatusIcon(s.Status),
			html.EscapeString(utils.CapitalizeAfterThemePrefix(s.ThemeName))))
	}
	flush()
	return blocks
}

// splitMySubBlock превращает предмет в один блок или в несколько,
// если вместе с заголовком он не влезает в бюджет страницы.
// Продолжения получают заголовок с пометкой «продолжение».
func splitMySubBlock(subjectName string, lines []string, budget int) []mySubBlock {
	cleaned := html.EscapeString(utils.CleanSubjectName(subjectName))
	header := fmt.Sprintf("📘 <b>%s:</b>", cleaned)
	contHeader := fmt.Sprintf("📘 <b>%s (продолжение):</b>", cleaned)
	total := lineCost(header)
	for _, l := range lines {
		total += lineCost(l)
	}
	if total <= budget {
		return []mySubBlock{{header: header, lines: lines, size: total}}
	}
	var blocks []mySubBlock
	cur := mySubBlock{header: header, size: lineCost(header)}
	for _, l := range lines {
		cost := lineCost(l)
		if len(cur.lines) > 0 && cur.size+cost > budget {
			blocks = append(blocks, cur)
			cur = mySubBlock{header: contHeader, size: lineCost(contHeader)}
		}
		cur.lines = append(cur.lines, l)
		cur.size += cost
	}
	blocks = append(blocks, cur)
	return blocks
}

// paginateMySubBlocks раскладывает блоки по страницам так, чтобы тело страницы
// не превышало budget. Блок, не влезший в текущую страницу, уходит на следующую.
// Между блоками на странице учитывается пустая строка-разделитель.
func paginateMySubBlocks(blocks []mySubBlock, budget int) [][]mySubBlock {
	var pages [][]mySubBlock
	var cur []mySubBlock
	curSize := 0
	for _, blk := range blocks {
		add := blk.size
		if len(cur) > 0 {
			add++
		}
		if len(cur) > 0 && curSize+add > budget {
			pages = append(pages, cur)
			cur = nil
			curSize = 0
			add = blk.size
		}
		cur = append(cur, blk)
		curSize += add
	}
	if len(cur) > 0 {
		pages = append(pages, cur)
	}
	return pages
}

// assembleMySubPage собирает полный текст страницы: шапка, легенда, тело, итог.
func assembleMySubPage(header, legend, footer string, blocks []mySubBlock) string {
	var sb strings.Builder
	sb.WriteString(header)
	sb.WriteString(legend)
	for i, blk := range blocks {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(blk.header)
		sb.WriteString("\n")
		for _, line := range blk.lines {
			sb.WriteString(line)
			sb.WriteString("\n")
		}
	}
	sb.WriteString(footer)
	return sb.String()
}
