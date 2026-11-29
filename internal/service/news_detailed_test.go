package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncNewsDetailed_FirstRunHasNoCounters(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.homework.listAllHomeworkThemesFn = func(_ context.Context) ([]string, error) {
		return []string{"T-1", "T-2"}, nil
	}
	res, err := svc.SyncNewsDetailed(context.Background())
	require.NoError(t, err)
	assert.Zero(t, res.Added)
	assert.Zero(t, res.Removed)
	assert.True(t, b.news.initialized)
}

func TestSyncNewsDetailed_Counts(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.homework.listAllHomeworkThemesFn = func(_ context.Context) ([]string, error) {
		return []string{"T-1", "T-3"}, nil
	}
	b.news.initialized = true
	b.news.listSeenFn = func(_ context.Context) (map[string]bool, error) {
		return map[string]bool{"T-1": true, "T-2": true}, nil
	}
	res, err := svc.SyncNewsDetailed(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, res.Added)
	assert.Equal(t, 1, res.Removed)
}

func TestSyncNewsDetailed_ErrorKeepsCountersZero(t *testing.T) {
	svc, b := newTestService(ServiceConfig{})
	b.homework.listAllHomeworkThemesFn = func(_ context.Context) ([]string, error) {
		return []string{"T-1", "T-2"}, nil
	}
	b.news.initialized = true
	b.news.listSeenFn = func(_ context.Context) (map[string]bool, error) {
		return map[string]bool{"T-1": true}, nil
	}
	b.news.addTopicsFn = func(_ context.Context, _ []string) error { return assert.AnError }

	res, err := svc.SyncNewsDetailed(context.Background())
	require.Error(t, err)
	assert.Zero(t, res.Added, "счётчик ставится только после успешной записи")
	assert.Zero(t, res.Removed)
}
