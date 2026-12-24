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

	// Сначала добавим обычный узел с подсетью 192.168.2.0/24.
	spoke, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:              "Дача",
		Kind:              NodeKindManualRouter,
		Profile:           ProfileBidirectional,
		AllowSpokeToSpoke: true,
		ApprovedSubnets:   []string{"192.168.2.0/24"},
	})
	if err != nil {
		t.Fatalf("AddNode manual_router: %v", err)
	}
	if !spoke.IsManualRouter() || len(spoke.ApprovedSubnets) != 1 {
		t.Fatalf("unexpected manual_router node: %+v", spoke)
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

	wgCfg, err := mgr.BuildNodeWGConfig(dev.ID, "")
	if err != nil {
		t.Fatalf("BuildNodeWGConfig(device): %v", err)
	}
	if !wgCfg.ASCEnabled || !wgCfg.HasPrivateKey {
		t.Fatalf("expected ASCEnabled and HasPrivateKey, got %+v", wgCfg)
	}
	if !strings.HasPrefix(wgCfg.QRCodeDataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG QR data URL")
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
	if wgCfg.KeeneticCLI != "" {
		t.Errorf("device should not have KeeneticCLI, got %q", wgCfg.KeeneticCLI)
	}

	// Проверяем конфиг и CLI для ручного роутера без Entware.
	rCfg, err := mgr.BuildNodeWGConfig(spoke.ID, "Wireguard2")
	if err != nil {
		t.Fatalf("BuildNodeWGConfig(manual_router): %v", err)
	}
	for _, want := range []string{
		"interface Wireguard2",
		"security-level private",
		"wireguard asc 4 40 70 20 30 111 222 333 444",
		"ip route 192.168.1.0 255.255.255.0 Wireguard2 auto",
		"system configuration save",
	} {
		if !strings.Contains(rCfg.KeeneticCLI, want) {
			t.Errorf("KeeneticCLI missing %q:\n%s", want, rCfg.KeeneticCLI)
		}
	}
	if !strings.Contains(rCfg.KeeneticCLIFull, "wireguard peer ") {
		t.Errorf("KeeneticCLIFull missing peer block:\n%s", rCfg.KeeneticCLIFull)
	}

	// Проверяем правила фаервола Хаба.
	fw := buildHubFirewallRule(mgr.store.Get().Hub, "wg", "nwg0", 51820, nil, 0, TransportNDMSWG)
	if len(fw.ClientPeers) != 1 {
		t.Fatalf("want 1 ClientPeer, got %d", len(fw.ClientPeers))
	}
	cp := fw.ClientPeers[0]
	if cp.TunnelIP != dev.TunnelIP || !cp.AllowHubLAN || !cp.AllowNodes || cp.AllowInternet {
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

func TestDeviceInternetScopeAndCustomPubKey(t *testing.T) {
	mgr := setupTestHubManager(t, false)
	ctx := context.Background()

	_, customPub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	dev, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:        "Laptop",
		Kind:        NodeKindDevice,
		ClientScope: ClientScopeInternet,
		WGPublicKey: customPub,
	})
	if err != nil {
		t.Fatalf("AddNode custom pubkey: %v", err)
	}
	if dev.WGPrivateKey != "" || dev.WGPublicKey != customPub {
		t.Fatalf("expected empty private key and matching custom pubkey")
	}

	wgCfg, err := mgr.BuildNodeWGConfig(dev.ID, "")
	if err != nil {
		t.Fatalf("BuildNodeWGConfig: %v", err)
	}
	if wgCfg.HasPrivateKey || wgCfg.QRCodeDataURL != "" {
		t.Fatalf("custom pubkey device should not have QR or HasPrivateKey")
	}
	if !strings.Contains(wgCfg.Config, "AllowedIPs = 0.0.0.0/0") {
		t.Errorf("internet scope must set AllowedIPs = 0.0.0.0/0:\n%s", wgCfg.Config)
	}
	if !strings.Contains(wgCfg.Config, "DNS = 10.100.0.1") {
		t.Errorf("internet scope must default DNS to Hub tunnel IP 10.100.0.1:\n%s", wgCfg.Config)
	}
	if wgCfg.PortalURL != "http://10.100.0.1:9000/portal" || wgCfg.PortalHostURL != "http://hub.lan:9000/portal" {
		t.Errorf("unexpected portal URLs: %q / %q", wgCfg.PortalURL, wgCfg.PortalHostURL)
	}
	if !strings.HasPrefix(wgCfg.PortalQRCodeDataURL, "data:image/png;base64,") {
		t.Errorf("expected portal QR data URL")
	}
}

func TestPortalViewAccessAndScoping(t *testing.T) {
	mgr := setupTestHubManager(t, false)
	ctx := context.Background()

	_, _, err := mgr.AddNode(ctx, AddNodeRequest{
		Name:            "Дача",
		Kind:            NodeKindManualRouter,
		Profile:         ProfileBidirectional,
		ApprovedSubnets: []string{"192.168.2.0/24"},
	})
	if err != nil {
		t.Fatal(err)
	}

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

	// Неизвестный IP без админ-сессии получает 403.
	if _, code, _ := mgr.GetPortalView(ctx, "192.168.1.50:54321", false); code != 403 {
		t.Fatalf("expected 403 for unknown IP, got %d", code)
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
