package hub

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestGenerateWGKeyPairAndInvite(t *testing.T) {
	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatalf("GenerateWGKeyPair: %v", err)
	}
	if len(priv) != 44 || len(pub) != 44 || priv == pub {
		t.Fatalf("unexpected wg keys: priv=%q pub=%q", priv, pub)
	}

	raw, err := EncodeInvite(InvitePayload{
		HubName:      "Дом",
		NodeName:     "Дача",
		Host:         "home.keenetic.pro",
		Transport:    TransportNDMSWG,
		Port:         51820,
		HubTunIP:     "10.188.0.1",
		NodeTunIP:    "10.188.0.2/32",
		CtrlPort:     9443,
		CtrlPin:      "pin123",
		NodeToken:    "tok123",
		HubSubnets:   []string{"192.168.10.0/24"},
		Profile:      ProfileBidirectional,
		WGPrivateKey: priv,
		WGHubPubKey:  pub,
	})
	if err != nil {
		t.Fatalf("EncodeInvite: %v", err)
	}
	dec, err := DecodeInvite(raw)
	if err != nil {
		t.Fatalf("DecodeInvite: %v", err)
	}
	if dec.HubName != "Дом" || dec.NodeTunIP != "10.188.0.2/32" || dec.Profile != ProfileBidirectional {
		t.Fatalf("decoded mismatch: %+v", dec)
	}
}

func TestHubCreateAddNodeAndCheckinEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Выберем свободный локальный TCP-порт для Control API.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctrlPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	mgr := NewManager(components.PlatformContext{}, store, filepath.Join(tmp, "state"))
	defer mgr.Stop(context.Background())

	ctx := context.Background()
	autoApprove := true
	if err := mgr.CreateHub(ctx, CreateHubRequest{
		Name:               "Дом",
		ExternalHost:       "home.keenetic.pro",
		HubSubnet:          "10.188.0.1/24",
		ControlPort:        ctrlPort,
		LocalSubnets:       []string{"192.168.10.0/24"},
		AutoApproveSubnets: &autoApprove,
		AllowSpokeToSpoke:  true,
		WGListenPort:       51820,
	}); err != nil {
		t.Fatalf("CreateHub: %v", err)
	}

	camera := NodeService{Name: "Камера", Port: 80, IP: "192.168.9.80"}
	node, invStr, err := mgr.AddNode(ctx, AddNodeRequest{
		Services:          []NodeService{camera},
		Name:              "Дача",
		Transport:         TransportNDMSWG,
		Profile:           ProfileBidirectional,
		AllowSpokeToSpoke: true,
	})
	if err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	if node.TunnelIP != "10.188.0.2" {
		t.Fatalf("expected TunnelIP 10.188.0.2, got %s", node.TunnelIP)
	}

	inv, err := DecodeInvite(invStr)
	if err != nil {
		t.Fatalf("DecodeInvite: %v", err)
	}

	// Отправляем реальный HTTPS check-in на 127.0.0.1:<ctrlPort> с проверкой SPKI pin!
	resp, err := SendCheckin(ctx, "127.0.0.1", ctrlPort, inv.CtrlPin, inv.NodeToken, CheckinRequest{
		Model:           "Keenetic Runner 4G",
		OSVersion:       "5.02.A.0",
		KeenloomVer:     "0.3.0",
		KeenloomPort:    9000,
		NDMSHTTPPort:    80,
		RemoteAdmin:     true,
		ReportedSubnets: []string{"192.168.9.0/24", "0.0.0.0/0", "192.168.10.0/24"},
	})
	if err != nil {
		t.Fatalf("SendCheckin: %v", err)
	}
	if !resp.OK {
		t.Fatalf("expected OK response")
	}
	// 0.0.0.0/0 и конфликтующая 192.168.10.0/24 должны быть отброшены, остаться только 192.168.9.0/24.
	if len(resp.ApprovedSubnets) != 1 || resp.ApprovedSubnets[0] != "192.168.9.0/24" {
		t.Fatalf("unexpected ApprovedSubnets: %v", resp.ApprovedSubnets)
	}

	// Проверяем отказ при неверном SPKI pin.
	if _, err := SendCheckin(ctx, "127.0.0.1", ctrlPort, "wrong-pin", inv.NodeToken, CheckinRequest{}); err == nil {
		t.Fatal("expected SPKI pin mismatch error")
	}

	// Проверяем режим ручного одобрения подсетей.
	manual := false
	if err := mgr.UpdateHub(ctx, UpdateHubRequest{AutoApproveSubnets: &manual}); err != nil {
		t.Fatalf("UpdateHub: %v", err)
	}
	resp2, err := SendCheckin(ctx, "127.0.0.1", ctrlPort, inv.CtrlPin, inv.NodeToken, CheckinRequest{
		ReportedSubnets: []string{"192.168.9.0/24", "192.168.25.0/24"},
	})
	if err != nil {
		t.Fatalf("SendCheckin 2: %v", err)
	}
	if len(resp2.PendingSubnets) != 1 || resp2.PendingSubnets[0] != "192.168.25.0/24" {
		t.Fatalf("expected 192.168.25.0/24 in pending, got %v", resp2.PendingSubnets)
	}
	updated, err := mgr.ApproveNodeSubnets(ctx, node.ID, true)
	if err != nil {
		t.Fatalf("ApproveNodeSubnets: %v", err)
	}
	if len(updated.ApprovedSubnets) != 2 || len(updated.PendingSubnets) != 0 {
		t.Fatalf("after approve: approved=%v pending=%v", updated.ApprovedSubnets, updated.PendingSubnets)
	}
	if got := mgr.GetStatus(ctx).Hub.Nodes[0].Services; len(got) != 1 || got[0] != camera {
		t.Fatalf("services after check-in: %v", got)
	}
	for _, invalid := range []NodeService{{Name: " ", Port: 80}, {Name: "Camera", Port: 65536}, {Name: "Camera", Port: 80, IP: "example.com"}} {
		if _, err := mgr.UpdateNode(ctx, node.ID, UpdateNodeRequest{Services: []NodeService{invalid}}); err == nil {
			t.Fatalf("accepted invalid service: %+v", invalid)
		}
	}
	preserved, err := mgr.UpdateNode(ctx, node.ID, UpdateNodeRequest{Name: &node.Name})
	if err != nil || len(preserved.Services) != 1 || preserved.Services[0] != camera {
		t.Fatalf("unrelated update: %v, %v", preserved.Services, err)
	}
	if _, err := mgr.UpdateNode(ctx, node.ID, UpdateNodeRequest{Services: []NodeService{}}); err != nil {
		t.Fatal(err)
	}
	if len(mgr.GetStatus(ctx).Hub.Nodes[0].Services) != 0 {
		t.Fatal("services were not cleared")
	}
}

