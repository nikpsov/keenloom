package instances

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/runtime"
)

type recoveringAdapter struct {
	engines.EngineAdapter
	calls int
}

func (*recoveringAdapter) RequiredBinaries(string, json.RawMessage) []string { return nil }
func (a *recoveringAdapter) BuildClientSpec(context.Context, *engines.Instance, string, string, engines.BinaryLookup, engines.TurnFetcher) (*runtime.ProcessSpec, error) {
	a.calls++
	if a.calls < 3 {
		return nil, errors.New("temporary failure")
	}
	exe, err := os.Executable()
	return &runtime.ProcessSpec{Binary: exe, Args: []string{"-test.run=^TestHelperSleepProcess$"}, Env: []string{"KEENLOOM_TEST_SLEEP_HELPER=1"}}, err
}

func launchFixture(t *testing.T, enabled bool, mode string) (*Manager, *recoveringAdapter) {
	t.Helper()
	p := config.Paths{DataDir: t.TempDir(), RunDir: t.TempDir()}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	file := p.ModuleDir("vk-turn") + "/instances.json"
	st, err := NewStore(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(engines.Instance{ID: "c1", Engine: "mrtt", Name: "private-name", Role: engines.RoleClient, Enabled: enabled, ActivationMode: mode}); err != nil {
		t.Fatal(err)
	}
	st, err = NewStore(file)
	if err != nil {
		t.Fatal(err)
	}
	a := &recoveringAdapter{EngineAdapter: mrtt.NewAdapter()}
	m := NewManager(p, st, engines.NewRegistry(a), cores.NewManager(t.TempDir(), "aarch64-3.10", "", nil), nil, nil, nil, nil, nil)
	t.Cleanup(func() { m.Shutdown(context.Background()) })
	return m, a
}

func TestAutostartDisabledAndReserve(t *testing.T) {
	for _, tt := range []struct {
		enabled      bool
		mode, result string
	}{{false, "always", "skipped-disabled"}, {true, "auto", "managed-auto"}} {
		m, a := launchFixture(t, tt.enabled, tt.mode)
		m.exits = exitreg.NewRegistry(nil)
		inst, _ := m.store.Get("c1")
		inst.NDMSIface = "OpkgTun5"
		if _, err := m.store.Save(inst); err != nil {
			t.Fatal(err)
		}
		m.Autostart(t.Context())
		if ch, up := m.exits.Watch(inst.NDMSIface); ch == nil || up || len(m.exits.List()) != 0 {
			t.Fatal("hub must wait for client readiness")
		}
		if !tt.enabled && !errors.Is(m.Restart(t.Context(), "c1"), ErrDisabled) {
			t.Fatal("disabled restart allowed")
		}
		m.retryDue(t.Context(), time.Now().Add(time.Hour))
		line := m.Diagnostics()[0]
		if !strings.Contains(line, "autostart="+tt.result+" retry=false") || strings.Contains(line, "private-name") || a.calls != 0 {
			t.Fatal(line, a.calls)
		}
	}
}

func TestAutostartRecoversAfterBuildFailure(t *testing.T) {
	m, a := launchFixture(t, true, "")
	m.Autostart(t.Context())
	if line := m.Diagnostics()[0]; !strings.Contains(line, "enabled=true mode=always state=degraded autostart=failed retry=true") {
		t.Fatal(line)
	}
	due := m.launches["c1"].retry.due
	m.retryDue(t.Context(), due.Add(-time.Second))
	if a.calls != 1 {
		t.Fatal(a.calls)
	}
	m.retryDue(t.Context(), due)
	if a.calls != 2 {
		t.Fatal(a.calls)
	}
	next := m.launches["c1"].retry.due
	if !next.After(due) {
		t.Fatal("no backoff")
	}
	m.retryDue(t.Context(), next)
	m.retryDue(t.Context(), next.Add(time.Hour))
	if line := m.Diagnostics()[0]; a.calls != 3 || !strings.Contains(line, "start_failures=2 first=") || !strings.Contains(line, "state=connecting autostart=failed retry=false") {
		t.Fatal(a.calls, line)
	}
}

func TestDisableCancelsPendingAutostart(t *testing.T) {
	m, a := launchFixture(t, true, "always")
	m.Autostart(t.Context())
	if err := m.SetEnabled(t.Context(), "c1", false); err != nil {
		t.Fatal(err)
	}
	m.retryDue(t.Context(), time.Now().Add(time.Hour))
	if line := m.Diagnostics()[0]; a.calls != 1 || !strings.Contains(line, "enabled=false mode=always state=stopped autostart=failed retry=false") {
		t.Fatal(a.calls, line)
	}
}
