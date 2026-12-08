package components

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
)

type stubModule struct {
	desc       Descriptor
	inited     int
	started    int
	stopped    int
	purged     int
	summaryVal RuntimeSummary
}

func (s *stubModule) Descriptor() Descriptor                     { return s.desc }
func (s *stubModule) Init(context.Context, PlatformContext) error { s.inited++; return nil }
func (s *stubModule) Start(context.Context) error                { s.started++; return nil }
func (s *stubModule) Stop(context.Context) error                 { s.stopped++; return nil }
func (s *stubModule) PurgeData(context.Context) error            { s.purged++; return nil }
func (s *stubModule) Summary() RuntimeSummary                    { return s.summaryVal }
func (s *stubModule) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("pong"))
	})
}

func TestComponentLifecycleAndDependencies(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	store, err := NewStore(paths.ComponentsFile())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	events := 0
	mgr := NewManager(store, PlatformContext{
		Paths:        paths,
		PublishEvent: func(string, any) { events++ },
	})

	base := &stubModule{
		desc:       Descriptor{ID: "base", Name: "Base", Category: CategoryTunnels, Status: "stable"},
		summaryVal: RuntimeSummary{BadgeText: "2", ActiveCount: 1, TotalCount: 2, Health: "ok"},
	}
	dep := &stubModule{
		desc: Descriptor{ID: "dep", Name: "Dependent", Category: CategoryRouting, Dependencies: []string{"base"}},
	}
	mgr.Register(base)
	mgr.Register(dep)

	// Initially not installed
	if mgr.IsActive("base") {
		t.Fatal("base should not be active initially")
	}

	// Cannot install dep before base
	if _, err := mgr.Install(context.Background(), "dep"); err == nil {
		t.Fatal("expected error installing dep without base")
	}

	// Install base
	v, err := mgr.Install(context.Background(), "base")
	if err != nil {
		t.Fatalf("install base: %v", err)
	}
	if !v.Installed || !v.Enabled || v.State != StateActive || v.Summary == nil || v.Summary.BadgeText != "2" {
		t.Fatalf("unexpected view after install: %+v", v)
	}
	if base.inited != 1 || base.started != 1 {
		t.Fatalf("expected init=1 start=1, got %d/%d", base.inited, base.started)
	}

	// Now install dep
	if _, err := mgr.Install(context.Background(), "dep"); err != nil {
		t.Fatalf("install dep: %v", err)
	}

	// Cannot disable or uninstall base while dep is active/installed
	if _, err := mgr.SetEnabled(context.Background(), "base", false); err == nil {
		t.Fatal("expected error disabling base while dep is active")
	}
	if _, err := mgr.Uninstall(context.Background(), "base", false); err == nil {
		t.Fatal("expected error uninstalling base while dep is installed")
	}

	// Uninstall dep with purgeData=true
	marker := filepath.Join(paths.ModuleDir("dep"), "test.json")
	_ = os.WriteFile(marker, []byte("{}"), 0o600)
	if _, err := mgr.Uninstall(context.Background(), "dep", true); err != nil {
		t.Fatalf("uninstall dep: %v", err)
	}
	if dep.purged != 1 {
		t.Fatalf("expected dep.purged=1, got %d", dep.purged)
	}
	if _, err := os.Stat(paths.ModuleDir("dep")); !os.IsNotExist(err) {
		t.Fatalf("expected dep module dir removed on purge")
	}

	// Disable and re-enable base
	if _, err := mgr.SetEnabled(context.Background(), "base", false); err != nil {
		t.Fatalf("disable base: %v", err)
	}
	if mgr.IsActive("base") || base.stopped != 1 {
		t.Fatalf("expected base inactive & stopped=1")
	}
	if _, err := mgr.SetEnabled(context.Background(), "base", true); err != nil {
		t.Fatalf("re-enable base: %v", err)
	}
	if !mgr.IsActive("base") || base.started != 2 {
		t.Fatalf("expected base active & started=2")
	}

	// MountAPIs with active gate
	mux := http.NewServeMux()
	mgr.MountAPIs(mux, func(modID string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !mgr.IsActive(modID) {
				http.Error(w, "inactive", http.StatusConflict)
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/base/ping", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "pong" {
		t.Fatalf("expected 200 pong for active base, got %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/dep/ping", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for inactive dep, got %d", rec.Code)
	}

	if events < 4 {
		t.Fatalf("expected components.changed events, got %d", events)
	}
}
