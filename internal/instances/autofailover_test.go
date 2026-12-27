package instances

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestAutoFailoverLifecycleAndHysteresis(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := st.Save(engines.Instance{
		ID:             "c1",
		Name:           "Reserve",
		Role:           engines.RoleClient,
		Engine:         "qwdtt",
		Enabled:        true,
		BindWAN:        "UsbLte0",
		NDMSIface:      "OpkgTun5",
		ActivationMode: engines.ActivationAuto,
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	isUp := false
	directOK := true
	wans := []ndms.WANInfo{{
		ID:         "UsbLte0",
		SystemName: "eth3",
		Address:    "10.0.0.2",
		Gateway:    "10.0.0.1",
		Connected:  true,
		DefaultGW:  true,
	}}
	startCount := 0
	stopCount := 0

	var mgr *Manager
	mgr = &Manager{
		paths:                    config.Paths{RunDir: t.TempDir()},
		store:                    st,
		running:                  make(map[string]*runningEntry),
		autoFailoverFailCount:    3,
		autoFailoverRecoverDelay: 5 * time.Minute,
		autoFailoverOtherGWDelay: 60 * time.Second,
		listWANsFn: func(context.Context) ([]ndms.WANInfo, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]ndms.WANInfo(nil), wans...), nil
		},
		probeIfaceFn: func(context.Context, string, []string) bool {
			mu.Lock()
			defer mu.Unlock()
			return directOK
		},
		autoIsRunningFn: func(string) bool {
			mu.Lock()
			defer mu.Unlock()
			return isUp
		},
		autoStartFn: func(context.Context, string) error {
			mu.Lock()
			defer mu.Unlock()
			isUp = true
			startCount++
			return nil
		},
		autoStopFn: func(context.Context, string) {
			mu.Lock()
			defer mu.Unlock()
			isUp = false
			stopCount++
			mgr.mu.Lock()
			if s := mgr.autoStates[inst.ID]; s != nil {
				s.managed = false
				s.okSince = time.Time{}
			}
			mgr.mu.Unlock()
		},
	}

	t.Cleanup(func() {
		mgr.mu.Lock()
		for _, rl := range mgr.logs {
			rl.Close()
		}
		mgr.mu.Unlock()
	})

	ctx := context.Background()
	now := time.Now()

	// 1. Прямой канал работает — клиент остаётся в standby.
	mgr.runAutoFailoverStep(ctx, now)
	if startCount != 0 {
		t.Fatalf("expected 0 starts when direct OK, got %d", startCount)
	}
	if rv := mgr.runtimeLocked(inst.ID); rv.State != "standby" {
		t.Fatalf("expected standby state, got %q", rv.State)
	}

	// 2. Включаются ограничения: 2 сбоя недостаточно, на 3-й должен стартовать.
	mu.Lock()
	directOK = false
	mu.Unlock()
	mgr.runAutoFailoverStep(ctx, now.Add(15*time.Second))
	mgr.runAutoFailoverStep(ctx, now.Add(30*time.Second))
	if startCount != 0 {
		t.Fatalf("expected 0 starts before threshold, got %d", startCount)
	}
	mgr.runAutoFailoverStep(ctx, now.Add(45*time.Second))
	if startCount != 1 || !isUp {
		t.Fatalf("expected start on 3rd failure, startCount=%d isUp=%v", startCount, isUp)
	}

	// 3. Ограничения сняты, но 5 минут ещё не прошло — туннель НЕ должен останавливаться.
	mu.Lock()
	directOK = true
	// OpkgTun5 стал defaultgw, модем остался connected.
	wans = []ndms.WANInfo{
		{ID: "UsbLte0", SystemName: "eth3", Address: "10.0.0.2", Connected: true, DefaultGW: false},
		{ID: "OpkgTun5", SystemName: "opkgtun5", Address: "10.77.0.2", Connected: true, DefaultGW: true},
	}
	mu.Unlock()

	mgr.runAutoFailoverStep(ctx, now.Add(60*time.Second))
	mgr.runAutoFailoverStep(ctx, now.Add(4*time.Minute))
	if stopCount != 0 || !isUp {
		t.Fatalf("expected tunnel to stay up during hysteresis, stopCount=%d isUp=%v", stopCount, isUp)
	}

	// 4. Прошло >= 5 минут стабильности — туннель останавливается.
	mgr.runAutoFailoverStep(ctx, now.Add(6*time.Minute+5*time.Second))
	if stopCount != 1 || isUp {
		t.Fatalf("expected tunnel to stop after recoverDelay, stopCount=%d isUp=%v", stopCount, isUp)
	}
}

