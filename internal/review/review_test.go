package review

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dmitriy-mvdness/hw-checker/internal/domain"
)

func TestParseSetArgs_BySubmission(t *testing.T) {
	opts, err := parseSetArgs([]string{"--submission", "42", "--status", "accepted"})
	require.NoError(t, err)
	assert.Equal(t, int64(42), opts.submissionID)
	assert.Equal(t, domain.ReviewAccepted, opts.status)
}

func TestParseSetArgs_ByCodeTheme(t *testing.T) {
	opts, err := parseSetArgs([]string{
		"--code", "CODE1", "--theme", "T-1", "--status", "2", "--attempt", "3",
	})
	require.NoError(t, err)
	assert.Equal(t, "CODE1", opts.code)
	assert.Equal(t, "T-1", opts.theme)
	assert.Equal(t, 3, opts.attempt)
	assert.Equal(t, domain.ReviewRejected, opts.status)
}

func TestParseSetArgs_Errors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"нет статуса", []string{"--submission", "1"}},
		{"плохой статус", []string{"--submission", "1", "--status", "5"}},
		{"pending нельзя", []string{"--submission", "1", "--status", "pending"}},
		{"нет селектора", []string{"--status", "accepted"}},
		{"оба селектора", []string{"--submission", "1", "--code", "C", "--theme", "T", "--status", "accepted"}},
		{"код без темы", []string{"--code", "C", "--status", "accepted"}},
		{"тема без кода", []string{"--theme", "T", "--status", "accepted"}},
		{"attempt с submission", []string{"--submission", "1", "--attempt", "2", "--status", "accepted"}},
		{"отрицательный attempt", []string{"--code", "C", "--theme", "T", "--attempt", "-1", "--status", "accepted"}},
		{"лишний аргумент", []string{"--submission", "1", "--status", "accepted", "extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseSetArgs(tt.args)
			require.Error(t, err)
		})
	}
}

func TestParseListArgs_Defaults(t *testing.T) {
	opts, err := parseListArgs(nil)
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewNone, opts.status)
	assert.Equal(t, 50, opts.limit)
}

func TestParseListArgs_Filter(t *testing.T) {
	opts, err := parseListArgs([]string{
		"--status", "submitted", "--code", "C", "--theme", "T", "--limit", "10",
	})
	require.NoError(t, err)
	assert.Equal(t, domain.ReviewSubmitted, opts.status)
	assert.Equal(t, "C", opts.code)
	assert.Equal(t, "T", opts.theme)
	assert.Equal(t, 10, opts.limit)
}

func TestParseListArgs_ZeroLimit(t *testing.T) {
	opts, err := parseListArgs([]string{"--limit", "0"})
	require.NoError(t, err)
	assert.Equal(t, 0, opts.limit, "0 — валидное значение: вся очередь")
}

func TestParseListArgs_Errors(t *testing.T) {
	for _, args := range [][]string{
		{"--status", "bogus"},
		{"--limit", "-5"},
	} {
		_, err := parseListArgs(args)
		require.Error(t, err)
	}
}
