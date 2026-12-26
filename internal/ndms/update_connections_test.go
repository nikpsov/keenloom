package ndms

import "testing"

func TestUpdateConnectionLabels(t *testing.T) {
	labels := updateConnectionLabels(map[string]map[string]any{
		"Bridge0":    {"system-name": "br0", "description": "Home"},
		"ISP":        {"interface-name": "eth2.2", "global": true},
		"UsbQmi0":    {"interface-name": "wwan0", "global": true, "connected": "no", "description": "LTE"},
		"UsbQmi1":    {"interface-name": "wwan1", "global": true, "connected": "yes", "description": "LTE Active"},
		"Wireguard1": {"description": "AWG"},
		"OpkgTun2":   {},
		"Proxy0":     {"description": "DE GERMANY // VREALITY", "state": "up", "connected": "yes"},
		"Proxy1":     {"description": "Disabled Proxy", "state": "down", "connected": "no"},
		"SSTP0":      {"description": "Office SSTP", "interface-name": "sstp0", "state": "up"},
	})
	if labels["br0"] != "" || labels["eth2.2"] != "ISP" || labels["nwg1"] != "AWG" || labels["opkgtun2"] != "OpkgTun2" {
		t.Fatalf("unexpected base labels: %v", labels)
	}
	if labels["wwan0"] != "" {
		t.Fatalf("expected disconnected WAN wwan0 to be omitted, got %q", labels["wwan0"])
	}
	if labels["wwan1"] != "LTE Active" {
		t.Fatalf("expected connected WAN wwan1 label, got %q", labels["wwan1"])
	}
	if labels["t2s0"] != "DE GERMANY // VREALITY" {
		t.Fatalf("expected Proxy0 -> t2s0 label, got %q", labels["t2s0"])
	}
	if labels["t2s1"] != "" {
		t.Fatalf("expected disabled Proxy1 to be omitted, got %q", labels["t2s1"])
	}
	if labels["sstp0"] != "Office SSTP" {
		t.Fatalf("expected SSTP0 label, got %q", labels["sstp0"])
	}
}

func TestListNDMSTunnels(t *testing.T) {
	tunnels := listNDMSTunnels(map[string]map[string]any{
		"Bridge0":    {"description": "Home", "address": "192.168.1.1", "mask": "255.255.255.0"},
		"ISP":        {"global": true, "connected": "yes"},
		"Wireguard0": {"description": "My WG", "state": "up", "connected": "yes", "address": "10.8.0.2", "mask": "255.255.255.0"},
		"Wireguard5": {"description": "kl-node // hub", "state": "up", "connected": "yes"},
		"Wireguard6": {"description": "kl-hub // main", "state": "up", "connected": "yes"},
		"OpkgTun5":   {"description": "kl-ts // srv", "state": "up", "connected": "yes"},
		"OpkgTun6":   {"description": "kl-tc // family", "state": "up", "connected": "yes", "address": "10.77.66.3", "mask": "255.255.255.255"},
		"Proxy0":     {"description": "DE VREALITY", "state": "up", "connected": "yes"},
		"Proxy1":     {"description": "Off Proxy", "state": "down", "connected": "no"},
	})
	byID := make(map[string]NDMTunnelInfo, len(tunnels))
	for _, item := range tunnels {
		byID[item.NDMSIface] = item
	}
	if len(byID) != 3 {
		t.Fatalf("expected 3 tunnels (Wireguard0, OpkgTun6, Proxy0), got %+v", byID)
	}
	if wg, ok := byID["Wireguard0"]; !ok || wg.LocalAddr != "10.8.0.2/24" || wg.Kind != "tun" || wg.KernelIface != "nwg0" {
		t.Fatalf("unexpected Wireguard0: %+v", wg)
	}
	if pr, ok := byID["Proxy0"]; !ok || pr.Kind != "proxy" || pr.KernelIface != "t2s0" || !pr.Connected || pr.Description != "DE VREALITY" {
		t.Fatalf("unexpected Proxy0: %+v", pr)
	}
}
