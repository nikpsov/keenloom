package keendnscloud

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerAutoModeAndBlackholeProtection(t *testing.T) {
	resets := 0
	currentIface := "opkgtun5"
	currentUp := true
	directOK := true
	tunnelOK := true

	hookPath := filepath.Join(t.TempDir(), "86-keenloom-keendns.sh")
	mgr := New(Deps{
		Run:    func(context.Context, string, string, ...string) error { return nil },
		Output: func(context.Context, string, ...string) (string, error) { return "", nil },
		ResolveTarget: func(target string) (string, bool) {
			if target == "exit:vk-1" {
				return currentIface, currentUp
			}
			return "", false
		},
		ProbeDirect: func(context.Context, []string) bool { return directOK },
		ProbeTunnel: func(context.Context, string, []string) bool { return tunnelOK },
		Relays: func(context.Context) ([]netip.Addr, []string, error) {
			return []netip.Addr{netip.MustParseAddr("1.2.3.4"), netip.MustParseAddr("192.168.1.1")}, nil, nil
		},
		ResetAgent: func(context.Context) { resets++ },
		HookPath:   hookPath,
	})

	ctx := context.Background()

	// 1. В режиме auto, когда прямой канал доступен -> остаёмся напрямую (туннель в резерве).
	if err := mgr.Apply(ctx, Config{Mode: ModeAuto, Target: "exit:vk-1"}); err != nil {
		t.Fatalf("Apply(auto direct ok): %v", err)
	}
	st := mgr.Status()
	if st.Mode != ModeAuto || st.Active || st.Route != RouteDirect {
		t.Fatalf("expected auto/direct, got %+v", st)
	}
	if resets != 0 {
		t.Fatalf("expected 0 resets when staying direct, got %d", resets)
	}

	// 2. Прямой канал пропал: после 2 проб (6 тиков) переключаемся на туннель.
	directOK = false
	for range probeEvery * directFailThreshold {
		mgr.step(ctx, nil)
	}
	st = mgr.Status()
	if !st.Active || st.Route != RouteTunnel || st.Interface != "opkgtun5" {
		t.Fatalf("expected switch to tunnel, got %+v", st)
	}
	if resets != 1 {
		t.Fatalf("expected 1 reset on switch to tunnel, got %d", resets)
	}
	rawHook, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatalf("read hook: %v", err)
	}
	if !strings.Contains(string(rawHook), bypassMarkMatch) {
		t.Fatalf("hook missing BypassMark return rule:\n%s", string(rawHook))
	}

	// 3. «Чёрная дыра» VK TURN: opkgtun5 всё ещё UP, но ProbeTunnel == false.
	// После 2 проб туннеля должен произойти откат на основной канал!
	tunnelOK = false
	for range probeEvery * tunnelFailThreshold {
		mgr.step(ctx, nil)
	}
	st = mgr.Status()
	if st.Active || st.Route != RouteFallback {
		t.Fatalf("expected fallback on blackhole tunnel, got %+v", st)
	}
	if resets != 2 {
		t.Fatalf("expected reset on blackhole fallback, got %d", resets)
	}

	// 4. Туннель ожил -> возвращаемся в туннель (прямой всё ещё недоступен).
	tunnelOK = true
	for range probeEvery {
		mgr.step(ctx, nil)
	}
	st = mgr.Status()
	if !st.Active || st.Route != RouteTunnel {
		t.Fatalf("expected recovery to tunnel, got %+v", st)
	}

	// 5. Прямой канал ожил: после 3 успешных проб возвращаемся на прямой канал.
	directOK = true
	for range probeEvery * directRecoverThreshold {
		mgr.step(ctx, nil)
	}
	st = mgr.Status()
	if st.Active || st.Route != RouteDirect {
		t.Fatalf("expected return to direct in auto mode, got %+v", st)
	}

	// 6. Режим always + Shutdown (S99keenloom stop) -> правила и хук снимаются.
	if err := mgr.Apply(ctx, Config{Mode: ModeAlways, Target: "exit:vk-1"}); err != nil {
		t.Fatalf("Apply(always): %v", err)
	}
	if !mgr.Status().Active {
		t.Fatalf("expected active in always mode, got %+v", mgr.Status())
	}
	mgr.Shutdown(ctx)
	if mgr.Status().Active || mgr.Status().Enabled {
		t.Fatalf("expected inactive after Shutdown, got %+v", mgr.Status())
	}
	if _, err := os.Stat(hookPath); !os.IsNotExist(err) {
		t.Fatalf("expected hook removed on Shutdown, stat err=%v", err)
	}
}

func TestResetCloudAgentWithFakeProc(t *testing.T) {
	root := t.TempDir()
	p1 := filepath.Join(root, "4242")
	_ = os.MkdirAll(p1, 0o755)
	_ = os.WriteFile(filepath.Join(p1, "comm"), []byte("coalagent\n"), 0o644)
	_ = os.WriteFile(filepath.Join(p1, "cmdline"), []byte("/usr/sbin/coalagent\x00--daemon\x00"), 0o644)

	p2 := filepath.Join(root, "4243")
	_ = os.MkdirAll(p2, 0o755)
	_ = os.WriteFile(filepath.Join(p2, "comm"), []byte("ndm\n"), 0o644)
	_ = os.WriteFile(filepath.Join(p2, "cmdline"), []byte("/bin/ndm\x00"), 0o644)

	var killed []int
	n, err := resetCloudAgentWith(context.Background(), root, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err != nil {
		t.Fatalf("resetCloudAgentWith: %v", err)
	}
	if n != 1 || len(killed) != 1 || killed[0] != 4242 {
		t.Fatalf("killed = %v (n=%d), want [4242]", killed, n)
	}
}
