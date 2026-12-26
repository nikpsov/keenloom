package hub

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func setupTestHubManager(t *testing.T, withASC bool) *Manager {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatalf("GenerateWGKeyPair: %v", err)
	}
	ascEn := withASC
	var asc *ndms.WireGuardASC
	if withASC {
		asc = &ndms.WireGuardASC{Jc: 4, Jmin: 40, Jmax: 70, S1: 20, S2: 30, H1: 111, H2: 222, H3: 333, H4: 444}
	}
	cfg := Config{
		Role: RoleHub,
		Hub: &HubConfig{
			Name:              "Дом",
			ExternalHost:      "hub.example.org",
			PortalHost:        DefaultPortalHost,
			HubSubnet:         "10.100.0.1/24",
			ControlPort:       9443,
			LocalSubnets:      []string{"192.168.1.0/24"},
			AllowSpokeToSpoke: true,
			WG: &HubWGConfig{
				Enabled:     true,
				NDMSIface:   "Wireguard0",
				KernelIface: "nwg0",
				ListenPort:  51820,
				PrivateKey:  priv,
				PublicKey:   pub,
				ASCEnabled:  &ascEn,
				ASC:         asc,
			},
		},
	}
	if err := store.Save(cfg); err != nil {
		t.Fatalf("store.Save: %v", err)
	}
	return NewManager(components.PlatformContext{}, store, dir)
}

func TestDeviceWGConfigAndFirewall(t *testing.T) {
	mgr := setupTestHubManager(t, true)
	ctx := context.Background()

	// Добавляем обычный узел Keenloom с подсетью 192.168.2.0/24.
	spoke, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:              "Дача",
		Kind:              NodeKindKeenloom,
		Profile:           ProfileBidirectional,
		AllowSpokeToSpoke: true,
	})
	if err != nil {
		t.Fatalf("AddNode spoke: %v", err)
	}
	if _, err := mgr.UpdateNode(ctx, spoke.ID, UpdateNodeRequest{
		ApprovedSubnets: []string{"192.168.2.0/24"},
		HasApproved:     true,
	}); err != nil {
		t.Fatalf("UpdateNode spoke subnets: %v", err)
	}

	// Добавляем телефон с доступом ко всей сети Хаба.
	dev, invite, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:        "iPhone",
		Kind:        NodeKindDevice,
		ClientScope: ClientScopeAllHub,
		ClientDNS:   "192.168.1.1",
	})
	if err != nil {
		t.Fatalf("AddNode device: %v", err)
	}
	if invite != "" {
		t.Fatalf("device must not produce klhub:// invite, got %q", invite)
	}
	if !dev.IsDevice() || dev.EffectiveClientScope() != ClientScopeAllHub {
		t.Fatalf("unexpected device: %+v", dev)
	}

	wgCfg, err := mgr.BuildNodeWGConfig(dev.ID)
	if err != nil {
		t.Fatalf("BuildNodeWGConfig(device): %v", err)
	}
	if !wgCfg.ASCEnabled || !wgCfg.HasPrivateKey {
		t.Fatalf("expected ASCEnabled and HasPrivateKey, got %+v", wgCfg)
	}
	if !strings.HasPrefix(wgCfg.QRCodeDataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG QR data URL")
	}
	if wgCfg.PortalURL != "http://10.100.0.254" || wgCfg.PortalHostURL != "http://hub.keenloom.net" {
		t.Fatalf("unexpected portal URLs: %q / %q", wgCfg.PortalURL, wgCfg.PortalHostURL)
	}
	for _, want := range []string{
		"Address = " + dev.TunnelIP + "/32",
		"DNS = 192.168.1.1",
		"Jc = 4",
		"H4 = 444",
		"Endpoint = hub.example.org:51820",
		"10.100.0.0/24",
		"192.168.1.0/24",
		"10.100.1.0/24",
		"192.168.2.0/24",
	} {
		if !strings.Contains(wgCfg.Config, want) {
			t.Errorf("device .conf missing %q:\n%s", want, wgCfg.Config)
		}
	}

	// Проверяем правила фаервола Хаба.
	fw := buildHubFirewallRule(mgr.store.Get().Hub, "wg", "nwg0", 51820, nil, 0, TransportNDMSWG)
	if len(fw.ClientPeers) != 1 {
		t.Fatalf("want 1 ClientPeer, got %d", len(fw.ClientPeers))
	}
	cp := fw.ClientPeers[0]
	if cp.TunnelIP != dev.TunnelIP || !cp.AllowHubLAN || !cp.AllowNodes || cp.AllowInternet || cp.InternetOnly {
		t.Fatalf("unexpected ClientPeer: %+v", cp)
	}
	if len(cp.RemoteSubnets) != 1 || cp.RemoteSubnets[0] != "192.168.2.0/24" {
		t.Fatalf("unexpected ClientPeer RemoteSubnets: %+v", cp.RemoteSubnets)
	}

	// Перевыпуск ключа должен менять публичный ключ.
	oldPub := dev.WGPublicKey
	rotated, err := mgr.RotateNodeKey(ctx, dev.ID)
	if err != nil {
		t.Fatalf("RotateNodeKey: %v", err)
	}
	if rotated.WGPublicKey == "" || rotated.WGPublicKey == oldPub {
		t.Fatalf("expected new public key after rotation")
	}
}

