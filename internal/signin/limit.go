package signin

import (
	"sync"
	"time"
)

// maxAddrs bounds the limiter's memory: past it, an address it has no room
// for is treated as over its limit.
const maxAddrs = 10000

// Limiter limits wrong passwords: perAddr failures from one address and
// total from all of them within window. Ask Allow before checking a
// password and call Fail after a wrong one; a right password does not
// reset anything.
type Limiter struct {
	perAddr, total int
	window         time.Duration
	now            func() time.Time

	mu    sync.Mutex
	addrs map[string][]time.Time
	all   []time.Time
}

// NewLimiter builds a limiter on the clock now.
func NewLimiter(perAddr, total int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{perAddr: perAddr, total: total, window: window, now: now, addrs: map[string][]time.Time{}}
}

func (l *Limiter) recent(ts []time.Time, now time.Time) []time.Time {
	cut := now.Add(-l.window)
	i := 0
	for i < len(ts) && !ts[i].After(cut) {
		i++
	}
	return ts[i:]
}

// Allow reports whether addr may try a password now.
func (l *Limiter) Allow(addr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.all = l.recent(l.all, now)
	if len(l.all) >= l.total {
		return false
	}
	ts, known := l.addrs[addr]
	ts = l.recent(ts, now)
	if len(ts) == 0 {
		delete(l.addrs, addr)
		known = false
	} else {
		l.addrs[addr] = ts
	}
	if len(ts) >= l.perAddr {
		return false
	}
	if !known && len(l.addrs) >= maxAddrs {
		l.sweep(now)
		return len(l.addrs) < maxAddrs
	}
	return true
}

// Fail records a wrong password from addr.
func (l *Limiter) Fail(addr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.all = append(l.recent(l.all, now), now)
	if _, known := l.addrs[addr]; !known && len(l.addrs) >= maxAddrs {
		l.sweep(now)
		if len(l.addrs) >= maxAddrs {
			return // Allow already refuses what it has no room for
		}
	}
	l.addrs[addr] = append(l.recent(l.addrs[addr], now), now)
}

// sweep drops the addresses whose failures have all expired.
func (l *Limiter) sweep(now time.Time) {
	for a, ts := range l.addrs {
		if len(l.recent(ts, now)) == 0 {
			delete(l.addrs, a)
		}
	}
}
