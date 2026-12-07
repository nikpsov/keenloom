package runtime

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRingLogTrimAndTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.log")
	rl := NewRingLog(p, 1024, nil)
	defer rl.Close()
	for i := 0; i < 60; i++ {
		rl.Append(strings.Repeat("x", 40))
	}
	lines := rl.Tail(10)
	if len(lines) != 10 {
		t.Fatalf("expected 10 tail lines, got %d", len(lines))
	}
}

func TestBackoffGrowthAndStableReset(t *testing.T) {
	now := time.Unix(1700000000, 0)
	b := NewBackoff()
	b.now = func() time.Time { return now }

	if d := b.Next(); d != 5*time.Second {
		t.Fatalf("1st backoff = %v, want 5s", d)
	}
	if d := b.Next(); d != 10*time.Second {
		t.Fatalf("2nd backoff = %v, want 10s", d)
	}
	for i := 0; i < 10; i++ {
		b.Next()
	}
	if d := b.Next(); d != BackoffMax {
		t.Fatalf("capped backoff = %v, want %v", d, BackoffMax)
	}

	b.MarkStarted()
	now = now.Add(StableResetAt + time.Second)
	if d := b.Next(); d != BackoffBase {
		t.Fatalf("after stable run expected reset to %v, got %v", BackoffBase, d)
	}
}

func TestMatchFatalSignature(t *testing.T) {
	sigs := []string{"error 401: Unauthorized", "TURN Allocate: Allocate error"}
	if !MatchFatalSignature("04:12:00 [mrtt] error 401: Unauthorized", sigs) {
		t.Fatal("expected fatal signature match")
	}
	if MatchFatalSignature("04:12:00 [mrtt] 9/9 workers active", sigs) {
		t.Fatal("unexpected fatal signature match")
	}
}