func TestDeviceInternetOnlyAndCustomPubKey(t *testing.T) {
	mgr := setupTestHubManager(t, false)
	ctx := context.Background()

	_, customPub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:        "GuestPhone",
		Kind:        NodeKindDevice,
		ClientScope: ClientScopeInternetOnly,
		WGPublicKey: customPub,
	})
	if err != nil {
		t.Fatalf("AddNode custom pubkey: %v", err)
	}
	if dev.AllowPortalAccess() {
		t.Fatalf("internet_only device must NOT have portal access")
	}

	wgCfg, err := mgr.BuildNodeWGConfig(dev.ID)
	if err != nil {
		t.Fatalf("BuildNodeWGConfig: %v", err)
	}
	if wgCfg.HasPrivateKey || wgCfg.QRCodeDataURL != "" || wgCfg.PortalURL != "" {
		t.Fatalf("internet_only custom pubkey device must not have QR or PortalURL: %+v", wgCfg)
	}
	if !strings.Contains(wgCfg.Config, "AllowedIPs = 0.0.0.0/0") {
		t.Errorf("internet_only scope must set AllowedIPs = 0.0.0.0/0:\n%s", wgCfg.Config)
	}

	fw := buildHubFirewallRule(mgr.store.Get().Hub, "wg", "nwg0", 51820, nil, 0, TransportNDMSWG)
	if len(fw.ClientPeers) != 1 || !fw.ClientPeers[0].InternetOnly || fw.ClientPeers[0].AllowHubLAN || fw.ClientPeers[0].AllowNodes {
		t.Fatalf("unexpected internet_only firewall peer: %+v", fw.ClientPeers)
	}
}

func TestPortalViewAccessAndScoping(t *testing.T) {
	mgr := setupTestHubManager(t, false)
	ctx := context.Background()

	spoke, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:    "Дача",
		Kind:    NodeKindKeenloom,
		Profile: ProfileBidirectional,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = mgr.UpdateNode(ctx, spoke.ID, UpdateNodeRequest{
		ApprovedSubnets: []string{"192.168.2.0/24"},
		HasApproved:     true,
	})

	devLAN, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:        "Планшет",
		Kind:        NodeKindDevice,
		ClientScope: ClientScopeHubLAN,
	})
	if err != nil {
		t.Fatal(err)
	}
	noAdmin := false
	devAll, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:             "Телефон",
		Kind:             NodeKindDevice,
		ClientScope:      ClientScopeAllHub,
		PortalAdminLinks: &noAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	devGuest, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:        "Гость",
		Kind:        NodeKindDevice,
		ClientScope: ClientScopeInternetOnly,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Неизвестный IP и гостевое устройство internet_only получают 403.
	if _, code, _ := mgr.GetPortalView(ctx, "192.168.1.50:54321", false); code != 403 {
		t.Fatalf("expected 403 for unknown IP, got %d", code)
	}
	if _, code, _ := mgr.GetPortalView(ctx, devGuest.TunnelIP+":54321", false); code != 403 {
		t.Fatalf("expected 403 for internet_only device, got %d", code)
	}

	// Устройство с ClientScopeHubLAN видит только Хаб (без узлов).
	viewLAN, code, errMsg := mgr.GetPortalView(ctx, devLAN.TunnelIP+":44321", false)
	if code != 200 || viewLAN == nil {
		t.Fatalf("expected 200 for devLAN, got %d (%s)", code, errMsg)
	}
	if viewLAN.ViewerName != "Планшет" || len(viewLAN.Nodes) != 0 || !viewLAN.ShowAdminLinks {
		t.Fatalf("unexpected viewLAN: %+v", viewLAN)
	}

	// Устройство с ClientScopeAllHub и PortalAdminLinks=false видит роутер «Дача», но без других устройств и без admin links.
	viewAll, code, errMsg := mgr.GetPortalView(ctx, devAll.TunnelIP+":51000", false)
	if code != 200 || viewAll == nil {
		t.Fatalf("expected 200 for devAll, got %d (%s)", code, errMsg)
	}
	if viewAll.ShowAdminLinks || len(viewAll.Nodes) != 1 || viewAll.Nodes[0].Name != "Дача" {
		t.Fatalf("unexpected viewAll: %+v", viewAll)
	}

	// Администратор получает доступ с любого IP.
	viewAdmin, code, _ := mgr.GetPortalView(ctx, "192.168.1.50:54321", true)
	if code != 200 || viewAdmin == nil || !viewAdmin.ShowAdminLinks || len(viewAdmin.Nodes) != 1 {
		t.Fatalf("unexpected viewAdmin: %+v", viewAdmin)
	}
}

func TestDerivePortalIP(t *testing.T) {
	cases := []struct {
		subnet string
		want   string
	}{
		{"10.100.0.1/24", "10.100.0.254"},
		{"10.200.5.1/24", "10.200.5.254"},
		{"10.100.0.1/25", "10.100.0.126"},
		{"10.100.0.129/26", "10.100.0.190"},
		{"10.100.0.1/16", "10.100.255.254"},
		{"10.100.0.1", "10.100.0.254"},
		{"", "10.100.0.254"},
	}
	for _, tc := range cases {
		if got := DerivePortalIP(tc.subnet); got != tc.want {
			t.Errorf("DerivePortalIP(%q) = %q, want %q", tc.subnet, got, tc.want)
		}
	}
}
