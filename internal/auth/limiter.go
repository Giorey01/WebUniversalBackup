package auth

import (
	"sync"
	"time"
)

// LoginLimiter blocks a key (client IP, or IP plus email) after too many failed logins
// within a window. It is in memory: a restart clears it, which is acceptable for one instance.
type LoginLimiter struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	failures map[string][]time.Time
	inFlight map[string]int // attempts reserved and not finished yet
	now      func() time.Time
}

func NewLoginLimiter(max int, window time.Duration) *LoginLimiter {
	return &LoginLimiter{max: max, window: window, failures: map[string][]time.Time{}, inFlight: map[string]int{}, now: time.Now}
}

func (l *LoginLimiter) prune(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	fs := l.failures[key]
	i := 0
	for i < len(fs) && fs[i].Before(cutoff) {
		i++
	}
	fs = fs[i:]
	if len(fs) == 0 {
		delete(l.failures, key)
	} else {
		l.failures[key] = fs
	}
	return fs
}

// Allowed reports whether a login attempt may proceed, and if not, how long to wait.
func (l *LoginLimiter) Allowed(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fs := l.prune(key)
	if len(fs) < l.max {
		return true, 0
	}
	return false, fs[0].Add(l.window).Sub(l.now())
}

// Reserve is Allowed for attempts made in parallel: attempts in progress count
// as failures until release is called, so N simultaneous guesses cannot all pass
// a check made before any of them failed. Call release exactly once, after Fail
// if the attempt failed.
func (l *LoginLimiter) Reserve(key string) (ok bool, wait time.Duration, release func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fs := l.prune(key)
	if len(fs)+l.inFlight[key] >= l.max {
		wait = l.window
		if len(fs) > 0 {
			wait = fs[0].Add(l.window).Sub(l.now())
		}
		return false, max(wait, time.Second), func() {}
	}
	l.inFlight[key]++
	var once sync.Once
	return true, 0, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.inFlight[key]--; l.inFlight[key] <= 0 {
				delete(l.inFlight, key)
			}
		})
	}
}

func (l *LoginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(key)
	l.failures[key] = append(l.failures[key], l.now())
}

func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// Sweep drops expired entries so the map does not grow without bound.
func (l *LoginLimiter) Sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.failures {
		l.prune(key)
	}
}
