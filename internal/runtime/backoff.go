package runtime

import (
	"sync"
	"time"
)

const (
	BackoffBase   = 5 * time.Second
	BackoffMax    = 5 * time.Minute
	StableResetAt = 10 * time.Minute
)

// Backoff реализует анти-флаппинг задержки 5s -> 5m со сбросом после 10m стабильной работы.
type Backoff struct {
	mu      sync.Mutex
	cur     time.Duration
	started time.Time
	now     func() time.Time
}

func NewBackoff() *Backoff {
	return &Backoff{now: time.Now}
}

func (b *Backoff) MarkStarted() {
	b.mu.Lock()
	b.started = b.now()
	b.mu.Unlock()
}

func (b *Backoff) Next() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.started.IsZero() && b.now().Sub(b.started) >= StableResetAt {
		b.cur = 0
	}
	if b.cur == 0 {
		b.cur = BackoffBase
	} else {
		b.cur *= 2
		if b.cur > BackoffMax {
			b.cur = BackoffMax
		}
	}
	return b.cur
}

func (b *Backoff) Reset() {
	b.mu.Lock()
	b.cur = 0
	b.started = time.Time{}
	b.mu.Unlock()
}
