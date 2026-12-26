package instances

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/runtime"
)

func TestClientWatchdogTriggersRestartOnThreshold(t *testing.T) {
	mgr := &Manager{
		running:                make(map[string]*runningEntry),
		watchdogNormalInterval: 20 * time.Millisecond,
		watchdogFailInterval:   10 * time.Millisecond,
		watchdogFailThreshold:  3,
		watchdogMaxRestarts:    5,
		watchdogCircuitPause:   50 * time.Millisecond,
	}

	var probes atomic.Int32
	mgr.probeIfaceFn = func(_ context.Context, iface string, _ []string) bool {
		if iface != "opkgtun5" {
			t.Errorf("unexpected iface: %s", iface)
		}
		probes.Add(1)
		return false
	}

	cur := &runningEntry{
		proc:   &runtime.ManagedProcess{},
		stopCh: make(chan struct{}),
		status: engines.RuntimeStatus{ID: "c1", State: "up"},
	}
	mgr.running["c1"] = cur
	mgr.startClientWatchdog("c1", cur, "opkgtun5")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		restarts := mgr.watchdogRestarts["c1"]
		health := cur.status.Health
		mgr.mu.Unlock()
		if restarts == 1 && health == "degraded" {
			close(cur.stopCh)
			if probes.Load() < 3 {
				t.Fatalf("expected at least 3 probes, got %d", probes.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(cur.stopCh)
	t.Fatalf("watchdog did not trigger restart (probes=%d)", probes.Load())
}

func TestClientWatchdogCircuitBreakerAndRecovery(t *testing.T) {
	mgr := &Manager{
		running:                make(map[string]*runningEntry),
		watchdogRestarts:       map[string]int{"c1": 2},
		watchdogNormalInterval: 15 * time.Millisecond,
		watchdogFailInterval:   10 * time.Millisecond,
		watchdogFailThreshold:  2,
		watchdogMaxRestarts:    2,
		watchdogCircuitPause:   40 * time.Millisecond,
	}

	var allowOK atomic.Bool
	mgr.probeIfaceFn = func(_ context.Context, _ string, _ []string) bool {
		return allowOK.Load()
	}

	cur := &runningEntry{
		proc:   &runtime.ManagedProcess{},
		stopCh: make(chan struct{}),
		status: engines.RuntimeStatus{ID: "c1", State: "up"},
	}
	mgr.running["c1"] = cur
	mgr.startClientWatchdog("c1", cur, "opkgtun5")

	// Должен уйти в paused (circuit breaker), т.к. restarts превысит maxRestarts=2.
	paused := false
	for i := 0; i < 100; i++ {
		mgr.mu.Lock()
		if cur.status.Health == "paused" {
			paused = true
		}
		mgr.mu.Unlock()
		if paused {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !paused {
		close(cur.stopCh)
		t.Fatal("expected watchdog to enter paused state")
	}

	// После восстановления связи должен вернуться в ok.
	allowOK.Store(true)
	recovered := false
	for i := 0; i < 100; i++ {
		mgr.mu.Lock()
		if cur.status.Health == "ok" {
			recovered = true
		}
		mgr.mu.Unlock()
		if recovered {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(cur.stopCh)
	if !recovered {
		t.Fatal("expected watchdog to recover to ok")
	}
}
