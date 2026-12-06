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

func TestRenderNetfilterHookInternetOnlyIsolationOrder(t *testing.T) {
	script := RenderNetfilterHook([]ServerFirewallRule{
		{
			ID:          "qwdtt-s1",
			KernelIface: "opkgtun1",
			Subnet:      "10.77.66.1/24",
			UDPPort:     56100,
			AccessMode:  "internet",
		},
	}, "/var/run/keenloom/netfilter.lock")

	fwdAccept := strings.Index(script, "ensure_top_rule filter FORWARD -i opkgtun1 -m comment")
	fwdReject := strings.Index(script, "ensure_top_rule filter FORWARD -i opkgtun1 -d 192.168.0.0/16")
	fwdDNS := strings.Index(script, "ensure_top_rule filter FORWARD -i opkgtun1 -p udp --dport 53")
	if fwdAccept < 0 || fwdReject < 0 || fwdDNS < 0 || !(fwdAccept < fwdReject && fwdReject < fwdDNS) {
		t.Fatalf("expected LIFO order ACCEPT < REJECT < DNS ACCEPT in FORWARD:\n%s", script)
	}

	inReject := strings.Index(script, "ensure_top_rule filter INPUT -i opkgtun1 -m comment --comment KEENLOOM_qwdtt_s1 -j REJECT")
	inDNS := strings.Index(script, "ensure_top_rule filter INPUT -i opkgtun1 -p udp --dport 53")
	if inReject < 0 || inDNS < 0 || !(inReject < inDNS) {
		t.Fatalf("expected LIFO order INPUT REJECT < INPUT DNS ACCEPT:\n%s", script)
	}
}
