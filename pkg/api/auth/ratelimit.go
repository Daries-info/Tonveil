package auth

import (
	"sync"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils"
)

// maxTracked limits memory use under attacks from many addresses.
const maxTracked = 10000

// Limiter brakes addresses after too many failed attempts. It keeps addresses
// in memory only.
type Limiter struct {
	mu      sync.Mutex
	entries map[string]*failures
	limit   func() (max int, window time.Duration)
	now     func() time.Time
}

type failures struct {
	count int
	since time.Time
}

// NewLimiter takes the limits as a function, so changes apply immediately.
func NewLimiter(limit func() (int, time.Duration)) *Limiter {
	return &Limiter{entries: map[string]*failures{}, limit: limit, now: time.Now}
}

// Blocked reports whether the address is blocked and for how long.
func (l *Limiter) Blocked(addr string) (bool, time.Duration) {
	max, window := l.limit()
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.entries[utils.AddressBucket(addr)]
	if !ok {
		return false, 0
	}
	rest := f.since.Add(window).Sub(l.now())
	if rest <= 0 || f.count < max {
		return false, 0
	}
	return true, rest
}

// Fail records a failed attempt.
func (l *Limiter) Fail(addr string) {
	_, window := l.limit()
	now := l.now()
	key := utils.AddressBucket(addr)
	l.mu.Lock()
	defer l.mu.Unlock()
	if f, ok := l.entries[key]; ok && now.Sub(f.since) < window {
		f.count++
		return
	}
	if len(l.entries) >= maxTracked {
		l.prune(now, window)
	}
	l.entries[key] = &failures{count: 1, since: now}
}

func (l *Limiter) prune(now time.Time, window time.Duration) {
	for k, f := range l.entries {
		if now.Sub(f.since) >= window {
			delete(l.entries, k)
		}
	}
	// If all are still current, arbitrary entries make room.
	for k := range l.entries {
		if len(l.entries) < maxTracked {
			break
		}
		delete(l.entries, k)
	}
}
