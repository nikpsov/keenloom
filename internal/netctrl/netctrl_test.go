package netctrl

import (
	"os"
	"path/filepath"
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
	inDNAT := strings.Index(script, "ensure_top_rule filter INPUT -i opkgtun1 -m conntrack --ctstate DNAT -m comment --comment KEENLOOM_qwdtt_s1 -j ACCEPT")
	inDNS := strings.Index(script, "ensure_top_rule filter INPUT -i opkgtun1 -p udp --dport 53")
	if inReject < 0 || inDNAT < 0 || inDNS < 0 || !(inReject < inDNAT && inDNAT < inDNS) {
		t.Fatalf("expected LIFO order INPUT REJECT < INPUT ctstate DNAT ACCEPT < INPUT DNS ACCEPT:\n%s", script)
	}
}

func TestRenderNetfilterHookCustomDNSAndPassthrough(t *testing.T) {
	tr := true
	fl := false

	// 1. SmartDNS на 127.0.0.1:5353 в режиме internet-only -> route_localnet + DNAT 127.0.0.1:5353 + ACCEPT 5353 выше REJECT
	s1 := RenderNetfilterHook([]ServerFirewallRule{
		{
			ID:           "qwdtt-smartdns",
			KernelIface:  "opkgtun5",
			Subnet:       "10.73.0.1/24",
			UDPPort:      56000,
			AccessMode:   "internet",
			DNSIntercept: &tr,
			DNSTarget:    "127.0.0.1:5353",
		},
	}, "/var/run/keenloom/netfilter.lock")

	for _, want := range []string{
		"flush_tag_chain nat PREROUTING KEENLOOM_qwdtt_smartdns",
		"/proc/sys/net/ipv4/conf/opkgtun5/route_localnet",
		"-j DNAT --to-destination 127.0.0.1:5353",
		"-i opkgtun5 -p udp --dport 5353 -m comment --comment KEENLOOM_qwdtt_smartdns -j ACCEPT",
		"-i opkgtun5 -d 127.0.0.1 -p udp --dport 5353 -m comment --comment KEENLOOM_qwdtt_smartdns -j ACCEPT",
	} {
		if !strings.Contains(s1, want) {
			t.Fatalf("expected %q in smartdns hook:\n%s", want, s1)
		}
	}

	// 2. Passthrough (DNSIntercept=false) -> без DNAT, но с очисткой старых PREROUTING правил
	s2 := RenderNetfilterHook([]ServerFirewallRule{
		{
			ID:           "qwdtt-pass",
			KernelIface:  "opkgtun6",
			Subnet:       "10.73.1.1/24",
			UDPPort:      56010,
			DNSIntercept: &fl,
		},
	}, "/var/run/keenloom/netfilter.lock")

	if !strings.Contains(s2, "flush_tag_chain nat PREROUTING KEENLOOM_qwdtt_pass") {
		t.Fatalf("expected flush_tag_chain in passthrough hook:\n%s", s2)
	}
	if strings.Contains(s2, "--to-destination") {
		t.Fatalf("passthrough hook must not emit DNAT rules:\n%s", s2)
	}
}

func TestRoutingSetRestore(t *testing.T) {
	dir := t.TempDir()
	plan := &RoutingFirewallPlan{Enabled: true, LANIfaces: []string{"br0"}, RedirBasePort: 17910}
	for i := 0; i <= inlineSetLimit; i++ {
		plan.RouteDstCIDRs = append(plan.RouteDstCIDRs, "8.8.8.0/24")
	}
	prepared, err := prepareRestoreFiles(plan, dir)
	if err != nil {
		t.Fatal(err)
	}
	script := RenderNetfilterHookComplete(nil, nil, prepared, "")
	data, err := os.ReadFile(filepath.Join(dir, "KL_ROUTE_NET.restore"))
	if err != nil || !strings.Contains(string(data), "add KL_ROUTE_NET_T 8.8.8.0/24") {
		t.Fatal(err)
	}
	if strings.Contains(script, "8.8.8.0/24") || !strings.Contains(script, "KL_ROUTE_NET.restore' || return 1") {
		t.Fatal("restore must check failure before swapping")
	}
}
