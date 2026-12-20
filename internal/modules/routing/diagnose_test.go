package routing

import (
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/netctrl"
)

func TestEvaluateHostAndIPv6LeakGuard(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Settings.BlockIPv6Leaks = true
	cfg.Connections = []Connection{
		{ID: "de", Name: "Германия", Kind: "link", Protocol: "vless", Server: "de.example.com", Outbound: map[string]any{"type": "vless", "server": "de.example.com", "server_port": 443, "uuid": "u1"}},
		{ID: "fi", Name: "Финляндия", Kind: "link", Protocol: "trojan", Server: "fi.example.com", Outbound: map[string]any{"type": "trojan", "server": "fi.example.com", "server_port": 443, "password": "p1"}},
	}
	cfg.Rules = []Rule{
		{
			ID:      "r_phone",
			Name:    "Телефон в Финляндию",
			Enabled: true,
			Scope:   RuleScope{Kind: "devices", DeviceMACs: []string{"aa:bb:cc:dd:ee:11"}},
			Match:   RuleMatch{Kind: "all"},
			Target:  "conn:fi",
		},
		{
			ID:      "r_yt",
			Name:    "YouTube через Германию",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "list", Presets: []string{"youtube"}},
			Target:  "conn:de",
		},
		{
			ID:      "r_tg",
			Name:    "Telegram подсети",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "list", Presets: []string{"telegram"}},
			Target:  "conn:de",
		},
	}

	phone := &DeviceInfo{MAC: "aa:bb:cc:dd:ee:11", IP: "192.168.1.25", Name: "iPhone"}
	laptop := &DeviceInfo{MAC: "aa:bb:cc:dd:ee:22", IP: "192.168.1.30", Name: "Laptop"}
	snap := RouterSnapshot{
		Devices:  []DeviceInfo{*phone, *laptop},
		Segments: []SegmentInfo{{ID: "Bridge0", Description: "Home", KernelIface: "br0", CIDR: "192.168.1.0/24"}},
	}

	// 1) Телефон открывает youtube.com -> правило #1 (Финляндия) побеждает правило #2 (Германия)!
	r1 := EvaluateHost(cfg, snap, nil, "https://www.youtube.com/watch?v=1", phone)
	if r1.NormalizedHost != "www.youtube.com" || r1.Target != "conn:fi" || r1.MatchedRule == nil || r1.MatchedRule.Priority != 1 {
		t.Fatalf("expected phone -> Finland (#1), got %+v", r1)
	}

	// 2) Ноутбук открывает youtu.be -> правило #2 (Германия, пресет YouTube)
	r2 := EvaluateHost(cfg, snap, nil, "youtu.be", laptop)
	if r2.Target != "conn:de" || r2.MatchedRule == nil || r2.MatchedRule.Priority != 2 {
		t.Fatalf("expected laptop youtu.be -> Germany (#2), got %+v", r2)
	}

	// 3) Ноутбук открывает ozon.ru -> ни одно правило не совпало -> Напрямую (BypassKernel=true!)
	r3 := EvaluateHost(cfg, snap, nil, "ozon.ru", laptop)
	if r3.Target != TargetDirect || !r3.BypassKernel || r3.MatchedRule != nil {
		t.Fatalf("expected ozon.ru -> direct HWNAT bypass, got %+v", r3)
	}

	// 4) Ноутбук открывает IP из подсети Telegram 149.154.167.50 -> правило #3
	r4 := EvaluateHost(cfg, snap, nil, "149.154.167.50", laptop)
	if !r4.IsIP || r4.Target != "conn:de" || r4.MatchedRule == nil || r4.MatchedRule.Priority != 3 {
		t.Fatalf("expected Telegram IP -> Germany (#3), got %+v", r4)
	}

	// 5) Проверяем генерацию ip6tables-защиты для телефона (FullSrcMACs) при BlockIPv6Leaks=true
	plan, err := Compile(CompileInput{Config: cfg, Snapshot: snap, ActiveCore: CoreFull})
	if err != nil {
		t.Fatal(err)
	}
	script := netctrl.RenderNetfilterHookComplete(nil, nil, &plan.Firewall, "/var/run/keenloom/netfilter.lock")
	for _, needle := range []string{
		"KL_ROUTE_V6BLK",
		"aa:bb:cc:dd:ee:11",
		"icmp6-adm-prohibited",
		"-d fe80::/10 -j RETURN",
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("expected ip6tables guard to contain %q", needle)
		}
	}
}
