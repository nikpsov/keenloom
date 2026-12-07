package engines

import "testing"

func TestRawConfTrackerBox(t *testing.T) {
	tr := NewRawConfTracker()

	lines := []string{
		"2026/12/07 12:38:42.729839 [ВОРКЕР #1] RAW-конфиг получен, IP туннеля 10.73.0.1",
		"╔══════════════ RAW Конфиг ══════════════╗",
		"║ IP = 10.73.0.1                           ║",
		"║ DNS = 8.8.8.8                            ║",
		"║ MTU = 1300                               ║",
		"╚══════════════════════════════════════════╝",
	}

	var gotIP, gotDNS string
	var gotMTU int
	var gotOK bool
	for _, line := range lines {
		ip, dns, mtu, ok := tr.Feed("qwdtt-c1", line, 1280)
		if ok {
			gotIP, gotDNS, gotMTU, gotOK = ip, dns, mtu, ok
		}
	}
	if !gotOK {
		t.Fatalf("expected raw config parsed from box")
	}
	if gotIP != "10.73.0.1" || gotDNS != "8.8.8.8" || gotMTU != 1300 {
		t.Fatalf("unexpected raw config: ip=%q dns=%q mtu=%d", gotIP, gotDNS, gotMTU)
	}
}

func TestRawConfTrackerBoxWithRoutingAndInterleavedInstances(t *testing.T) {
	tr := NewRawConfTracker()

	tr.Feed("mrtt-c1", "╔══════════════ RAW Конфиг ══════════════╗", 1300)
	tr.Feed("mrtt-c1", "║ IP = 10.77.66.2/32                       ║", 1300)
	tr.Feed("qwdtt-c2", "╔══════════════ RAW Конфиг ══════════════╗", 1280)
	tr.Feed("qwdtt-c2", "║ IP = 10.73.0.5                           ║", 1280)
	tr.Feed("mrtt-c1", "║ DNS = 1.1.1.1, 8.8.8.8                   ║", 1300)
	tr.Feed("mrtt-c1", "║ MTU = 1280                               ║", 1300)
	tr.Feed("mrtt-c1", "║ ROUTING = default                        ║", 1300)

	ip1, dns1, mtu1, ok1 := tr.Feed("mrtt-c1", "╚══════════════════════════════════════════╝", 1300)
	if !ok1 || ip1 != "10.77.66.2" || dns1 != "1.1.1.1, 8.8.8.8" || mtu1 != 1280 {
		t.Fatalf("mrtt-c1 mismatch: ok=%v ip=%q dns=%q mtu=%d", ok1, ip1, dns1, mtu1)
	}

	ip2, dns2, mtu2, ok2 := tr.Feed("qwdtt-c2", "╚══════════════════════════════════════════╝", 1280)
	if !ok2 || ip2 != "10.73.0.5" || dns2 != "" || mtu2 != 1280 {
		t.Fatalf("qwdtt-c2 mismatch: ok=%v ip=%q dns=%q mtu=%d", ok2, ip2, dns2, mtu2)
	}
}

func TestRawConfTrackerLegacyLine(t *testing.T) {
	tr := NewRawConfTracker()
	ip, dns, mtu, ok := tr.Feed("c1", "KL_RAWCONF|10.70.0.2|8.8.8.8|0", 1280)
	if !ok || ip != "10.70.0.2" || dns != "8.8.8.8" || mtu != 1280 {
		t.Fatalf("legacy parse failed: ok=%v ip=%q dns=%q mtu=%d", ok, ip, dns, mtu)
	}
}
