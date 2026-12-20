package routing

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/netctrl"
)

func TestParseShareLinks(t *testing.T) {
	cases := []struct {
		name     string
		link     string
		wantType string
		wantHost string
		wantPort int
	}{
		{
			name:     "vless reality xhttp",
			link:     "vless://11111111-2222-3333-4444-555555555555@nl.example.com:443?security=reality&pbk=PUBKEY&sid=abcd&fp=chrome&sni=google.com&type=xhttp&path=/api#NL%20Server",
			wantType: "vless",
			wantHost: "nl.example.com",
			wantPort: 443,
		},
		{
			name:     "trojan tls",
			link:     "trojan://secretpass@de.example.com:8443?sni=de.example.com#DE",
			wantType: "trojan",
			wantHost: "de.example.com",
			wantPort: 8443,
		},
		{
			name:     "shadowsocks sip002",
			link:     "ss://" + base64.RawURLEncoding.EncodeToString([]byte("2022-blake3-aes-128-gcm:key123")) + "@1.2.3.4:9000#SS1",
			wantType: "shadowsocks",
			wantHost: "1.2.3.4",
			wantPort: 9000,
		},
		{
			name:     "hysteria2",
			link:     "hy2://mypw@fi.example.com:443?sni=fi.example.com&obfs=salamander&obfs-password=obfspw#Finland",
			wantType: "hysteria2",
			wantHost: "fi.example.com",
			wantPort: 443,
		},
		{
			name:     "tuic",
			link:     "tuic://11111111-2222-3333-4444-555555555555:pw@us.example.com:443?congestion_control=bbr#US",
			wantType: "tuic",
			wantHost: "us.example.com",
			wantPort: 443,
		},
		{
			name:     "anytls",
			link:     "anytls://pass123@se.example.com:443?sni=se.example.com#SE",
			wantType: "anytls",
			wantHost: "se.example.com",
			wantPort: 443,
		},
		{
			name:     "trusttunnel",
			link:     "tt://user:pass@tt.example.com:443?quic=1#TT",
			wantType: "trusttunnel",
			wantHost: "tt.example.com",
			wantPort: 443,
		},
		{
			name:     "socks5",
			link:     "socks5://u:p@10.0.0.2:1080#Local",
			wantType: "socks",
			wantHost: "10.0.0.2",
			wantPort: 1080,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ParseShareLink(tc.link)
			if err != nil {
				t.Fatalf("ParseShareLink failed: %v", err)
			}
			if p.Outbound["type"] != tc.wantType {
				t.Fatalf("type = %v, want %s", p.Outbound["type"], tc.wantType)
			}
			if p.Server != tc.wantHost || p.ServerPort != tc.wantPort {
				t.Fatalf("server = %s:%d, want %s:%d", p.Server, p.ServerPort, tc.wantHost, tc.wantPort)
			}
		})
	}
}

func TestParseAWGConf(t *testing.T) {
	conf := `[Interface]
PrivateKey = PRIVKEY123=
Address = 10.8.0.2/32
Jc = 4
Jmin = 40
Jmax = 70
S1 = 20
S2 = 30
H1 = 1000-2000
I1 = <b 0xc700000001>

[Peer]
PublicKey = PUBKEY456=
Endpoint = 203.0.113.10:51820
AllowedIPs = 0.0.0.0/0
`
	items, err := ParseConnectionSource(conf)
	if err != nil || len(items) != 1 {
		t.Fatalf("ParseConnectionSource AWG failed: %v (len=%d)", err, len(items))
	}
	if items[0].Protocol != "amneziawg" {
		t.Fatalf("protocol = %s, want amneziawg", items[0].Protocol)
	}
	awg, ok := items[0].Outbound["amnezia"].(map[string]any)
	if !ok || awg["jc"] != 4 || awg["h1"] != "1000-2000" || awg["i1"] != "<b 0xc700000001>" {
		t.Fatalf("unexpected awg params: %#v", awg)
	}
}

