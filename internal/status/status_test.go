package status

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatBytes(t *testing.T) {
	assert.Equal(t, "512 Б", formatBytes(512))
	assert.Equal(t, "1.0 КБ", formatBytes(1024))
	assert.Equal(t, "1.5 МБ", formatBytes(1536*1024))
	assert.Equal(t, "2.0 ГБ", formatBytes(2*1024*1024*1024))
}

func TestFormatUptime(t *testing.T) {
	assert.Equal(t, "1 д 1 ч", formatUptime(25*time.Hour))
	assert.Equal(t, "3 д 4 ч", formatUptime(76*time.Hour))
	assert.Equal(t, "1 ч 1 мин", formatUptime(61*time.Minute))
	assert.Equal(t, "42 мин", formatUptime(42*time.Minute))
}

func TestFormatAge(t *testing.T) {
	assert.Equal(t, "только что", formatAge(30*time.Second))
	assert.Equal(t, "5 мин", formatAge(5*time.Minute))
	assert.Equal(t, "3 ч", formatAge(3*time.Hour))
	assert.Equal(t, "2 д", formatAge(48*time.Hour))
}

func TestState_RoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	started := time.Date(2026, 12, 7, 9, 12, 0, 0, time.UTC)
	state := State{
		StartedAt: started,
		UpdatedAt: started.Add(10 * time.Second),
		Counters: RuntimeCounters{
			Submissions:     12,
			Logins:          5,
			SupportRequests: 3,
			RateLimited:     2,
			NetworkErrors:   1,
		},
	}
	require.NoError(t, WriteState(path, state))
	got, err := ReadState(path)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, got.StartedAt.Equal(started))
	assert.True(t, got.UpdatedAt.Equal(state.UpdatedAt))
	assert.Equal(t, state.Counters, got.Counters)
}

func TestReadState_Missing(t *testing.T) {
	got, err := ReadState(filepath.Join(t.TempDir(), "нет.json"))
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestStatusFilePath(t *testing.T) {
	assert.Equal(t,
		filepath.Join("data", "status.json"),
		StatusFilePath(filepath.Join("data", "storage.db")))
}
