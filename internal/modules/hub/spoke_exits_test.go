package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestAvailableExitsMergesExitRegAndNDMS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"OpkgTun5": {"description":"kl-tc // family","state":"up","connected":"yes","address":"10.77.66.3","mask":"255.255.255.255"},
			"OpkgTun6": {"description":"kl-ts // server","state":"up","connected":"yes"},
			"Wireguard5": {"description":"kl-node // main","state":"up","connected":"yes"},
			"Wireguard0": {"description":"External WG","state":"up","connected":"yes","address":"10.8.0.2","mask":"255.255.255.0"},
			"Proxy0": {"description":"DE GERMANY // VREALITY","state":"up","connected":"yes"},
			"Proxy1": {"description":"Disabled Proxy","state":"down","connected":"no"}
		}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	exits := exitreg.NewRegistry(nil)
	exits.Upsert(exitreg.ExitDescriptor{
		InstanceID:  "vk-1",
		Name:        "family",
		Engine:      "mrtt",
		Kind:        "tun",
		KernelIface: "opkgtun5",
		NDMSIface:   "OpkgTun5",
		LocalAddr:   "10.77.66.3/32",
		GatewayIP:   "10.77.66.1",
		State:       "up",
	})

	opkg := ndms.NewOpkgTunManager(ndms.NewClient(ndms.ClientOptions{BaseURL: srv.URL + "/rci"}), nil)
	mgr := NewManager(components.PlatformContext{
		OpkgTun: opkg,
		Exits:   exits,
	}, store, dir)

	got := mgr.AvailableExits(context.Background())
	if len(got) != 3 {
		t.Fatalf("expected 3 exits (OpkgTun5, Proxy0, Wireguard0), got %+v", got)
	}
	if got[0].NDMSIface != "OpkgTun5" || got[0].Engine != "mrtt" {
		t.Fatalf("expected exitreg entry first, got %+v", got[0])
	}
	byIface := make(map[string]exitreg.ExitDescriptor, len(got))
	for _, ex := range got {
		byIface[ex.NDMSIface] = ex
	}
	if pr, ok := byIface["Proxy0"]; !ok || pr.Kind != "proxy" || pr.Engine != "ndms" || pr.KernelIface != "t2s0" || pr.Name != "DE GERMANY // VREALITY" {
		t.Fatalf("unexpected Proxy0 exit: %+v", pr)
	}
	if wg, ok := byIface["Wireguard0"]; !ok || wg.Kind != "tun" || wg.Engine != "ndms" || wg.LocalAddr != "10.8.0.2/24" {
		t.Fatalf("unexpected Wireguard0 exit: %+v", wg)
	}

	// Verify resolveViaTunnelConfig works for third-party NDMS tunnels.
	mode, ep, err := mgr.resolveViaTunnelConfig(context.Background(), "Proxy0", ViaModeTransit, "", "")
	if err != nil || mode != ViaModeTransit || ep != "" {
		t.Fatalf("Proxy0 transit failed: mode=%q ep=%q err=%v", mode, ep, err)
	}
	mode, ep, err = mgr.resolveViaTunnelConfig(context.Background(), "Wireguard0", ViaModeGateway, "", "")
	if err != nil || mode != ViaModeGateway || ep != "10.8.0.1" {
		t.Fatalf("Wireguard0 gateway failed: mode=%q ep=%q err=%v", mode, ep, err)
	}
}
