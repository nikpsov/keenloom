package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestInitialCheckinWaitsForIPv4(t *testing.T) {
	for _, signal := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			gate := &ndms.IPv4Gate{}
			m := NewManager(components.PlatformContext{}, &Store{cfg: Config{Role: RoleSpoke, Spoke: &SpokeConfig{HubTunIP: "invalid host"}}}, "")
			m.spokeReady = gate.Arm("Wireguard5")
			m.ensureSpokeCheckinLoop()
			defer m.Stop(context.Background())
			count := func() uint64 {
				synctest.Wait()
				m.checkinError.mu.Lock()
				defer m.checkinError.mu.Unlock()
				return m.checkinError.count
			}
			time.Sleep(8 * time.Second)
			if count() != 0 {
				t.Fatal("check-in before IPv4")
			}
			if signal {
				gate.Observe([]ndms.Event{{Type: "iflayerchanged", ID: "Wireguard5", Layer: "ipv4", Level: "running"}})
			} else {
				time.Sleep(7 * time.Second)
			}
			if count() != 1 {
				t.Fatalf("signal=%t: first request absent", signal)
			}
			time.Sleep(5 * time.Second)
			if count() != 2 {
				t.Fatal("retry must not wait for another event")
			}
		})
	}
}

func TestSamePeerRoutes(t *testing.T) {
	peers := []RemotePeerInfo{{Name: "first", TunnelIP: "192.0.2.1"}}
	next := []RemotePeerInfo{{Name: "second", TunnelIP: "192.0.2.1"}}
	if !samePeerRoutes(peers, next) {
		t.Fatal("metadata should not reconfigure WG")
	}
	next[0].TunnelIP = "192.0.2.2"
	if samePeerRoutes(peers, next) {
		t.Fatal("address replacement missed")
	}
}

func TestRuntimeSnapshotFeedsCheckin(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/rci/show/interface/":
			w.Write([]byte(`{"Bridge0":{"address":"192.0.2.1","mask":"255.255.255.0"}}`))
		case "/rci/show/running-config":
			w.Write([]byte(`{"message":["ip http port 8080"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	mgr := NewManager(components.PlatformContext{OpkgTun: ndms.NewOpkgTunManager(ndms.NewClient(ndms.ClientOptions{BaseURL: srv.URL + "/rci"}), nil)}, &Store{}, "")
	lan, err := mgr.refreshLAN(t.Context())
	if err != nil || len(lan) != 1 || mgr.refreshHTTPPort(t.Context()) != 8080 {
		t.Fatal(lan, err)
	}
	lan[0].CIDR = "modified"
	for range 4 {
		cached := mgr.cachedLAN(t.Context())
		if len(cached) != 1 || cached[0].CIDR != "192.0.2.0/24" || mgr.cachedNDMSHTTPPort(t.Context()) != 8080 {
			t.Fatal(cached)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("RCI calls %d", calls.Load())
	}
	if _, err = mgr.refreshLAN(t.Context()); err != nil || calls.Load() != 3 {
		t.Fatal("reapply must read current state")
	}
}

func TestSpokeTimerAvoidsConfigCopies(t *testing.T) {
	store := &Store{cfg: Config{Role: RoleSpoke, Spoke: &SpokeConfig{RemotePeers: make([]RemotePeerInfo, 20), PrevPort: 1234}}}
	if pending, previous := store.spokeTransportState(); pending || !previous {
		t.Fatal(pending, previous)
	}
	if got := testing.AllocsPerRun(100, func() { store.spokeTransportState() }); got != 0 {
		t.Fatalf("timer allocated %v", got)
	}
}
