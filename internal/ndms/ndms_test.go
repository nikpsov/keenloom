package ndms

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseNDMCVersionAndComponentsXML(t *testing.T) {
	rawNDMC := "\x1b[Krelease: 5.02.A.11.0-1\nmodel: NC-1812\narch: aarch64\ncomponents: base,opkg,\nwireguard\nndm:\nrelease: 9.99.ignored\n"
	info := ParseNDMCVersion(rawNDMC)
	if info.Release != "5.02.A.11.0-1" || info.Major != 5 || info.Minor != 2 {
		t.Fatalf("unexpected version: %+v", info)
	}
	if info.NormalizedModel != "KN-1812" {
		t.Fatalf("expected normalized KN-1812, got %q", info.NormalizedModel)
	}
	if !info.SupportsOpkgTun || !info.SupportsRCIToken {
		t.Fatalf("expected OS 5.02 feature flags true: %+v", info)
	}
	if len(info.Components) != 3 {
		t.Fatalf("expected 3 merged components, got %v", info.Components)
	}

	xmlData := []byte(`<components model="KN-1713" version="4.03.C.0.0-1"><component><name>opkg</name></component></components>`)
	info4, err := ParseComponentsXML(xmlData)
	if err != nil {
		t.Fatalf("ParseComponentsXML: %v", err)
	}
	if info4.Major != 4 || info4.SupportsOpkgTun || info4.SupportsRCIToken {
		t.Fatalf("unexpected OS 4.x flags: %+v", info4)
	}
}