func TestSubscriptionParsingAnd3TierSync(t *testing.T) {
	rawLinks := "vless://aaa@1.1.1.1:443?security=tls#NL-1\ntrojan://bbb@2.2.2.2:443#DE-1\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(rawLinks))
	parsed, err := ParseSubscriptionPayload(b64)
	if err != nil || len(parsed) != 2 {
		t.Fatalf("base64 sub parse failed: %v, len=%d", err, len(parsed))
	}

	first, err := SyncSubscriptionServers(nil, parsed, "", "")
	if err != nil || len(first) != 2 {
		t.Fatalf("first sync failed: %v", err)
	}
	origNLID := first[0].ID

	// Провайдер переименовал сервер (добавил статистику), но адрес+учётка те же -> ID должен сохраниться!
	parsed[0].Name = "NL-1 [12ms]"
	second, err := SyncSubscriptionServers(first, parsed, "", "")
	if err != nil || second[0].ID != origNLID {
		t.Fatalf("3-tier ID preservation failed: got %s, want %s", second[0].ID, origNLID)
	}

	// Clash YAML
	yamlPayload := `proxies:
  - {name: "FI-Clash", type: vless, server: 3.3.3.3, port: 443, uuid: "abc", tls: true}
`
	clashItems, err := ParseSubscriptionPayload(yamlPayload)
	if err != nil || len(clashItems) != 1 || clashItems[0].Name != "FI-Clash" {
		t.Fatalf("clash parse failed: %v, items=%#v", err, clashItems)
	}
}

func TestSplitEntriesMixed(t *testing.T) {
	res := SplitEntries([]string{
		"youtube.com",
		"*.example.org",
		"full:api.test.io",
		"keyword:googlevideo",
		"149.154.160.0/20",
		"1.1.1.1",
		"# comment",
	})
	if len(res.Domains) != 1 || res.Domains[0] != "api.test.io" {
		t.Fatalf("unexpected exact domains: %#v", res.Domains)
	}
	if len(res.DomainSuffixes) != 2 {
		t.Fatalf("unexpected suffixes: %#v", res.DomainSuffixes)
	}
	if len(res.DomainKeywords) != 1 || res.DomainKeywords[0] != "googlevideo" {
		t.Fatalf("unexpected keywords: %#v", res.DomainKeywords)
	}
	if len(res.CIDRs) != 2 || res.CIDRs[0] != "1.1.1.1/32" || res.CIDRs[1] != "149.154.160.0/20" {
		t.Fatalf("unexpected CIDRs: %#v", res.CIDRs)
	}
}

