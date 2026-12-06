package netctrl

import (
	"strings"
	"testing"
)

func TestRenderNetfilterHook(t *testing.T) {
	script := RenderNetfilterHook([]ServerFirewallRule{
		{
			ID:            "mrtt-s1",
			KernelIface:   "opkgtun4",
			Subnet:        "10.77.66.1/24",
			UDPPort:       56000,
			ExtraUDPPorts: []int{56001},
			TCPPort:       56002,
		},
	}, "/var/run/keenloom/netfilter.lock")

	mustContain := []string{
		`[ "$type" = "ip6tables" ] && exit 0`,
		`xt_comment.ko`,
		`while ipt -t "$tbl" -D "$chain" "$@"; do :; done`,
		`ipt -t "$tbl" -I "$chain" 1 "$@"`,
		`--dport 56000`,
		`--dport 56001`,
		`--dport 56002`,
		`--dport 53 -m comment --comment KEENLOOM_mrtt_s1 -j DNAT --to-destination 10.77.66.1:53`,
		`-s 10.77.66.0/24 ! -o opkgtun4`,
		`MASQUERADE`,
		`TCPMSS --clamp-mss-to-pmtu`,
		`KEENLOOM_mrtt_s1`,
		`flock -w 5 9`,
	}
	for _, want := range mustContain {
		if !strings.Contains(script, want) {
			t.Fatalf("rendered hook missing %q:\n%s", want, script)
		}
	}
	for _, forbidden := range []string{"netstat", "head -1"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("rendered hook contains forbidden %q", forbidden)
		}
	}
}