func TestHubSpokeViaTunnelExit(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(components.PlatformContext{}, store, filepath.Join(tmp, "state"))
	defer mgr.Stop(context.Background())

	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	invStr, err := EncodeInvite(InvitePayload{
		HubName:      "Дом",
		NodeName:     "Дача",
		Host:         "home.keenetic.pro",
		HubLanIP:     "192.168.10.1",
		Transport:    TransportNDMSWG,
		Port:         51820,
		HubTunIP:     "10.188.0.1",
		NodeTunIP:    "10.188.0.2/32",
		CtrlPort:     9443,
		CtrlPin:      "pin",
		NodeToken:    "tok",
		HubSubnets:   []string{"192.168.10.0/24"},
		Profile:      ProfileBidirectional,
		WGPrivateKey: priv,
		WGHubPubKey:  pub,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := mgr.ConnectSpoke(ctx, ConnectSpokeRequest{
		Invite:           invStr,
		LocalSubnets:     []string{"192.168.9.0/24"},
		ViaExitIface:     "OpkgTun5",
		ViaExitName:      "VK TURN Дом",
		EndpointOverride: "10.77.66.1",
	}); err != nil {
		t.Fatalf("ConnectSpoke via tunnel: %v", err)
	}
	st := mgr.GetStatus(ctx)
	if st.Role != RoleSpoke || st.Spoke == nil {
		t.Fatalf("expected spoke status, got %+v", st)
	}
	if st.Spoke.ViaExitIface != "OpkgTun5" || st.Spoke.EndpointOverride != "10.77.66.1" {
		t.Fatalf("unexpected via tunnel fields: %+v", st.Spoke)
	}
}

func TestPrefixTranslatorRoundTripAndChecksum(t *testing.T) {
	tr, err := NewPrefixTranslator("192.168.1.0/24", "192.168.109.0/24")
	if err != nil {
		t.Fatalf("NewPrefixTranslator: %v", err)
	}

	// Собираем минимальный IPv4 + UDP пакет (20 + 8 байт): src=192.168.1.80 -> dst=192.168.10.20.
	pkt := make([]byte, 28)
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], 28)
	pkt[8] = 64
	pkt[9] = 17 // UDP
	copy(pkt[12:16], []byte{192, 168, 1, 80})
	copy(pkt[16:20], []byte{192, 168, 10, 20})
	binary.BigEndian.PutUint16(pkt[10:12], ipHeaderChecksum(pkt[:20]))
	// UDP header
	binary.BigEndian.PutUint16(pkt[20:22], 554)
	binary.BigEndian.PutUint16(pkt[22:24], 50000)
	binary.BigEndian.PutUint16(pkt[24:26], 8)
	binary.BigEndian.PutUint16(pkt[26:28], 0x1234)

	origIPSum := binary.BigEndian.Uint16(pkt[10:12])
	origUDPSum := binary.BigEndian.Uint16(pkt[26:28])

	if !tr.TranslateOutbound(pkt) {
		t.Fatal("expected outbound translation")
	}
	if got := net.IPv4(pkt[12], pkt[13], pkt[14], pkt[15]).String(); got != "192.168.109.80" {
		t.Fatalf("outbound src = %s, want 192.168.109.80", got)
	}
	if want := ipHeaderChecksum(pkt[:20]); binary.BigEndian.Uint16(pkt[10:12]) != want {
		t.Fatalf("IPv4 checksum mismatch after outbound: got 0x%x want 0x%x", binary.BigEndian.Uint16(pkt[10:12]), want)
	}

	// Обратный пакет: dst=192.168.109.80 -> должен стать 192.168.1.80.
	copy(pkt[16:20], pkt[12:16])
	copy(pkt[12:16], []byte{192, 168, 10, 20})
	binary.BigEndian.PutUint16(pkt[10:12], ipHeaderChecksum(pkt[:20]))
	if !tr.TranslateInbound(pkt) {
		t.Fatal("expected inbound translation")
	}
	if got := net.IPv4(pkt[16], pkt[17], pkt[18], pkt[19]).String(); got != "192.168.1.80" {
		t.Fatalf("inbound dst = %s, want 192.168.1.80", got)
	}
	if want := ipHeaderChecksum(pkt[:20]); binary.BigEndian.Uint16(pkt[10:12]) != want {
		t.Fatalf("IPv4 checksum mismatch after inbound")
	}
	_ = origIPSum
	_ = origUDPSum

	if got := DeriveNodeVirtualSubnet("10.100.0.2/32", nil); got != "10.100.2.0/24" {
		t.Fatalf("DeriveNodeVirtualSubnet = %s, want 10.100.2.0/24", got)
	}
	if sug := SuggestVirtualSubnet([]string{"10.100.2.0/24"}); sug != "10.100.3.0/24" {
		t.Fatalf("SuggestVirtualSubnet = %s, want 10.100.3.0/24", sug)
	}
}