func TestCompileKernelBypassAndL3DNSIsolation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Connections = []Connection{
		{
			ID:       "vless1",
			Name:     "Германия",
			Kind:     "link",
			Protocol: "vless",
			Server:   "de.example.com",
			Outbound: map[string]any{"type": "vless", "server": "de.example.com", "server_port": 443, "uuid": "u1"},
		},
	}
	cfg.Rules = []Rule{
		// Правило #1: Телефон напрямую -> должно подняться в BypassSrcMACs (0% через sing-box!)
		{
			ID:      "r1",
			Name:    "Игровой ПК напрямую",
			Enabled: true,
			Scope:   RuleScope{Kind: "devices", DeviceMACs: []string{"AA-BB-CC-DD-EE-01"}},
			Match:   RuleMatch{Kind: "all"},
			Target:  TargetDirect,
		},
		// Правило #2: Подсети РФ напрямую выше «Весь трафик» -> должно подняться в KL_BYPASS_NET!
		{
			ID:      "r2",
			Name:    "РФ подсети напрямую",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "list", Entries: []string{"5.255.255.0/24", "yandex.ru"}},
			Target:  TargetDirect,
		},
		// Правило #3: YouTube через выход Keenloom VK TURN (L3-интерфейс -> свой domain_resolver + routing_mark!)
		{
			ID:      "r3",
			Name:    "YouTube через VK TURN",
			Enabled: true,
			Scope:   RuleScope{Kind: "policies", PolicyIDs: []string{"Policy0"}},
			Match:   RuleMatch{Kind: "list", Presets: []string{"youtube"}},
			Target:  "exit:vk1",
		},
		// Правило #4: Всё остальное через Германию
		{
			ID:      "r4",
			Name:    "Весь трафик в Германию",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "all"},
			Target:  "conn:vless1",
		},
	}

	snap := RouterSnapshot{
		Devices: []DeviceInfo{
			{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.50", Name: "PC", Active: true},
			{MAC: "aa:bb:cc:dd:ee:02", IP: "192.168.1.60", Name: "TV", Active: true, PolicyID: "Policy0"},
		},
		Policies: []PolicyInfo{
			{ID: "Policy0", Description: "ТВ", Mark: 0xffffaaa, MarkHex: "0xffffaaa"},
		},
		Segments: []SegmentInfo{
			{ID: "Bridge0", Description: "Home", KernelIface: "br0", CIDR: "192.168.1.0/24"},
		},
		Interfaces: []InterfaceTarget{
			{ID: "exit:vk1", Kind: "exit", Name: "VK TURN NL", KernelIface: "opkgtun5", Available: true},
		},
		DenyMACs: []string{"aa:bb:cc:dd:ee:99"},
	}

	plan, err := Compile(CompileInput{
		Config:     cfg,
		Snapshot:   snap,
		ActiveCore: CoreFull,
		RunDir:     "/var/run/keenloom/routing",
	})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	// Проверяем Kernel Bypass Promotion #1 (устройство напрямую в iptables RETURN)
	if len(plan.Firewall.BypassSrcMACs) != 1 || plan.Firewall.BypassSrcMACs[0] != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("expected BypassSrcMACs to contain gaming PC, got %#v", plan.Firewall.BypassSrcMACs)
	}
	// Проверяем Kernel Bypass Promotion #2 (подсеть РФ в KL_BYPASS_NET)
	if len(plan.Firewall.BypassDstCIDRs) != 1 || plan.Firewall.BypassDstCIDRs[0] != "5.255.255.0/24" {
		t.Fatalf("expected BypassDstCIDRs to contain 5.255.255.0/24, got %#v", plan.Firewall.BypassDstCIDRs)
	}
	// Проверяем ExitRoute для L3-выхода opkgtun5
	if len(plan.Firewall.ExitRoutes) != 1 || plan.Firewall.ExitRoutes[0].KernelIface != "opkgtun5" {
		t.Fatalf("expected ExitRoute for opkgtun5, got %#v", plan.Firewall.ExitRoutes)
	}
	// Проверяем, что в JSON конфиге sing-box есть domain_resolver для L3-выхода и bootstrap-dns для VLESS
	rawCfg, _ := json.Marshal(plan.SingBoxConfig)
	cfgStr := string(rawCfg)
	if !strings.Contains(cfgStr, `"dns-iface-opkgtun5"`) {
		t.Fatalf("missing dedicated L3 DNS server for opkgtun5 in sing-box config")
	}
	if !strings.Contains(cfgStr, `"bootstrap-dns"`) {
		t.Fatalf("missing bootstrap-dns for proxy server hostname resolution")
	}
	if !strings.Contains(cfgStr, `"use-application-dns.net"`) {
		t.Fatalf("missing Firefox DoH canary block")
	}

	// Проверяем рендер 85-keenloom.sh с секцией маршрутизации
	script := netctrl.RenderNetfilterHookComplete(nil, nil, &plan.Firewall, "/var/run/keenloom/netfilter.lock")
	for _, needle := range []string{
		"KL_ROUTE_DNS",
		"KL_ROUTE_TCP",
		"KL_ROUTE_UDP",
		"KL_BYPASS_NET",
		"KL_DENY_MAC",
		"/proc/net/tcp",
		"conntrack -D -f ipv4 -p udp",
		"pref 95",
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("generated 85-keenloom.sh missing %q", needle)
		}
	}
	// Проверяем, что при отсутствии серверных правил и Хаба в apply_all() НЕТ раннего `return 0` перед KEENLOOM_ROUTE!
	applyIdx := strings.Index(script, "apply_all() {")
	routeIdx := strings.Index(script, "# --- Routing module (KEENLOOM_ROUTE) ---")
	if applyIdx < 0 || routeIdx < 0 || routeIdx <= applyIdx {
		t.Fatalf("missing apply_all or KEENLOOM_ROUTE section")
	}
	if strings.Contains(script[applyIdx:routeIdx], "return 0") {
		t.Fatalf("apply_all() has early return 0 before KEENLOOM_ROUTE, which skips all routing rules!")
	}
	// Проверяем, что mangle восстанавливается раньше nat
	mangleIdx := strings.Index(script, `"$table" = "mangle"`)
	natIdx := strings.Index(script, `"$table" = "nat"`)
	if mangleIdx < 0 || natIdx < 0 || mangleIdx > natIdx {
		t.Fatalf("mangle must be restored before nat (mangleIdx=%d, natIdx=%d)", mangleIdx, natIdx)
	}
}

func TestStoreAtomicPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	st, err := NewStore(path)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	_, _, err = st.Update(func(c *Config) error {
		c.Enabled = true
		c.Rules = append(c.Rules, Rule{ID: "r1", Name: "YouTube", Enabled: true, Target: TargetDirect})
		return nil
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	st2, err := NewStore(path)
	if err != nil {
		t.Fatalf("reload store failed: %v", err)
	}
	got := st2.Get()
	if !got.Enabled || len(got.Rules) != 1 || got.Rules[0].Name != "YouTube" {
		t.Fatalf("reloaded config mismatch: %#v", got)
	}
}
