package auth

import (
	"sync"
	"time"
)

// Limiter slows down password guessing per client address: after
// FreeTries failures each further try waits twice as long (30 s, 1 min,
// ... up to MaxLock). A success clears the record.
type Limiter struct {
	FreeTries int
	BaseLock  time.Duration
	MaxLock   time.Duration
	Now       func() time.Time

	mu  sync.Mutex
	ips map[string]*attempts
}

type attempts struct {
	fails int
	until time.Time
}

// NewLimiter returns the default limiter (5 free tries, 30 s doubling to 15 min).
func NewLimiter() *Limiter {
	return &Limiter{FreeTries: 5, BaseLock: 30 * time.Second, MaxLock: 15 * time.Minute, Now: time.Now, ips: map[string]*attempts{}}
}

// Wait returns how long ip must wait before trying again (0 = may try now).
func (l *Limiter) Wait(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.ips[ip]
	if a == nil {
		return 0
	}
	if d := a.until.Sub(l.Now()); d > 0 {
		return d
	}
	return 0
}

// Fail records a wrong password.
func (l *Limiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.ips[ip]
	if a == nil {
		a = &attempts{}
		l.ips[ip] = a
	}
	a.fails++
	if over := a.fails - l.FreeTries + 1; over > 0 {
		d := l.BaseLock << (over - 1)
		if d > l.MaxLock || d <= 0 {
			d = l.MaxLock
		}
		a.until = l.Now().Add(d)
	}
	if len(l.ips) > 10000 { // never grow without bound
		for k, v := range l.ips {
			if l.Now().After(v.until) {
				delete(l.ips, k)
			}
		}
	}
}

// Succeed clears ip's record.
func (l *Limiter) Succeed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.ips, ip)
}
