package api

import (
	"net"
	"testing"
)

func TestUpdateConnectionFilter(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags net.Flags
		label string
		want  bool
	}{
		{"br0", net.FlagUp, "", false},
		{"eth2.1", net.FlagUp, "", false},
		{"eth2.2", net.FlagUp, "ISP", true},
		{"dummy0", 0, "", false},
		{"ezcfg0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"qmi_br0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"qmi_br0", net.FlagUp, "QMI", false},
		{"wwan0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"wwan0", net.FlagUp | net.FlagPointToPoint, "LTE", true},
		{"rmnet0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"sit0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"ip6tnl0", net.FlagUp | net.FlagPointToPoint, "", false},
		{"t2s0", net.FlagUp | net.FlagPointToPoint, "DE VREALITY", true},
		{"nwg0", net.FlagUp, "VPN", true},
		{"tun0", net.FlagUp | net.FlagPointToPoint, "", true},
		{"tun1", net.FlagPointToPoint, "VPN", false},
		{"lo", net.FlagUp | net.FlagLoopback, "loopback", false},
	} {
		if isUpdateConnection(net.Interface{Name: tc.name, Flags: tc.flags}, tc.label) != tc.want {
			t.Errorf("%s: want visible=%t", tc.name, tc.want)
		}
	}
}

func TestUpdateInterfacesOwnedFirst(t *testing.T) {
	ifaces := []net.Interface{{Name: "nwg0"}, {Name: "opkgtun5"}, {Name: "opkgtun0"}, {Name: "nwg5"}}
	sortUpdateInterfaces(ifaces, map[string]string{
		"nwg0": "ISP", "opkgtun5": "kl-ts // qWDTT",
		"opkgtun0": "awgm fakeip-tun", "nwg5": "kl-hub // hub",
	})
	for i, want := range []string{"nwg5", "opkgtun5", "nwg0", "opkgtun0"} {
		if ifaces[i].Name != want {
			t.Fatalf("position %d: got %s, want %s", i, ifaces[i].Name, want)
		}
	}
}