func TestRecursiveRCIErrorCheck(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"ok object", `{"status":"ok"}`, false},
		{"top-level error", `{"status":"error","message":"unable to find interface"}`, true},
		{"nested status array error", `[{"interface":{"OpkgTun0":{"status":[{"status":"error","message":"index 17 is too large"}]}}}]`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkRCIError([]byte(tc.raw))
			if (err != nil) != tc.wantErr {
				t.Fatalf("got err=%v wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestOpkgTunAllocateAndLifecycle(t *testing.T) {
	ifaces := map[string]map[string]any{
		"OpkgTun0": {"description": "awg-manager"},
		"OpkgTun1": {"description": "other-tool"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/rci/show/interface/":
			_ = json.NewEncoder(w).Encode(ifaces)
		case r.Method == http.MethodPost && r.URL.Path == "/rci/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if ifaceMap, ok := body["interface"].(map[string]any); ok {
				for name, cfg := range ifaceMap {
					m, _ := cfg.(map[string]any)
					if no, _ := m["no"].(bool); no {
						delete(ifaces, name)
					} else if cur, ok := ifaces[name]; ok {
						for k, v := range m {
							cur[k] = v
						}
					} else {
						ifaces[name] = m
					}
				}
			}
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rci := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
	mgr := NewOpkgTunManager(rci, func(k string) bool { return k == "opkgtun2" })

	free, err := mgr.AllocateFree(context.Background(), "mipsel-3.4", nil)
	if err != nil {
		t.Fatalf("AllocateFree: %v", err)
	}
	// Приоритет отдаётся диапазону 5..maxIdx, чтобы не пересекаться со сторонними скриптами на OpkgTun0..4.
	if free != "OpkgTun5" {
		t.Fatalf("expected OpkgTun5, got %s", free)
	}

	if err := mgr.EnsureCreated(context.Background(), free, "kl-tc // test"); err != nil {
		t.Fatalf("EnsureCreated: %v", err)
	}
	if _, ok := ifaces["OpkgTun5"]; !ok {
		t.Fatalf("expected OpkgTun5 created by EnsureCreated")
	}

	// Если 5..16 заняты, должен сработать fallback на первый свободный в 0..4 (OpkgTun3, т.к. 0,1 в NDMS и 2 held).
	reserved := map[string]bool{}
	for i := 5; i <= 16; i++ {
		reserved[fmt.Sprintf("OpkgTun%d", i)] = true
	}
	fallback, err := mgr.AllocateFree(context.Background(), "mipsel-3.4", reserved)
	if err != nil || fallback != "OpkgTun3" {
		t.Fatalf("expected fallback OpkgTun3, got %q (err=%v)", fallback, err)
	}

	err = mgr.EnsureUp(context.Background(), OpkgTunSpec{
		Name:        free,
		Description: "kl // test",
		IP:          "10.75.0.2",
		Mask:        "255.255.255.255",
		MTU:         1300,
		Public:      true,
		IPGlobal:    true,
		PermitAll:   true,
		Policies:    []string{"Policy0"},
	})
	if err != nil {
		t.Fatalf("EnsureUp: %v", err)
	}
	// Переключаем в скрытый режим (private + no ip global)
	if err := mgr.EnsureUp(context.Background(), OpkgTunSpec{
		Name:        free,
		Description: "kl // test",
		IP:          "10.75.0.2",
		Mask:        "255.255.255.255",
		MTU:         1300,
		Public:      false,
		IPGlobal:    false,
		PermitAll:   true,
	}); err != nil {
		t.Fatalf("EnsureUp hidden: %v", err)
	}

	if err := mgr.SetDown(context.Background(), "OpkgTun5"); err != nil {
		t.Fatalf("SetDown: %v", err)
	}
	if up, _ := ifaces["OpkgTun5"]["up"].(bool); up {
		t.Fatalf("expected OpkgTun5 up=false after SetDown, got %+v", ifaces["OpkgTun5"])
	}

	if err := mgr.SetHotspotPolicy(context.Background(), "OpkgTun5", "Policy1"); err != nil {
		t.Fatalf("SetHotspotPolicy: %v", err)
	}
	if err := mgr.ClearHotspotPolicy(context.Background(), "OpkgTun5"); err != nil {
		t.Fatalf("ClearHotspotPolicy: %v", err)
	}

	if err := mgr.SafeDelete(context.Background(), "OpkgTun5"); err != nil {
		t.Fatalf("SafeDelete: %v", err)
	}
	if _, ok := ifaces["OpkgTun5"]; ok {
		t.Fatalf("expected OpkgTun5 deleted")
	}
}

func TestSpoolReaderDrainAndRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ndm-hooks")
	line := "type=iflayerchanged&id=PPPoE0&system_name=ppp0&layer=ipv4&level=running&address=1.2.3.4&t=123.45\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	sr := NewSpoolReader(path)
	evs, err := sr.Drain()
	if err != nil || len(evs) != 1 {
		t.Fatalf("Drain: evs=%v err=%v", evs, err)
	}
	if evs[0].ID != "PPPoE0" || evs[0].Level != "running" {
		t.Fatalf("unexpected event: %+v", evs[0])
	}

	// Допишем > 256 KiB и проверим ротацию через rename.
	big := strings.Repeat(line, (spoolCap/len(line))+5)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(big)
	_ = f.Close()

	evs2, err := sr.Drain()
	if err != nil || len(evs2) < 1000 {
		t.Fatalf("Drain big: count=%d err=%v", len(evs2), err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("expected rotated spool file %s.1: %v", path, err)
	}
}

func TestGetKeenDNSFullDomain(t *testing.T) {
	cases := []struct {
		name     string
		ndnsJSON string
		rcLines  []string
		want     string
	}{
		{
			name:     "netcraze name + 2nd-level domain",
			ndnsJSON: `{"name":"myrouter","domain":"crazedns.ru"}`,
			want:     "myrouter.crazedns.ru",
		},
		{
			name:     "fqdn preferred over 2nd-level domain",
			ndnsJSON: `{"domain":"crazedns.ru","fqdn":"home.crazedns.ru","name":"home"}`,
			want:     "home.crazedns.ru",
		},
		{
			name:     "bare 2nd-level domain ignored, fallback to running-config",
			ndnsJSON: `{"domain":"crazedns.ru"}`,
			rcLines:  []string{"ndns name dacha", "ndns domain crazedns.ru"},
			want:     "dacha.crazedns.ru",
		},
		{
			name:     "running-config full domain in ndns domain",
			ndnsJSON: `{}`,
			rcLines:  []string{"ndns domain office.keenetic.pro"},
			want:     "office.keenetic.pro",
		},
		{
			name:     "bare 2nd-level domain alone returns empty",
			ndnsJSON: `{"domain":"crazedns.ru"}`,
			rcLines:  []string{"ndns domain crazedns.ru"},
			want:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rci/show/ndns":
					_, _ = w.Write([]byte(tc.ndnsJSON))
				case "/rci/show/running-config":
					_ = json.NewEncoder(w).Encode(map[string]any{"message": tc.rcLines})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			mgr := NewOpkgTunManager(NewClient(ClientOptions{BaseURL: srv.URL + "/rci"}), nil)
			if got := mgr.GetKeenDNS(context.Background()); got != tc.want {
				t.Fatalf("GetKeenDNS() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRCITokenRestart(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(fmt.Sprintf("required=%v", required), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if required && r.Header.Get(rciTokenHeader) != "saved" {
					w.Header().Set("X-Detail", "0x2312")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				fmt.Fprint(w, `{"release":"5.2.2"}`)
			}))
			defer srv.Close()
			opts := ClientOptions{BaseURL: srv.URL, TokenFile: filepath.Join(t.TempDir(), "rci.token")}
			minted := 0
			for range 3 {
				c := NewClient(opts)
				c.mintToken = func(context.Context) (string, error) { minted++; return "saved", nil }
				if _, err := c.do(context.Background(), http.MethodGet, "/show/version", nil); err != nil {
					t.Fatal(err)
				}
			}
			want := 0
			if required {
				want = 1
			}
			if minted != want {
				t.Fatalf("minted %d, want %d", minted, want)
			}
		})
	}
}

func TestLiveSpoolAndGate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events")
	if err := os.WriteFile(path, []byte("type=ifdestroyed&id=Wireguard5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewLiveSpoolReader(path)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("type=iflayerchanged&id=Wireguard5&layer=ipv4&level=running&t=42.01\n")
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.Drain()
	if err != nil || len(events) != 1 || events[0].Uptime != "42.01" {
		t.Fatal(events, err)
	}
	var gate IPv4Gate
	old := gate.Arm("Wireguard4")
	ready := gate.Arm("Wireguard5")
	gate.Observe([]Event{events[0], {ID: "Wireguard5", Type: "ifdestroyed"}, {ID: "Wireguard4", Type: "iflayerchanged", Layer: "ipv4", Level: "running"}, {ID: "Wireguard5", Type: "iflayerchanged", Layer: "ipv6", Level: "running"}})
	select {
	case <-old:
		t.Fatal("old waiter")
	case <-ready:
		t.Fatal("obsolete event")
	default:
	}
	gate.Observe(events)
	gate.Observe(events)
	select {
	case <-ready:
	default:
		t.Fatal("waiter did not wake up")
	}
}
