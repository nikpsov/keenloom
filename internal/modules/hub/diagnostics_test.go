package hub

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestExitChangeKeepsRouteOnDeleteError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"error","message":"argument parse error."}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	sp := &SpokeConfig{ViaExitIface: "OpkgTun5", ViaEndpointRoute: "10.77.66.1/32"}
	if err = store.Save(Config{Role: RoleSpoke, Spoke: sp}); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(components.PlatformContext{OpkgTun: ndms.NewOpkgTunManager(ndms.NewClient(ndms.ClientOptions{BaseURL: srv.URL + "/rci"}), nil)}, store, dir)
	empty := ""
	if err = mgr.UpdateSpoke(t.Context(), UpdateSpokeRequest{ViaExitIface: &empty}); err == nil {
		t.Fatal("switch succeeded after delete failure")
	}
	if got := store.Get().Spoke; got.ViaExitIface != sp.ViaExitIface || got.ViaEndpointRoute != sp.ViaEndpointRoute {
		t.Fatal("lost route")
	}
	if err = mgr.ToggleSpoke(t.Context(), false); err == nil || store.Get().Spoke.ViaEndpointRoute == "" {
		t.Fatal("pause lost failed cleanup")
	}
}

func TestCheckinDiagnosticHistory(t *testing.T) {
	mgr := &Manager{}
	mod := &Module{mgr: mgr}
	now := time.Now()
	mgr.checkinError.changed("private", now)
	mgr.checkinError.changed("private", now.Add(time.Second))
	mgr.checkinError.changed("", now.Add(time.Minute))
	report := strings.Join(mod.Diagnostics(), " ")
	if !strings.Contains(report, "count=2") || !strings.Contains(report, "recovered=true") || strings.Contains(report, "private") {
		t.Fatal(report)
	}
}
