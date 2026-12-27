package ndms

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeAndOverlapCIDR(t *testing.T) {
	canon, netIP, mask, err := NormalizeNetworkCIDR("192.168.9.1/24")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if canon != "192.168.9.0/24" || netIP != "192.168.9.0" || mask != "255.255.255.0" {
		t.Fatalf("got %s %s %s", canon, netIP, mask)
	}
	if !CIDRsOverlap("192.168.1.0/24", "192.168.1.128/25") {
		t.Fatal("expected overlap")
	}
	if CIDRsOverlap("192.168.9.0/24", "192.168.10.0/24") {
		t.Fatal("expected no overlap")
	}
	if !IsDangerousRouteCIDR("0.0.0.0/0") || !IsDangerousRouteCIDR("10.0.0.0/4") {
		t.Fatal("expected dangerous CIDRs to be rejected")
	}
	if IsDangerousRouteCIDR("192.168.9.0/24") {
		t.Fatal("192.168.9.0/24 should be safe")
	}
}

func TestSyncRoutesAndWireGuardRCI(t *testing.T) {
	var parsedCmds []string
	var createdWG bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/rci/show/interface") {
			resp := map[string]any{
				"Bridge0": map[string]any{"address": "192.168.10.1", "mask": "255.255.255.0"},
			}
			if createdWG {
				resp["Wireguard5"] = map[string]any{
					"type":           "Wireguard",
					"interface-name": "nwg5",
					"wireguard": map[string]any{
						"peer": []any{
							map[string]any{
								"public-key":     "PUBKEY1",
								"remote":         "1.2.3.4:51820",
								"last-handshake": 12,
								"rxbytes":        1024,
								"txbytes":        2048,
								"online":         true,
							},
						},
					},
				}
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if p, ok := body["parse"].(string); ok {
				parsedCmds = append(parsedCmds, p)
			}
			if ifaces, ok := body["interface"].(map[string]any); ok {
				if _, exists := ifaces["Wireguard5"]; exists {
					createdWG = true
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": []any{map[string]any{"status": "message"}}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
	mgr := NewOpkgTunManager(client, nil)
	ctx := context.Background()

	name, err := mgr.AllocateFreeWireGuard(ctx, nil)
	if err != nil || name != "Wireguard5" {
		t.Fatalf("AllocateFreeWireGuard = %q, %v", name, err)
	}

	err = mgr.EnsureWireGuardUp(ctx, WireGuardSpec{
		Name:        name,
		Description: "kl-hub // Дом",
		PrivateKey:  "PRIVKEY",
		ListenPort:  51820,
		IP:          "10.188.0.1",
		Mask:        "255.255.255.0",
		ASC:         &WireGuardASC{Jc: 4, Jmin: 40, Jmax: 70, S1: 15, S2: 20, H1: 1, H2: 2, H3: 3, H4: 4},
		Peers: []WireGuardPeerSpec{
			{PublicKey: "PUBKEY1", Description: "Дача", AllowedIPs: []string{"10.188.0.2/32", "192.168.9.0/24"}, Keepalive: 25},
		},
	})
	if err != nil {
		t.Fatalf("EnsureWireGuardUp: %v", err)
	}

	if kn := mgr.ResolveKernelName(ctx, "Wireguard5"); kn != "nwg5" {
		t.Fatalf("ResolveKernelName = %q, want nwg5", kn)
	}

	stats, err := mgr.GetWireGuardStatus(ctx, "Wireguard5")
	if err != nil || len(stats) != 1 || !stats[0].Online || stats[0].RxBytes != 1024 {
		t.Fatalf("GetWireGuardStatus = %+v, %v", stats, err)
	}

	if err := mgr.SyncRoutes(ctx, "Wireguard5", []string{"192.168.9.0/24"}, []string{"192.168.8.0/24"}); err != nil {
		t.Fatalf("SyncRoutes: %v", err)
	}

	if err := mgr.SyncRoutes(ctx, "OpkgTun5", []string{"10.77.66.1/32"}, []string{"10.77.66.2/32"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(parsedCmds[len(parsedCmds)-2:], "\n"); got != "no ip route 10.77.66.2 OpkgTun5\nip route 10.77.66.1 OpkgTun5 auto" {
		t.Fatal(got)
	}
	joined := strings.Join(parsedCmds, "\n")
	if !strings.Contains(joined, "wireguard asc 4 40 70 15 20 1 2 3 4") {
		t.Fatalf("missing asc command in %s", joined)
	}
	if !strings.Contains(joined, "no ip route 192.168.8.0 255.255.255.0 Wireguard5") {
		t.Fatalf("missing remove route in %s", joined)
	}
	if !strings.Contains(joined, "ip route 192.168.9.0 255.255.255.0 Wireguard5 auto") {
		t.Fatalf("missing add route in %s", joined)
	}
}

func TestResolveKernelNameIgnoresNDMSInterfaceName(t *testing.T) {
	// Имитируем реальный KeeneticOS RCI, где interface-name == "Wireguard5" / "OpkgTun5" (NDMS-имя, а не Linux netdev).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Wireguard5": map[string]any{
				"type":           "Wireguard",
				"interface-name": "Wireguard5",
			},
			"OpkgTun5": map[string]any{
				"type":           "OpkgTun",
				"interface-name": "OpkgTun5",
			},
			"Wireguard7": map[string]any{
				"type":           "Wireguard",
				"system-name":    "nwg7",
				"interface-name": "Wireguard7",
			},
		})
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
	mgr := NewOpkgTunManager(client, nil)
	ctx := context.Background()

	if got := mgr.ResolveKernelName(ctx, "Wireguard5"); got != "nwg5" {
		t.Fatalf("ResolveKernelName(Wireguard5) = %q, want nwg5", got)
	}
	if got := mgr.ResolveKernelName(ctx, "OpkgTun5"); got != "opkgtun5" {
		t.Fatalf("ResolveKernelName(OpkgTun5) = %q, want opkgtun5", got)
	}
	if got := mgr.ResolveKernelName(ctx, "Wireguard7"); got != "nwg7" {
		t.Fatalf("ResolveKernelName(Wireguard7) = %q, want nwg7", got)
	}
}
