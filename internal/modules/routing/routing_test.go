package routing

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestResolveKernelIfaceName(t *testing.T) {
	cases := []struct {
		name   string
		ndmsID string
		item   map[string]any
		want   string
	}{
		{
			name:   "Bridge0 prefers system-name over interface-name",
			ndmsID: "Bridge0",
			item:   map[string]any{"interface-name": "Bridge0", "system-name": "br0"},
			want:   "br0",
		},
		{
			name:   "Bridge0 fallback without system-name",
			ndmsID: "Bridge0",
			item:   map[string]any{"interface-name": "Bridge0"},
			want:   "br0",
		},
		{
			name:   "Wireguard5 prefers system-name over interface-name",
			ndmsID: "Wireguard5",
			item:   map[string]any{"interface-name": "Wireguard5", "system-name": "nwg5"},
			want:   "nwg5",
		},
		{
			name:   "Wireguard0 fallback without system-name",
			ndmsID: "Wireguard0",
			item:   map[string]any{"interface-name": "Wireguard0"},
			want:   "nwg0",
		},
		{
			name:   "OpkgTun10 prefers system-name over interface-name",
			ndmsID: "OpkgTun10",
			item:   map[string]any{"interface-name": "OpkgTun10", "system-name": "opkgtun10"},
			want:   "opkgtun10",
		},
		{
			name:   "OpkgTun10 fallback without system-name",
			ndmsID: "OpkgTun10",
			item:   map[string]any{"interface-name": "OpkgTun10"},
			want:   "opkgtun10",
		},
		{
			name:   "ISP interface with slash resolves via system-name",
			ndmsID: "GigabitEthernet0/Vlan2",
			item:   map[string]any{"interface-name": "ISP", "system-name": "eth3.2"},
			want:   "eth3.2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveKernelIfaceName(tc.ndmsID, tc.item); got != tc.want {
				t.Fatalf("resolveKernelIfaceName(%q) = %q, want %q", tc.ndmsID, got, tc.want)
			}
		})
	}
}