func ipHeaderChecksum(hdr []byte) uint16 {
	var sum uint32
	for i := 0; i < len(hdr); i += 2 {
		if i == 10 {
			continue
		}
		sum += uint32(binary.BigEndian.Uint16(hdr[i : i+2]))
	}
	for (sum >> 16) != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func TestHubNodeReverseProxy(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied:" + r.URL.Path))
	}))
	defer backend.Close()
	u, _ := url.Parse(backend.URL)
	host, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)

	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Save(Config{
		Role: RoleHub,
		Hub: &HubConfig{
			Name: "Дом",
			Nodes: []HubNode{
				{
					ID:       "n-1",
					Name:     "Дача",
					Enabled:  true,
					TunnelIP: host,
					Meta:     &NodeMeta{KeenloomPort: port, RemoteAdmin: true},
				},
			},
		},
	})

	mgr := NewManager(components.PlatformContext{}, store, filepath.Join(tmp, "state"))
	h := newAPIHandlers(mgr)

	mux := http.NewServeMux()
	mux.HandleFunc("/nodes/{id}/proxy/{target}/{rest...}", h.ProxyNode)

	req := httptest.NewRequest(http.MethodGet, "/nodes/n-1/proxy/keenloom/api/status", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "proxied:/api/status" {
		t.Fatalf("unexpected proxy response: code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestGenerateDefaultASC(t *testing.T) {
	a := generateDefaultASC()
	if !a.IsSet() {
		t.Fatal("expected ASC to be set")
	}
	if a.Jc < 3 || a.Jc > 6 || a.Jmin >= a.Jmax || a.S1+56 == a.S2 {
		t.Fatalf("invalid ASC bounds: %+v", a)
	}
	seen := map[int]bool{a.H1: true, a.H2: true, a.H3: true, a.H4: true}
	if len(seen) != 4 {
		t.Fatalf("expected 4 unique H1..H4 values, got %+v", a)
	}
}

func TestHubASCPreservedOnToggleAndStagedMigration(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(components.PlatformContext{}, store, filepath.Join(dir, "state"))
	defer mgr.Stop(context.Background())

	ctx := context.Background()
	ctrlPort := pickFreeTCPPort(19600)
	if err := mgr.CreateHub(ctx, CreateHubRequest{
		Name:         "Home",
		ExternalHost: "home.keenetic.link",
		HubSubnet:    "10.188.0.1/24",
		ControlPort:  ctrlPort,
		WGListenPort: 51820,
		EnableASC:    true,
	}); err != nil {
		t.Fatalf("CreateHub: %v", err)
	}

	node, inv1Raw, err := mgr.AddNode(ctx, AddNodeRequest{Name: "Office"})
	if err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	inv1, err := DecodeInvite(inv1Raw)
	if err != nil || !inv1.ASC.IsSet() {
		t.Fatalf("expected ASC in initial invite, got %+v err=%v", inv1, err)
	}

	// 1. Выключаем AWG -> ссылка без ASC, но параметры ASC сохраняются в конфиге.
	f := false
	if err := mgr.UpdateHub(ctx, UpdateHubRequest{EnableASC: &f}); err != nil {
		t.Fatalf("UpdateHub disable ASC: %v", err)
	}
	inv2Raw, _ := mgr.NodeInvite(node.ID)
	inv2, _ := DecodeInvite(inv2Raw)
	if inv2.ASC.IsSet() {
		t.Fatal("expected ASC to be nil when disabled")
	}

	// 2. Повторно включаем AWG -> возвращаются ТЕ ЖЕ самые параметры ASC.
	tr := true
	if err := mgr.UpdateHub(ctx, UpdateHubRequest{EnableASC: &tr}); err != nil {
		t.Fatalf("UpdateHub re-enable ASC: %v", err)
	}
	inv3Raw, _ := mgr.NodeInvite(node.ID)
	inv3, _ := DecodeInvite(inv3Raw)
	if !inv3.ASC.IsSet() || *inv3.ASC != *inv1.ASC {
		t.Fatalf("expected preserved ASC %+v, got %+v", inv1.ASC, inv3.ASC)
	}

	// 3. Двухфазная миграция: отключаем AWG + меняем порт в режиме StageTransport.
	newPort := 51830
	if err := mgr.UpdateHub(ctx, UpdateHubRequest{
		WGListenPort:   &newPort,
		EnableASC:      &f,
		StageTransport: true,
	}); err != nil {
		t.Fatalf("UpdateHub stage: %v", err)
	}
	st := mgr.GetStatus(ctx)
	if st.Hub.WGListenPort != 51820 || !st.Hub.WGASCEnabled {
		t.Fatalf("staged update must not change active transport yet: port=%d asc=%v", st.Hub.WGListenPort, st.Hub.WGASCEnabled)
	}
	if st.Hub.PendingTransport == nil || st.Hub.PendingTransport.ListenPort != 51830 || st.Hub.PendingTransport.ASCEnabled {
		t.Fatalf("unexpected pendingTransport: %+v", st.Hub.PendingTransport)
	}
	if st.Hub.Nodes[0].TransportReady {
		t.Fatal("node should not be TransportReady before check-in ack")
	}

	// Узел делает check-in -> получает PendingTransport.
	resp, err := SendCheckin(ctx, "127.0.0.1", ctrlPort, inv1.CtrlPin, inv1.NodeToken, CheckinRequest{Model: "KN-1811"})
	if err != nil {
		t.Fatalf("SendCheckin 1: %v", err)
	}
	if resp.PendingTransport == nil || resp.PendingTransport.Version != st.Hub.PendingTransport.Version {
		t.Fatalf("expected PendingTransport in CheckinResponse, got %+v", resp.PendingTransport)
	}

	// Узел отправляет подтверждение с SyncedTransportVer -> Хаб помечает узел готовым.
	if _, err := SendCheckin(ctx, "127.0.0.1", ctrlPort, inv1.CtrlPin, inv1.NodeToken, CheckinRequest{
		Model:              "KN-1811",
		SyncedTransportVer: resp.PendingTransport.Version,
	}); err != nil {
		t.Fatalf("SendCheckin ack: %v", err)
	}
	st = mgr.GetStatus(ctx)
	if !st.Hub.Nodes[0].TransportReady {
		t.Fatal("expected node TransportReady=true after ack")
	}

	// Применяем подготовленный переход на Хабе.
	if err := mgr.ApplyPendingTransport(ctx); err != nil {
		t.Fatalf("ApplyPendingTransport: %v", err)
	}
	st = mgr.GetStatus(ctx)
	if st.Hub.WGListenPort != 51830 || st.Hub.WGASCEnabled || st.Hub.PendingTransport != nil {
		t.Fatalf("unexpected hub status after apply: port=%d asc=%v pending=%+v", st.Hub.WGListenPort, st.Hub.WGASCEnabled, st.Hub.PendingTransport)
	}
}

func TestSpokeInPlaceInviteUpdateAndPendingRollback(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(components.PlatformContext{}, store, filepath.Join(dir, "state"))
	defer mgr.Stop(context.Background())

	ctx := context.Background()
	priv, pub, _ := GenerateWGKeyPair()
	inv1, _ := EncodeInvite(InvitePayload{
		HubName:      "Home",
		NodeName:     "Dacha",
		Host:         "home.keenetic.link",
		Transport:    TransportNDMSWG,
		Port:         51820,
		HubTunIP:     "10.188.0.1",
		NodeTunIP:    "10.188.0.2/32",
		CtrlPort:     9443,
		CtrlPin:      "pin1",
		NodeToken:    "tok1",
		Profile:      ProfileBidirectional,
		WGPrivateKey: priv,
		WGHubPubKey:  pub,
	})
	allowAdmin := true
	if err := mgr.ConnectSpoke(ctx, ConnectSpokeRequest{
		Invite:           inv1,
		LocalSubnets:     []string{"192.168.50.0/24"},
		AllowRemoteAdmin: &allowAdmin,
		VirtualSubnet:    "10.188.2.0/24",
		ViaExitIface:     "OpkgTun5",
		ViaExitName:      "VK-Exit",
		EndpointOverride: "192.168.10.1",
	}); err != nil {
		t.Fatalf("ConnectSpoke: %v", err)
	}

	// 1. Авто-переключение на PendingTransport и откат.
	asc := generateDefaultASC()
	cfg := store.Get()
	cfg.Spoke.PendingTransport = &PendingTransport{
		Version:    "v1",
		ListenPort: 51899,
		ASCEnabled: true,
		ASC:        asc,
	}
	_ = store.Save(cfg)

	if !mgr.switchSpokeToPendingTransport(ctx) {
		t.Fatal("expected switchSpokeToPendingTransport to return true")
	}
	sp := store.Get().Spoke
	if sp.Port != 51899 || !sp.ASC.IsSet() || sp.PrevPort != 51820 {
		t.Fatalf("unexpected spoke state after switch: port=%d asc=%v prevPort=%d", sp.Port, sp.ASC.IsSet(), sp.PrevPort)
	}
	if !mgr.rollbackSpokeTransport(ctx) {
		t.Fatal("expected rollbackSpokeTransport to return true")
	}
	sp = store.Get().Spoke
	if sp.Port != 51820 || sp.ASC.IsSet() || sp.PrevPort != 0 || sp.PendingTransport == nil {
		t.Fatalf("unexpected spoke state after rollback: port=%d asc=%v prevPort=%d pending=%v", sp.Port, sp.ASC.IsSet(), sp.PrevPort, sp.PendingTransport != nil)
	}

	// 2. Обновление ссылки in-place сохраняет локальные настройки узла.
	inv2, _ := EncodeInvite(InvitePayload{
		HubName:      "Home",
		NodeName:     "Dacha",
		Host:         "new.keenetic.link",
		Transport:    TransportNDMSWG,
		Port:         51900,
		HubTunIP:     "10.188.0.1",
		NodeTunIP:    "10.188.0.2/32",
		CtrlPort:     9443,
		CtrlPin:      "pin1",
		NodeToken:    "tok1",
		Profile:      ProfileBidirectional,
		WGPrivateKey: priv,
		WGHubPubKey:  pub,
		ASC:          asc,
	})
	if err := mgr.UpdateSpoke(ctx, UpdateSpokeRequest{Invite: inv2}); err != nil {
		t.Fatalf("UpdateSpoke invite: %v", err)
	}
	sp = store.Get().Spoke
	if sp.HubHost != "new.keenetic.link" || sp.Port != 51900 || !sp.ASC.IsSet() || sp.PendingTransport != nil {
		t.Fatalf("expected updated transport fields: host=%s port=%d asc=%v", sp.HubHost, sp.Port, sp.ASC.IsSet())
	}
	if sp.ViaExitIface != "OpkgTun5" || sp.EndpointOverride != "192.168.10.1" || sp.VirtualSubnet != "10.188.2.0/24" || !sp.AllowRemoteAdmin || len(sp.LocalSubnets) != 1 {
		t.Fatalf("expected local spoke settings to be preserved, got %+v", sp)
	}
}

func TestSpokeViaTunnelModesAndValidation(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	exits := exitreg.NewRegistry(nil)
	exits.Upsert(exitreg.ExitDescriptor{
		InstanceID:  "qwdtt-c1",
		Name:        "VK TURN Дом",
		Engine:      "qwdtt",
		Kind:        "tun",
		KernelIface: "opkgtun5",
		NDMSIface:   "OpkgTun5",
		LocalAddr:   "10.77.66.3/32",
		GatewayIP:   "10.77.66.1",
		RemoteHost:  "109.106.138.237",
		MTU:         1300,
		State:       "up",
	})
	mgr := NewManager(components.PlatformContext{Exits: exits}, store, filepath.Join(dir, "state"))
	defer mgr.Stop(context.Background())
	// Имитируем кэш локальной подсети роутера 192.168.1.0/24 (совпадает с HubLanIP).
	mgr.cachedLANSubnets = []ndms.IfaceSubnet{{Name: "Bridge0", CIDR: "192.168.1.0/24"}}
	mgr.cachedLANAt = time.Now()

	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	inv, err := EncodeInvite(InvitePayload{
		HubName:      "Дом",
		NodeName:     "Дача",
		Host:         "hub.example.com",
		HubLanIP:     "192.168.1.1",
		Transport:    TransportNDMSWG,
		Port:         51823,
		HubTunIP:     "10.100.0.1",
		NodeTunIP:    "10.100.0.3/32",
		CtrlPort:     9443,
		CtrlPin:      "pin",
		NodeToken:    "tok",
		HubSubnets:   []string{"192.168.1.0/24"},
		Profile:      ProfileHubToSpoke,
		WGPrivateKey: priv,
		WGHubPubKey:  pub,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	// 1. Режим gateway автоматически берёт шлюз 10.77.66.1 из exitreg (и НЕ подставляет 192.168.1.1).
	if err := mgr.ConnectSpoke(ctx, ConnectSpokeRequest{
		Invite:       inv,
		ViaExitIface: "OpkgTun5",
		ViaExitName:  "VK TURN Дом",
		ViaMode:      ViaModeGateway,
	}); err != nil {
		t.Fatalf("ConnectSpoke gateway: %v", err)
	}
	st := mgr.GetStatus(ctx)
	if st.Spoke == nil || st.Spoke.ViaMode != ViaModeGateway || st.Spoke.EndpointOverride != "10.77.66.1" || st.Spoke.EffectiveEndpoint != "10.77.66.1:51823" {
		t.Fatalf("unexpected gateway spoke status: %+v", st.Spoke)
	}

	// 2. Переключение в режим transit (через VPS) очищает EndpointOverride и ведёт на внешний HubHost.
	transit := ViaModeTransit
	if err := mgr.UpdateSpoke(ctx, UpdateSpokeRequest{ViaMode: &transit}); err != nil {
		t.Fatalf("UpdateSpoke transit: %v", err)
	}
	st = mgr.GetStatus(ctx)
	if st.Spoke.ViaMode != ViaModeTransit || st.Spoke.EndpointOverride != "" || st.Spoke.EffectiveEndpoint != "hub.example.com:51823" {
		t.Fatalf("unexpected transit spoke status: %+v", st.Spoke)
	}

	// 3. Режим custom с адресом из локальной сети самого узла (192.168.1.1) отклоняется.
	custom := ViaModeCustom
	badIP := "192.168.1.1"
	if err := mgr.UpdateSpoke(ctx, UpdateSpokeRequest{ViaMode: &custom, EndpointOverride: &badIP}); err == nil || !strings.Contains(err.Error(), "локальной сети") {
		t.Fatalf("expected local LAN rejection error, got: %v", err)
	}

	// 4. Режим custom с валидным неконфликтующим IP применяется.
	okIP := "192.168.10.1"
	if err := mgr.UpdateSpoke(ctx, UpdateSpokeRequest{ViaMode: &custom, EndpointOverride: &okIP}); err != nil {
		t.Fatalf("UpdateSpoke custom valid IP: %v", err)
	}
	st = mgr.GetStatus(ctx)
	if st.Spoke.ViaMode != ViaModeCustom || st.Spoke.EndpointOverride != "192.168.10.1" || st.Spoke.EffectiveEndpoint != "192.168.10.1:51823" {
		t.Fatalf("unexpected custom spoke status: %+v", st.Spoke)
	}
}

func TestUpdateNodeServicesSkipsNetworkApply(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Некорректная сеть делает любой вызов applyHubRuntime наблюдаемым.
	n := HubNode{ID: "test", Name: "Узел", Profile: ProfileBidirectional, VirtualSubnet: "10.100.3.0/24"}
	if err := store.Save(Config{Role: RoleHub, Hub: &HubConfig{HubSubnet: "invalid", Nodes: []HubNode{n}}}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: store}
	req := UpdateNodeRequest{Name: &n.Name, Profile: &n.Profile, VirtualSubnet: &n.VirtualSubnet, AllowSpokeToSpoke: &n.AllowSpokeToSpoke,
		Services: []NodeService{{Name: "Сервис", Port: 2222}}}
	if _, err := m.UpdateNode(context.Background(), n.ID, req); err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Hub.Nodes[0].Services; len(got) != 1 || got[0].Port != 2222 {
		t.Fatalf("services: %v", got)
	}
	req.Enabled = new(bool)
	*req.Enabled = true
	if _, err := m.UpdateNode(context.Background(), n.ID, req); err == nil {
		t.Fatal("expected network apply for enabled change")
	}
}

func TestCustomServiceTarget(t *testing.T) {
	for _, target := range []string{"ssh://root@10.100.0.2:222", "ssh -p 222 root@10.100.0.2"} {
		list := []NodeService{{Name: "SSH", Target: target, Port: 80, IP: "192.168.1.1"}}
		if err := validateServices(list); err != nil || list[0] != (NodeService{Name: "SSH", Target: target}) {
			t.Fatalf("target %q: %v, %v", target, list, err)
		}
	}
	if validateServices([]NodeService{{Name: "SSH", Target: "one\ntwo"}}) == nil {
		t.Fatal("accepted multiline target")
	}
}

func TestServiceIconsValidation(t *testing.T) {
	list := []NodeService{
		{Name: "Камера", Port: 80, Icon: "Камера"},
		{Name: "Панель", Port: 8080, Icon: "Ссылка"},
	}
	if err := validateServices(list); err != nil {
		t.Fatalf("valid icons rejected: %v", err)
	}
	if list[0].Icon != "Камера" || list[1].Icon != "" {
		t.Fatalf("unexpected icon normalization: %+v", list)
	}
	if validateServices([]NodeService{{Name: "X", Port: 80, Icon: "UnknownIcon"}}) == nil {
		t.Fatal("expected error for unknown icon")
	}
}

func TestModelOverrideAndHubServices(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(components.PlatformContext{}, store, t.TempDir())
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	if err := m.CreateHub(context.Background(), CreateHubRequest{
		Name:          "Дом",
		ExternalHost:  "hub.example",
		ModelOverride: "  Keenetic Ultra (KN-1811)  ",
	}); err != nil {
		t.Fatalf("CreateHub: %v", err)
	}
	if got := store.Get().Hub.ModelOverride; got != "Keenetic Ultra (KN-1811)" {
		t.Fatalf("CreateHub ModelOverride = %q", got)
	}

	node, _, err := m.AddNode(context.Background(), AddNodeRequest{
		Name:          "Дача",
		ModelOverride: "  Keenetic Hopper  ",
		Profile:       ProfileBidirectional,
	})
	if err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	if node.ModelOverride != "Keenetic Hopper" {
		t.Fatalf("AddNode ModelOverride = %q", node.ModelOverride)
	}

	adminNode, _, err := m.AddNode(context.Background(), AddNodeRequest{
		Name:    "Только-админ",
		Profile: ProfileAdminOnly,
	})
	if err != nil {
		t.Fatalf("AddNode admin: %v", err)
	}

	hubServices := []NodeService{{Name: "NAS", Port: 5000, Icon: "Диск"}}
	if err := m.UpdateHub(context.Background(), UpdateHubRequest{
		Services:    hubServices,
		HasServices: true,
	}); err != nil {
		t.Fatalf("UpdateHub services: %v", err)
	}

	respBi, code, err := m.handleCheckin(context.Background(), node.Token, CheckinRequest{
		Model:             "KN-3810",
		DisplayModel:      "Hopper",
		VirtualSourceCIDR: "192.168.1.0/24",
	})
	if err != nil || code != 200 {
		t.Fatalf("handleCheckin bidirectional: code=%d err=%v", code, err)
	}
	if len(respBi.HubServices) != 1 || respBi.HubServices[0].Name != "NAS" {
		t.Fatalf("expected HubServices for bidirectional node, got %+v", respBi.HubServices)
	}
	if respBi.HubModelOverride != "Keenetic Ultra (KN-1811)" {
		t.Fatalf("HubModelOverride = %q", respBi.HubModelOverride)
	}

	respAdmin, code, err := m.handleCheckin(context.Background(), adminNode.Token, CheckinRequest{})
	if err != nil || code != 200 {
		t.Fatalf("handleCheckin admin_only: code=%d err=%v", code, err)
	}
	if len(respAdmin.HubServices) != 0 {
		t.Fatalf("admin_only node must not receive HubServices, got %+v", respAdmin.HubServices)
	}
}

func TestUptimeRecordingAndCleanup(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(components.PlatformContext{}, store, t.TempDir())
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	base := time.Unix(1700000000, 0).Truncate(time.Hour)
	m.recordUptime("n1", true, base)
	m.recordUptime("n1", true, base.Add(2*time.Minute))
	m.recordUptime("n1", false, base.Add(4*time.Minute))

	up, obs := m.uptimeSlices("n1", base.Add(4*time.Minute))
	if len(up) != 24 || up[23] == nil || obs[23] == nil {
		t.Fatalf("expected current hour uptime bucket, got up=%v obs=%v", up, obs)
	}
	if *up[23] != 2 || *obs[23] != 4 {
		t.Fatalf("expected 2/4 minutes up/obs, got %d/%d", *up[23], *obs[23])
	}

	// Проверка сохранения lastCheckin при markNodeDisconnected (goodbye).
	m.setNodeRuntime("n1", nodeRuntimeState{lastCheckin: base})
	m.markNodeDisconnected("n1", base.Add(5*time.Minute))
	rt := m.nodeWithRuntime(HubNode{ID: "n1"})
	if rt.Meta == nil || !rt.Meta.LastCheckin.Equal(base) || rt.Meta.DisconnectedAt.IsZero() {
		t.Fatalf("expected preserved lastCheckin and set disconnectedAt, got %+v", rt.Meta)
	}
}

func TestBuildHubFirewallRuleMasqueradeMultiSegment(t *testing.T) {
	h := &HubConfig{
		HubSubnet:    "10.100.0.1/24",
		LocalSubnets: []string{"192.168.1.0/24"},
		Nodes: []HubNode{
			{
				ID:              "n-conflict-multi",
				Enabled:         true,
				Transport:       TransportNDMSWG,
				Profile:         ProfileBidirectional,
				ApprovedSubnets: []string{"192.168.10.0/24"},
				VirtualSubnet:   "10.100.6.0/24",
			},
			{
				ID:              "n-direct",
				Enabled:         true,
				Transport:       TransportNDMSWG,
				Profile:         ProfileBidirectional,
				ApprovedSubnets: []string{"192.168.20.0/24"},
			},
			{
				ID:              "n-oneway",
				Enabled:         true,
				Transport:       TransportNDMSWG,
				Profile:         ProfileHubToSpoke,
				ApprovedSubnets: []string{"192.168.30.0/24"},
			},
		},
	}

	rule := buildHubFirewallRule(h, "wg", "nwg5", 51820, nil, 0, TransportNDMSWG)

	wantMasq := map[string]bool{
		"192.168.10.0/24": true,
		"10.100.6.0/24":   true,
		"192.168.30.0/24": true,
	}
	if len(rule.MasqueradeToCIDRs) != len(wantMasq) {
		t.Fatalf("MasqueradeToCIDRs = %v, want 3 entries", rule.MasqueradeToCIDRs)
	}
	for _, c := range rule.MasqueradeToCIDRs {
		if !wantMasq[c] {
			t.Errorf("unexpected masquerade CIDR %q in %v", c, rule.MasqueradeToCIDRs)
		}
	}
	if len(rule.RemoteSubnets) != 1 || rule.RemoteSubnets[0] != "192.168.20.0/24" {
		t.Fatalf("RemoteSubnets = %v, want [192.168.20.0/24]", rule.RemoteSubnets)
	}
}
