package instances

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/runtime"
)

func TestHelperSleepProcess(t *testing.T) {
	if os.Getenv("KEENLOOM_TEST_SLEEP_HELPER") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func startTestSleepProcess(t *testing.T, ringLog *runtime.RingLog, onExit func(error)) *runtime.ManagedProcess {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	proc := runtime.NewManagedProcess(runtime.ProcessSpec{
		Binary: exe,
		Args:   []string{"-test.run=^TestHelperSleepProcess$"},
		Env:    []string{"KEENLOOM_TEST_SLEEP_HELPER=1"},
		OnExit: onExit,
	}, ringLog)
	if err := proc.Start(); err != nil {
		t.Fatalf("proc.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		proc.Stop(ctx)
	})
	return proc
}

func TestClientConnectTimeoutTerminatesStuckClient(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()
	st, err := NewStore(filepath.Join(paths.ModuleDir("vk-turn"), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths, st, engines.NewRegistry(), nil, nil, nil, nil, nil, nil)
	mgr.clientConnectTimeout = 150 * time.Millisecond

	ringLog := runtime.NewRingLog(filepath.Join(dir, "qwdtt-c1.log"), 32*1024, nil)
	defer ringLog.Close()

	exited := make(chan struct{}, 1)
	proc := startTestSleepProcess(t, ringLog, func(error) {
		select {
		case exited <- struct{}{}:
		default:
		}
	})

	entry := &runningEntry{
		proc:        proc,
		ringLog:     ringLog,
		status:      engines.RuntimeStatus{ID: "qwdtt-c1", State: "connecting", PID: proc.PID()},
		stopCh:      make(chan struct{}),
		connectDone: make(chan struct{}),
	}
	mgr.mu.Lock()
	mgr.running["qwdtt-c1"] = entry
	mgr.mu.Unlock()

	mgr.watchClientConnectTimeout("qwdtt-c1", entry)

	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("expected stuck connecting client to be terminated after connect timeout")
	}

	tail := strings.Join(ringLog.Tail(10), "\n")
	if !strings.Contains(tail, "не получена конфигурация туннеля") {
		t.Fatalf("expected timeout message in ring log, got: %q", tail)
	}
}

func TestClientConnectTimeoutCancelledOnUp(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()
	st, err := NewStore(filepath.Join(paths.ModuleDir("vk-turn"), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths, st, engines.NewRegistry(), nil, nil, nil, nil, nil, nil)
	mgr.clientConnectTimeout = 150 * time.Millisecond

	ringLog := runtime.NewRingLog(filepath.Join(dir, "qwdtt-c1.log"), 32*1024, nil)
	defer ringLog.Close()

	exited := make(chan struct{}, 1)
	proc := startTestSleepProcess(t, ringLog, func(error) {
		select {
		case exited <- struct{}{}:
		default:
		}
	})

	entry := &runningEntry{
		proc:        proc,
		ringLog:     ringLog,
		status:      engines.RuntimeStatus{ID: "qwdtt-c1", State: "connecting", PID: proc.PID()},
		stopCh:      make(chan struct{}),
		connectDone: make(chan struct{}),
	}
	mgr.mu.Lock()
	mgr.running["qwdtt-c1"] = entry
	mgr.mu.Unlock()

	mgr.watchClientConnectTimeout("qwdtt-c1", entry)

	if err := mgr.applyClientConfig(context.Background(), engines.Instance{
		ID:     "qwdtt-c1",
		Name:   "test",
		Engine: "qwdtt",
		Role:   engines.RoleClient,
	}, "10.77.66.2", 1280); err != nil {
		t.Fatalf("applyClientConfig: %v", err)
	}

	select {
	case <-exited:
		t.Fatal("client should not be terminated after transitioning to up")
	case <-time.After(350 * time.Millisecond):
	}
}
