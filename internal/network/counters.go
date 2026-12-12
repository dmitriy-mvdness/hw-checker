package network

import "sync/atomic"

// NetworkCounters — атомарные счётчики сетевых событий с момента запуска процесса.
type NetworkCounters struct {
	RateLimited   atomic.Int64
	NetworkErrors atomic.Int64
}

func NewNetworkCounters() *NetworkCounters {
	return &NetworkCounters{}
}
