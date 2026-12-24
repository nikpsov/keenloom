package ndms

import (
	"net/netip"
	"slices"
	"testing"
)

func TestParseNDNSRelays(t *testing.T) {
	raw := []byte(`{
		"booked": "myhome",
		"domain": "keenetic.pro",
		"ttp": {
			"tunnel": [
				{"target": "relay1.keenetic.cloud:443", "target-remote": "185.162.93.10:443"},
				{"target": "RELAY2.KEENETIC.CLOUD", "target-remote": "91.92.241.5"}
			]
		}
	}`)
	ips, doms := parseNDNSRelays(raw)
	wantIPs := []netip.Addr{netip.MustParseAddr("185.162.93.10"), netip.MustParseAddr("91.92.241.5")}
	wantDoms := []string{"relay1.keenetic.cloud", "relay2.keenetic.cloud"}
	if !slices.Equal(ips, wantIPs) {
		t.Fatalf("ips = %v, want %v", ips, wantIPs)
	}
	if !slices.Equal(doms, wantDoms) {
		t.Fatalf("doms = %v, want %v", doms, wantDoms)
	}
}

func TestParseCloudTargetIPs(t *testing.T) {
	raw := []byte(`{
		"target-host": "95.213.212.11:443",
		"target-list": ["87.228.71.12:443", "178.250.154.13, 37.0.127.14"]
	}`)
	ips := parseCloudTargetIPs(raw)
	want := []netip.Addr{
		netip.MustParseAddr("95.213.212.11"),
		netip.MustParseAddr("87.228.71.12"),
		netip.MustParseAddr("178.250.154.13"),
		netip.MustParseAddr("37.0.127.14"),
	}
	if !slices.Equal(ips, want) {
		t.Fatalf("ips = %v, want %v", ips, want)
	}
}