func TestCompileSingBox114SchemasAndMarks(t *testing.T) {
	// 1. Проверяем непересечение fwmark с политиками Keenetic (0x0ffffaaa)
	const keeneticPolicyMark = uint32(0x0ffffaaa)
	if keeneticPolicyMark&RoutingTProxyMask != 0 {
		t.Fatalf("RoutingTProxyMask 0x%x collides with Keenetic policy mark 0x%x", RoutingTProxyMask, keeneticPolicyMark)
	}
	if ExitMarkBase&RoutingTProxyMask != 0 {
		t.Fatalf("ExitMarkBase 0x%x collides with RoutingTProxyMask 0x%x", ExitMarkBase, RoutingTProxyMask)
	}
	if keeneticPolicyMark&ExitMarkMask == ExitMarkBase {
		t.Fatalf("ExitMarkBase/Mask collides with Keenetic policy mark")
	}

	// 2. Компилируем сложные комбинации: device+list, device+all, all+all, WireGuard endpoint
	wgItems, err := ParseConnectionSource("[Interface]\nPrivateKey = AAAA=\nAddress = 10.8.0.2/32\n[Peer]\nPublicKey = BBBB=\nEndpoint = 203.0.113.10:51820\n")
	if err != nil {
		t.Fatalf("parse wg: %v", err)
	}
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Connections = []Connection{
		{ID: "wg1", Name: "WG", Kind: "wireguard", Protocol: "wireguard", Server: "203.0.113.10", ServerPort: 51820, Outbound: wgItems[0].Outbound},
	}
	cfg.Rules = []Rule{
		{
			ID: "r_dev_list", Name: "Phone YT", Enabled: true,
			Scope:  RuleScope{Kind: "devices", DeviceMACs: []string{"11:22:33:44:55:66"}},
			Match:  RuleMatch{Kind: "list", Entries: []string{"youtube.com"}},
			Target: "conn:wg1",
		},
		{
			ID: "r_dev_all", Name: "Phone Full", Enabled: true,
			Scope:  RuleScope{Kind: "devices", DeviceMACs: []string{"11:22:33:44:55:66"}},
			Match:  RuleMatch{Kind: "all"},
			Target: "conn:wg1",
		},
		{
			ID: "r_all_all", Name: "All Direct", Enabled: true,
			Scope:  RuleScope{Kind: "all"},
			Match:  RuleMatch{Kind: "all"},
			Target: TargetDirect,
		},
	}
	snap := RouterSnapshot{
		Devices: []DeviceInfo{
			{MAC: "11:22:33:44:55:66", IP: "192.168.1.184", Name: "Mi-Note-10-Lite", Active: true},
		},
		Segments: []SegmentInfo{
			{ID: "Bridge0", Description: "Home", KernelIface: "br0", CIDR: "192.168.1.0/24"},
		},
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

	// lx должен быть на корне конфига, а НЕ внутри wireguard endpoint
	if _, ok := plan.SingBoxConfig["lx"]; !ok {
		t.Fatalf("expected top-level lx block for wireguard config")
	}
	eps := plan.SingBoxConfig["endpoints"].([]any)
	ep0 := eps[0].(map[string]any)
	if _, hasNestedLX := ep0["lx"]; hasNestedLX {
		t.Fatalf("wireguard endpoint must not contain nested lx field")
	}

	// Проверяем DNS-правила: нет query_type на logical-узле, нет nil-полей, fakeip всегда с query_type=A
	dnsObj := plan.SingBoxConfig["dns"].(map[string]any)
	for i, raw := range dnsObj["rules"].([]any) {
		r := raw.(map[string]any)
		for k, v := range r {
			if v == nil {
				t.Fatalf("dns.rules[%d] has nil value for key %q", i, k)
			}
		}
		if r["type"] == "logical" {
			if _, bad := r["query_type"]; bad {
				t.Fatalf("dns.rules[%d] logical rule must not have top-level query_type", i)
			}
		}
		if r["server"] == "fakeip" {
			rawJSON, _ := json.Marshal(r)
			if !strings.Contains(string(rawJSON), `"query_type":["A"]`) {
				t.Fatalf("dns.rules[%d] fakeip rule must restrict query_type to A, got %s", i, rawJSON)
			}
		}
	}

	// Проверяем, что в route.rules нет пустых правил без условий (missing conditions)
	routeObj := plan.SingBoxConfig["route"].(map[string]any)
	for i, raw := range routeObj["rules"].([]any) {
		r := raw.(map[string]any)
		if r["action"] == "sniff" {
			continue
		}
		hasCond := false
		for _, ck := range []string{"inbound", "rule_set", "rules", "ip_is_private", "source_ip_cidr", "port"} {
			if _, ok := r[ck]; ok {
				hasCond = true
				break
			}
		}
		if !hasCond {
			t.Fatalf("route.rules[%d] has no match conditions: %#v", i, r)
		}
	}

	// Проверяем, что FullSrcIPs содержит IP устройства и рендерится -s 192.168.1.184/32
	if len(plan.Firewall.FullSrcIPs) != 1 || plan.Firewall.FullSrcIPs[0] != "192.168.1.184" {
		t.Fatalf("expected FullSrcIPs [192.168.1.184], got %#v", plan.Firewall.FullSrcIPs)
	}
	script := netctrl.RenderNetfilterHookComplete(nil, nil, &plan.Firewall, "/var/run/keenloom/netfilter.lock")
	if !strings.Contains(script, "-s 192.168.1.184/32 -j REDIRECT") {
		t.Fatalf("expected per-device IP capture rule in KL_ROUTE_TCP")
	}
	if !strings.Contains(script, "-s 192.168.1.184/32 -j TPROXY") {
		t.Fatalf("expected per-device IP capture rule in KL_ROUTE_UDP")
	}
	if !strings.Contains(script, "-i br0 -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_DNS") {
		t.Fatalf("expected br0 interface in KL_ROUTE_DNS jump")
	}

	// Проверяем, что при отключённой маршрутизации (routingPlan == nil) скрипт всё равно умеет чистить цепочки
	cleanupScript := netctrl.RenderNetfilterHookComplete(nil, nil, nil, "/var/run/keenloom/netfilter.lock")
	if !strings.Contains(cleanupScript, "kl_route_cleanup") {
		t.Fatalf("expected kl_route_cleanup when routingPlan is nil")
	}
}

func TestProtectedTraffic(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	all := Rule{ID: "first", Enabled: true, Scope: RuleScope{Kind: "all"}, Match: RuleMatch{Kind: "all"}, Target: TargetBlock}
	direct := all
	direct.ID = "later"
	direct.Target = TargetDirect
	direct.Match = RuleMatch{Kind: "list", Entries: []string{"8.8.8.0/24"}}
	for _, target := range []string{TargetBlock, "iface:missing", "group:g"} {
		all.Target = target
		cfg.Groups = []OutboundGroup{{ID: "g", Mode: "chain", Members: []string{"iface:missing", TargetDirect}}}
		cfg.Rules = []Rule{all, direct}
		p, err := Compile(CompileInput{Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		if !p.Firewall.FullAll || len(p.Firewall.BypassDstCIDRs) > 0 {
			t.Fatalf("bypass of %s: %+v", target, p.Firewall)
		}
		rules := p.SingBoxConfig["route"].(map[string]any)["rules"].([]any)
		if rules[len(rules)-2].(map[string]any)["action"] != "reject" {
			t.Fatal(target, rules)
		}
	}
	cfg.Settings.Segments = []string{"Bridge0", "Bridge1"}
	cfg.Settings.BlockIPv6Leaks = true
	all.Scope = RuleScope{Kind: "segments", Segments: []string{"Bridge1"}}
	cfg.Rules = []Rule{all}
	p, err := Compile(CompileInput{Config: cfg, Snapshot: RouterSnapshot{Segments: []SegmentInfo{{ID: "Bridge1", KernelIface: "br1", CIDR: "192.168.2.0/24"}}}})
	if err != nil || p.Firewall.FullAll {
		t.Fatal(err, p.Firewall)
	}
	script := netctrl.RenderNetfilterHookComplete(nil, nil, &p.Firewall, "")
	for _, want := range []string{"KL_ROUTE_FWD -i br1 -p udp -j REJECT", "KL_ROUTE_V6BLK -i br1 -j REJECT", "-D FORWARD -i "} {

		if !strings.Contains(script, want) {
			t.Fatal(want)
		}
	}
	if strings.Contains(script, "route flush table") {
		t.Fatal("unscoped cleanup")
	}
}

func TestOrderedPoolAndServiceRoutes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Subscriptions = []Subscription{{ID: "a", Mode: "failover", FallbackDirect: true, Servers: []SubServer{{ID: "x", Outbound: map[string]any{"type": "trojan"}}, {ID: "y", Outbound: map[string]any{"type": "trojan"}}}}}
	cfg.Rules = []Rule{{Enabled: true, Target: "sub:a", Scope: RuleScope{Kind: "all"}, Match: RuleMatch{Kind: "all"}}}
	p, e := Compile(CompileInput{Config: cfg})
	if e != nil {
		t.Fatal(e)
	}
	out := p.SingBoxConfig["outbounds"].([]any)
	pool := out[len(out)-1].(map[string]any)
	if pool["mode"] != "failover" || strings.Join(pool["outbounds"].([]string), ",") != "sub-a-x,sub-a-y,direct" {
		t.Fatal(pool)
	}
	rules := p.SingBoxConfig["route"].(map[string]any)["rules"].([]any)
	if rules[0].(map[string]any)["outbound"] != "sub-a" || rules[1].(map[string]any)["auth_user"].([]string)[0] != "sub-a" {
		t.Fatal(rules)
	}
	cfg.Settings.UpdateViaConnectionID = "conn:missing"
	missing, e := Compile(CompileInput{Config: cfg})
	if e != nil || missing.UpdateTag != "" {
		t.Fatal("unavailable update route fell through", e)
	}
	if got := EvaluateHost(Config{Rules: []Rule{{Enabled: true, Target: TargetBlock, Scope: RuleScope{Kind: "devices"}, Match: RuleMatch{Kind: "all"}}}}, RouterSnapshot{}, nil, "example.org", nil); got.Target != TargetDirect {
		t.Fatal(got)
	}
	now := time.Now()
	if refreshDue(time.Time{}, 0, now) || refreshDue(now, 1, now) || !refreshDue(now.Add(-time.Hour), 1, now) {
		t.Fatal("schedule")
	}
}

func TestImportedListSplit(t *testing.T) {
	p, err := decodeList([]byte(`{"rules":[{"domain_suffix":"example.org","ip_cidr":["8.8.8.0/24","::1/128"]}]}`))
	if err != nil || len(p.CIDRs) != 1 || !p.HasDomains() {
		t.Fatal(p, err)
	}
	if _, err := decodeList([]byte(`{"rules":[{"invert":true,"domain":"example.org"}]}`)); err == nil {
		t.Fatal("unsupported condition accepted")
	}
	lc := NewListCache(t.TempDir())
	data, _ := json.Marshal(p)
	path := lc.PresetDomainSRSPath("youtube") + ".index"
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Rules = []Rule{{Enabled: true, Target: TargetBlock, Scope: RuleScope{Kind: "all"}, Match: RuleMatch{Kind: "list", Presets: []string{"youtube"}}}}
	plan, err := Compile(CompileInput{Config: cfg, ListCache: lc})
	if err != nil || len(plan.Firewall.RouteDstCIDRs) == 0 {
		t.Fatal(err, plan.Firewall)
	}
	if EvaluateHost(cfg, RouterSnapshot{}, lc, "a.example.org", nil).Target != TargetBlock {
		t.Fatal("missing cached domain")
	}
	for name, data := range plan.RuleSetFiles {
		if strings.HasPrefix(name, "rule-dom") && strings.Contains(string(data), "ip_cidr") {
			t.Fatal("mixed DNS list")
		}
	}
}

func TestFastestNeverRacesDirect(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Subscriptions = []Subscription{{ID: "a", Mode: "urltest", FallbackDirect: true, Servers: []SubServer{{ID: "x", Outbound: map[string]any{"type": "trojan"}}}}}
	p, e := Compile(CompileInput{Config: cfg})
	if e != nil {
		t.Fatal(e)
	}
	out := p.SingBoxConfig["outbounds"].([]any)
	fastest := out[len(out)-2].(map[string]any)
	if fastest["url"] != "https://speed.cloudflare.com/__down?bytes=65536" || len(fastest["outbounds"].([]string)) != 1 {
		t.Fatal(fastest)
	}
	fallback := out[len(out)-1].(map[string]any)
	if fallback["mode"] != "failover" || fallback["outbounds"].([]string)[1] != "direct" {
		t.Fatal(fallback)
	}
}
