package service

import "sync/atomic"

// Counters — атомарные счётчики событий сервиса с момента запуска процесса.
type Counters struct {
	Submissions     atomic.Int64
	Logins          atomic.Int64
	SupportRequests atomic.Int64
}

func NewCounters() *Counters {
	return &Counters{}
}
