package signin

import (
	"context"
	"sync"
	"time"
)

// maxAddrs bounds the limiter's memory: past it, an address it has no room
// for is treated as over its limit.
const maxAddrs = 10000

// maxChecks is how many password checks may run at once; each costs 64 MiB.
const maxChecks = 2

// Limiter limits password tries: perAddr from one address and total from all
// of them within window. The total is kept apart for a loopback Host and the
// public one (VAQ-302), so a flood through the public address cannot spend
// the laptop's own sign-in; the per-address limit is shared. Try reserves a
// try at once, so a parallel burst cannot all pass before any is counted;
// Refund gives one back after a right password. Check caps the checks
// running at once, whichever side asks.
type Limiter struct {
	perAddr, total int
	window         time.Duration
	now            func() time.Time
	slots          chan struct{}

	mu    sync.Mutex
	addrs map[string][]time.Time
	all   [2][]time.Time // the total's tries: [0] public Host, [1] loopback Host
}

func side(loopback bool) int {
	if loopback {
		return 1
	}
	return 0
}

// NewLimiter builds a limiter on the clock now.
func NewLimiter(perAddr, total int, window time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{perAddr: perAddr, total: total, window: window, now: now,
		slots: make(chan struct{}, maxChecks), addrs: map[string][]time.Time{}}
}

func (l *Limiter) recent(ts []time.Time, now time.Time) []time.Time {
	cut := now.Add(-l.window)
	i := 0
	for i < len(ts) && !ts[i].After(cut) {
		i++
	}
	return ts[i:]
}

// Try reserves a try for addr and reports whether it may go ahead; loopback
// says the request's Host is a loopback name, which has its own total. A try
// that is refused is not counted. Call Refund when the password was right.
func (l *Limiter) Try(addr string, loopback bool) bool {
	k := side(loopback)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.all[k] = l.recent(l.all[k], now)
	if len(l.all[k]) >= l.total {
		return false
	}
	ts, known := l.addrs[addr]
	ts = l.recent(ts, now)
	if len(ts) == 0 {
		delete(l.addrs, addr)
		known = false
	}
	if len(ts) >= l.perAddr {
		l.addrs[addr] = ts
		return false
	}
	if !known && len(l.addrs) >= maxAddrs {
		l.sweep(now)
		if len(l.addrs) >= maxAddrs {
			return false
		}
	}
	l.addrs[addr] = append(ts, now)
	l.all[k] = append(l.all[k], now)
	return true
}

// Refund gives back the latest try Try reserved for addr on the same side.
func (l *Limiter) Refund(addr string, loopback bool) {
	k := side(loopback)
	l.mu.Lock()
	defer l.mu.Unlock()
	if ts := l.addrs[addr]; len(ts) > 0 {
		if ts = ts[:len(ts)-1]; len(ts) == 0 {
			delete(l.addrs, addr)
		} else {
			l.addrs[addr] = ts
		}
		if n := len(l.all[k]); n > 0 {
			l.all[k] = l.all[k][:n-1]
		}
	}
}

// Check runs fn, a password check, with at most two running at once, waiting
// for a place until ctx ends. When ctx ends first it returns ctx.Err() and
// does not run fn.
func (l *Limiter) Check(ctx context.Context, fn func() bool) (bool, error) {
	select {
	case l.slots <- struct{}{}:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	defer func() { <-l.slots }()
	return fn(), nil
}

// sweep drops the addresses whose tries have all expired.
func (l *Limiter) sweep(now time.Time) {
	for a, ts := range l.addrs {
		if len(l.recent(ts, now)) == 0 {
			delete(l.addrs, a)
		}
	}
}