func TestAutoFailoverRespectsManualStartAndMultiWAN(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Save(engines.Instance{
		ID:             "c1",
		Name:           "Reserve",
		Role:           engines.RoleClient,
		Engine:         "qwdtt",
		Enabled:        true,
		BindWAN:        "UsbLte0",
		NDMSIface:      "OpkgTun5",
		ActivationMode: engines.ActivationAuto,
	})

	startCount := 0
	stopCount := 0
	isUp := false

	var mgr *Manager
	mgr = &Manager{
		store:                 st,
		running:               make(map[string]*runningEntry),
		autoFailoverFailCount: 1,
		listWANsFn: func(context.Context) ([]ndms.WANInfo, error) {
			return []ndms.WANInfo{
				{ID: "ISP", SystemName: "eth2", Address: "1.2.3.4", Connected: true, DefaultGW: true},
				{ID: "UsbLte0", SystemName: "eth3", Address: "10.0.0.2", Connected: true, DefaultGW: false},
			}, nil
		},
		probeIfaceFn:    func(context.Context, string, []string) bool { return false },
		autoIsRunningFn: func(string) bool { return isUp },
		autoStartFn: func(context.Context, string) error {
			startCount++
			isUp = true
			return nil
		},
		autoStopFn: func(context.Context, string) {
			stopCount++
			isUp = false
		},
	}

	// Проводной ISP активен (defaultgw=true) — резерв на модеме не должен запускаться.
	mgr.runAutoFailoverStep(context.Background(), time.Now())
	if startCount != 0 {
		t.Fatalf("expected no start while higher-priority ISP is defaultgw, got %d", startCount)
	}

	// Пользователь запустил клиент вручную (managed=false) — автоматика не должна его останавливать.
	isUp = true
	mgr.runAutoFailoverStep(context.Background(), time.Now().Add(10*time.Minute))
	if stopCount != 0 {
		t.Fatalf("expected manual start not to be stopped by auto failover, got %d stops", stopCount)
	}
}

func reviewAutoManager(t *testing.T, ids ...string) *Manager {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		_, err = store.Save(engines.Instance{ID: id, Name: id, Role: engines.RoleClient, Engine: "qwdtt", Enabled: true, BindWAN: "USB", ActivationMode: engines.ActivationAuto})
		if err != nil {
			t.Fatal(err)
		}
	}
	return &Manager{store: store, paths: config.Paths{RunDir: t.TempDir()}, autoFailoverFailCount: 1,
		listWANsFn: func(context.Context) ([]ndms.WANInfo, error) {
			return []ndms.WANInfo{{ID: "USB", SystemName: "eth3", Connected: true, DefaultGW: true}}, nil
		},
		autoStartFn: func(context.Context, string) error { t.Fatal("unexpected automatic start"); return nil },
		autoStopFn:  func(context.Context, string) { t.Fatal("unexpected automatic stop") },
	}
}

func TestAutoFailoverDiscardsStaleProbe(t *testing.T) {
	for _, scenario := range []string{"manual-start", "change-mode", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			m := reviewAutoManager(t, "c1")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			up := scenario == "change-mode"
			m.autoIsRunningFn = func(string) bool { return up }
			state := m.autoStateLocked("c1")
			state.managed = up
			state.okSince = time.Now().Add(-time.Hour)
			m.probeIfaceFn = func(context.Context, string, []string) bool {
				defer m.lockOperation("c1")()
				switch scenario {
				case "manual-start":
					up = true
				case "change-mode":
					inst, _ := m.store.Get("c1")
					inst.ActivationMode = engines.ActivationAlways
					if _, err := m.store.Save(inst); err != nil {
						t.Fatal(err)
					}
					return true
				case "cancel":
					cancel()
				}
				return false
			}
			m.runAutoFailoverStep(ctx, time.Now())
			if state.failStreak != 0 {
				t.Fatal("discarded probe counted as failure")
			}
		})
	}
}

func TestAutoFailoverIndependentDeadlines(t *testing.T) {
	m := reviewAutoManager(t, "c1", "c2")
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		m.probeIfaceFn = func(ctx context.Context, _ string, _ []string) bool {
			calls++
			if calls == 1 {
				<-ctx.Done()
				return false
			}
			if ctx.Err() != nil {
				t.Fatal("second client inherited expired deadline")
			}
			return true
		}
		m.runAutoFailoverStep(t.Context(), time.Now())
		if calls != 2 {
			t.Fatalf("probes=%d", calls)
		}
	})
}
