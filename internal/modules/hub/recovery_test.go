package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestColdBootDelayedVKTurn(t *testing.T) {
	for _, mode := range []string{ViaModeGateway, ViaModeTransit, ViaModeCustom} {
		t.Run(mode, func(t *testing.T) {
			cmds := make(chan string, 256)
			failFirst := mode == ViaModeTransit
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`{"Wireguard5":{"description":"kl-node // test","interface-name":"nwg5","type":"Wireguard"}}`))
					return
				}
				if r.Method == http.MethodPost {
					var body struct{ Parse string }
					_ = json.NewDecoder(r.Body).Decode(&body)
					if body.Parse != "" {
						cmds <- body.Parse
						if failFirst && strings.HasPrefix(body.Parse, "ip route ") {
							failFirst = false
							http.Error(w, "NDMS starting", 503)
							return
						}
					}
				}
				_, _ = w.Write([]byte("{}"))
			}))
			defer srv.Close()
			dir := t.TempDir()
			store, err := NewStore(filepath.Join(dir, "config.json"))
			if err != nil {
				t.Fatal(err)
			}
			const iface = "OpkgTun5"
			exits := exitreg.NewRegistry(nil)
			exits.Expect(iface)
			sp := &SpokeConfig{
				ViaExitIface: iface, ViaMode: mode, EndpointOverride: "10.77.0.1",
				HubHost: "192.0.2.1", Port: 51820, NDMSIface: "Wireguard5", WGHubPubKey: "PUB",
				NodeTunIP: "10.188.0.2/32", HubTunIP: "127.0.0.1", CtrlPort: 9443,
			}
			target := "10.77.0.1"
			if mode == ViaModeTransit {
				target = sp.HubHost
			}
			if mode == ViaModeGateway {
				target = "10.78.0.1"
			}
			// A cached route is no proof that NDMS restored it after reboot.
			sp.ViaEndpointRoute = target + "/32"
			if err := store.Save(Config{Role: RoleSpoke, Spoke: sp}); err != nil {
				t.Fatal(err)
			}
			mgr := NewManager(components.PlatformContext{Exits: exits, OpkgTun: ndms.NewOpkgTunManager(ndms.NewClient(ndms.ClientOptions{BaseURL: srv.URL + "/rci"}), nil)}, store, dir)
			ctx := context.Background()
			defer mgr.Stop(ctx)
			if err := mgr.Start(ctx); err != nil {
				t.Fatal(err)
			}
			if len(cmds) != 0 || len(exits.List()) != 0 {
				t.Fatal("configured before RAWCONF")
			}
			waitFor := func(want string) {
				t.Helper()
				timer := time.NewTimer(7 * time.Second)
				defer timer.Stop()
				for {
					select {
					case cmd := <-cmds:
						if cmd == want {
							return
						}
						if strings.Contains(cmd, " endpoint ") {
							t.Fatalf("unexpected %q before %q", cmd, want)
						}
					case <-timer.C:
						t.Fatalf("missing %q", want)
					}
				}
			}
			ex := exitreg.ExitDescriptor{InstanceID: "client", NDMSIface: iface, State: "up", GatewayIP: "10.78.0.1"}
			exits.Upsert(ex)
			route := func(ip string) string { return "ip route " + ip + " " + iface + " auto" }
			endpoint := func(ip string) string { return "interface Wireguard5 wireguard peer PUB endpoint " + ip + ":51820" }
			waitFor(route(target))
			if mode == ViaModeTransit {
				waitFor(route(target))
			}
			waitFor(endpoint(target))
			waitFor("ip route 127.0.0.1 Wireguard5 auto")
			exits.Remove(ex.InstanceID)
			ex.GatewayIP = "10.79.0.1"
			exits.Upsert(ex)
			if mode == ViaModeGateway {
				target = ex.GatewayIP
			}
			waitFor(route(target))
			waitFor(endpoint(target))
		})
	}
}

func TestSpokeRepairAfterThreeFailuresAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// An invalid URL makes check-in fail immediately without network I/O.
		store := &Store{cfg: Config{Role: RoleSpoke, Spoke: &SpokeConfig{HubTunIP: "invalid host", ViaExitIface: "OpkgTun5"}}}
		mgr := NewManager(components.PlatformContext{}, store, "")
		if err := mgr.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer mgr.Stop(context.Background())
		synctest.Wait()
		updated := func() <-chan struct{} {
			mgr.spokeMu.Lock()
			defer mgr.spokeMu.Unlock()
			return mgr.spokeUpdated
		}
		initial := updated()
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if initial != updated() {
			t.Fatal("repair before third failure")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		repaired := updated()
		if initial == repaired {
			t.Fatal("third failed check-in did not reapply configuration")
		}
		time.Sleep(50 * time.Second)
		synctest.Wait()
		if repaired != updated() {
			t.Fatal("repeated repair during cooldown")
		}
		time.Sleep(25 * time.Second)
		synctest.Wait()
		if repaired == updated() {
			t.Fatal("repair did not resume after cooldown")
		}
	})
}
