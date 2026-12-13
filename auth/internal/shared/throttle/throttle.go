// Package throttle is the login brake: failed attempts per user name and client address and per client address
// within a window; at the limit every login of that name from that address (or every login from that address) is
// refused until the window has passed.
package throttle

import (
	"math"
	"strings"
	"sync"
	"time"
)

// Limits of the brake.
type Limits struct {
	PerName    int // failed attempts per name and address
	PerAddress int // failed attempts per address
	Window     time.Duration
}

// sweepAbove: beyond this many tracked keys, expired ones are dropped.
const sweepAbove = 10_000

// Limiter counts failed attempts in memory.
type Limiter struct {
	limits Limits
	now    func() time.Time

	mu        sync.Mutex
	byName    map[string][]time.Time // name|address
	byAddress map[string][]time.Time
}

// New returns a limiter with the limits and the clock.
func New(l Limits, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{limits: l, now: now, byName: map[string][]time.Time{}, byAddress: map[string][]time.Time{}}
}

func nameKey(name, addr string) string { return strings.ToLower(name) + "|" + addr }

// recent keeps the attempts within the window.
func (l *Limiter) recent(attempts []time.Time) []time.Time {
	now := l.now()
	kept := attempts[:0]
	for _, t := range attempts {
		if now.Sub(t) < l.limits.Window {
			kept = append(kept, t)
		}
	}
	return kept
}

// countRecent counts the attempts within the window without changing them.
func (l *Limiter) countRecent(attempts []time.Time) int {
	now := l.now()
	n := 0
	for _, t := range attempts {
		if now.Sub(t) < l.limits.Window {
			n++
		}
	}
	return n
}

// Allowed tells whether a login of the name from the address may be tried now. It only reads: a login that is not
// counted as failure leaves no entry (only failures take memory).
func (l *Limiter) Allowed(name, addr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.countRecent(l.byName[nameKey(name, addr)]) < l.limits.PerName && l.countRecent(l.byAddress[addr]) < l.limits.PerAddress
}

// RetryAfter is the number of seconds until a login of the name from the address is allowed again, rounded up and at
// least 1; 0 while it is allowed. Locked by name and by address, the later end counts.
func (l *Limiter) RetryAfter(name, addr string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	end := later(l.lockEnd(l.byName[nameKey(name, addr)], l.limits.PerName), l.lockEnd(l.byAddress[addr], l.limits.PerAddress))
	if !end.After(now) {
		return 0
	}
	return max(1, int(math.Ceil(end.Sub(now).Seconds())))
}

// lockEnd is when the attempts fall below the limit: the attempt that has to leave the window last, plus the window;
// the zero time while they are below it. The attempts are in the order they were counted.
func (l *Limiter) lockEnd(attempts []time.Time, limit int) time.Time {
	now := l.now()
	var recent []time.Time
	for _, t := range attempts {
		if now.Sub(t) < l.limits.Window {
			recent = append(recent, t)
		}
	}
	if len(recent) < limit {
		return time.Time{}
	}
	return recent[len(recent)-limit].Add(l.limits.Window)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// Failure counts a failed attempt.
func (l *Limiter) Failure(name, addr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := nameKey(name, addr)
	l.byName[key] = append(l.recent(l.byName[key]), now)
	l.byAddress[addr] = append(l.recent(l.byAddress[addr]), now)
	if len(l.byName)+len(l.byAddress) > sweepAbove {
		l.sweep()
	}
}

// sweep drops keys without attempts in the window.
func (l *Limiter) sweep() {
	for _, m := range []map[string][]time.Time{l.byName, l.byAddress} {
		for k, v := range m {
			if l.countRecent(v) == 0 {
				delete(m, k)
			}
		}
	}
}

// Success starts the count of the name from the address afresh; the count of the address stays.
func (l *Limiter) Success(name, addr string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.byName, nameKey(name, addr))
}
