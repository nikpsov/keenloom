package auth

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	ipMaxFailures   = 5
	ipBlockDuration = 30 * time.Second

	routerMaxFailures = 4
	routerWindow      = 3 * time.Minute
)

type ipEntry struct {
	failures  int
	blockedTo time.Time
	inFlight  int
}

// LoginThrottle ограничивает количество неудачных попыток входа с одного IP.
type LoginThrottle struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*ipEntry
}

func NewLoginThrottle() *LoginThrottle {
	return &LoginThrottle{
		now:     time.Now,
		entries: make(map[string]*ipEntry),
	}
}

func (t *LoginThrottle) Begin(ip string) (retryAfter time.Duration, blocked bool) {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()

	e, ok := t.entries[ip]
	if !ok {
		e = &ipEntry{}
		t.entries[ip] = e
	}
	if now.Before(e.blockedTo) {
		return e.blockedTo.Sub(now), true
	}
	if !e.blockedTo.IsZero() && !now.Before(e.blockedTo) {
		e.blockedTo = time.Time{}
		e.failures = 0
	}
	if e.failures+e.inFlight >= ipMaxFailures {
		return ipBlockDuration, true
	}
	e.inFlight++
	return 0, false
}

func (t *LoginThrottle) Done(ip string) {
	t.mu.Lock()
	if e, ok := t.entries[ip]; ok && e.inFlight > 0 {
		e.inFlight--
	}
	t.mu.Unlock()
}

func (t *LoginThrottle) Fail(ip string) bool {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()

	e, ok := t.entries[ip]
	if !ok {
		e = &ipEntry{}
		t.entries[ip] = e
	}
	e.failures++
	if e.failures >= ipMaxFailures {
		e.blockedTo = now.Add(ipBlockDuration)
		return true
	}
	return false
}

func (t *LoginThrottle) Success(ip string) {
	t.mu.Lock()
	delete(t.entries, ip)
	t.mu.Unlock()
}

// RouterLimiter защищает веб-интерфейс роутера Keenetic от глобального локаута:
// максимум 4 ошибки в скользящем 3-минутном окне суммарно со всех IP.
type RouterLimiter struct {
	mu          sync.Mutex
	now         func() time.Time
	persistPath string
	fails       []time.Time
	inFlight    int
}

func NewRouterLimiter(persistPath string) *RouterLimiter {
	return newRouterLimiter(persistPath, time.Now)
}

func newRouterLimiter(persistPath string, now func() time.Time) *RouterLimiter {
	rl := &RouterLimiter{
		now:         now,
		persistPath: persistPath,
	}
	rl.load()
	return rl
}

func (r *RouterLimiter) Begin() (retryAfter time.Duration, blocked bool) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()

	r.pruneLocked(now)
	if len(r.fails)+r.inFlight >= routerMaxFailures {
		if len(r.fails) > 0 {
			wait := r.fails[0].Add(routerWindow).Sub(now)
			if wait < time.Second {
				wait = time.Second
			}
			return wait, true
		}
		return time.Second, true
	}
	r.inFlight++
	return 0, false
}

func (r *RouterLimiter) Done() {
	r.mu.Lock()
	if r.inFlight > 0 {
		r.inFlight--
	}
	r.mu.Unlock()
}

func (r *RouterLimiter) Fail() bool {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()

	r.pruneLocked(now)
	r.fails = append(r.fails, now)
	r.saveLocked()
	return len(r.fails) >= routerMaxFailures
}

func (r *RouterLimiter) pruneLocked(now time.Time) {
	cutoff := now.Add(-routerWindow)
	dst := r.fails[:0]
	for _, ts := range r.fails {
		if ts.After(cutoff) {
			dst = append(dst, ts)
		}
	}
	r.fails = dst
}

func (r *RouterLimiter) load() {
	if r.persistPath == "" {
		return
	}
	raw, err := os.ReadFile(r.persistPath)
	if err != nil {
		return
	}
	var unixSecs []int64
	if err := json.Unmarshal(raw, &unixSecs); err != nil {
		return
	}
	now := r.now()
	for _, s := range unixSecs {
		r.fails = append(r.fails, time.Unix(s, 0))
	}
	r.pruneLocked(now)
}

func (r *RouterLimiter) saveLocked() {
	if r.persistPath == "" {
		return
	}
	unixSecs := make([]int64, 0, len(r.fails))
	for _, ts := range r.fails {
		unixSecs = append(unixSecs, ts.Unix())
	}
	raw, err := json.Marshal(unixSecs)
	if err != nil {
		return
	}
	_ = config.WriteFileAtomic(r.persistPath, raw, 0o600)
}
