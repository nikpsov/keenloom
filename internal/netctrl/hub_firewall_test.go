package netctrl

import (
	"strings"
	"testing"
)

func TestRenderNetfilterHookAllWithHub(t *testing.T) {
	srvRules := []ServerFirewallRule{
		{ID: "srv1", KernelIface: "opkgtun5", Subnet: "10.77.66.1/24", UDPPort: 56000, AccessMode: "full"},
	}
	hubRules := []HubFirewallRule{
		{
			ID:                "hub_wg",
			KernelIface:       "nwg5",
			Role:              "hub",
			HubSubnet:         "10.188.0.0/24",
			UDPPort:           51820,
			ControlPort:       9443,
			LocalSubnets:      []string{"192.168.10.0/24"},
			RemoteSubnets:     []string{"192.168.9.0/24"},
			AllowSpokeToSpoke: true,
			ForwardPeers: []HubPeerForwardRule{
				{Subnets: []string{"192.168.9.0/24"}, Profile: "bidirectional", AllowSpokeToSpoke: true},
				{Subnets: []string{"192.168.20.0/24"}, Profile: "bidirectional", AllowSpokeToSpoke: true},
			},
		},
	}

	script := RenderNetfilterHookAll(srvRules, hubRules, "")
	checks := []string{
		`grep -F -- "--comment $tag"`,
		"ensure_top_rule filter INPUT -p udp --dport 56000 -m comment --comment KEENLOOM_srv1 -j ACCEPT",
		"ensure_top_rule filter INPUT -p udp --dport 51820 -m comment --comment KEENLOOM_HUB_hub_wg -j ACCEPT",
		"ensure_top_rule filter INPUT -i nwg5 -p tcp --dport 9443 -m comment --comment KEENLOOM_HUB_hub_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD ! -i nwg5 -d 10.188.0.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_hub_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD -i nwg5 -s 192.168.9.0/24 -d 192.168.10.0/24 -m comment --comment KEENLOOM_HUB_hub_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD -i nwg5 -o nwg5 -s 192.168.9.0/24 -d 192.168.20.0/24 -m comment --comment KEENLOOM_HUB_hub_wg -j ACCEPT",
		"ensure_top_rule nat POSTROUTING -s 192.168.10.0/24 -d 192.168.9.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_hub_wg -j RETURN",
		"ensure_top_rule nat POSTROUTING -d 10.188.0.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_hub_wg -j MASQUERADE",
		"ensure_top_rule mangle FORWARD -i nwg5 -p tcp --tcp-flags SYN,RST SYN -m comment --comment KEENLOOM_HUB_hub_wg -j TCPMSS --clamp-mss-to-pmtu",
	}
	for _, want := range checks {
		if !strings.Contains(script, want) {
			t.Errorf("missing expected rule:\n%s\nin script:\n%s", want, script)
		}
	}

	// Проверяем LIFO-порядок: REJECT должен стоять в скрипте РАНЬШЕ, чем ACCEPT (чтобы оказаться НИЖЕ в цепочке).
	rejIdx := strings.Index(script, "ensure_top_rule filter FORWARD -i nwg5 -m comment --comment KEENLOOM_HUB_hub_wg -j REJECT")
	accIdx := strings.Index(script, "ensure_top_rule filter FORWARD -i nwg5 -s 192.168.9.0/24 -d 192.168.10.0/24")
	if rejIdx < 0 || accIdx < 0 || rejIdx > accIdx {
		t.Fatalf("LIFO order broken: reject=%d accept=%d", rejIdx, accIdx)
	}
}

func TestFirewallManagerHubOwners(t *testing.T) {
	var lastSrv []ServerFirewallRule
	var lastHub []HubFirewallRule
	fm := NewFirewallManager("", "")
	fm.applyAllFn = func(_, _ string, rules []ServerFirewallRule, hubRules []HubFirewallRule) error {
		lastSrv = rules
		lastHub = hubRules
		return nil
	}

	if err := fm.SetRules("vk-turn", []ServerFirewallRule{{ID: "s1"}}); err != nil {
		t.Fatal(err)
	}
	if err := fm.SetHubRules("hub", []HubFirewallRule{{ID: "h1"}}); err != nil {
		t.Fatal(err)
	}
	if len(lastSrv) != 1 || len(lastHub) != 1 {
		t.Fatalf("want 1 srv & 1 hub, got %d & %d", len(lastSrv), len(lastHub))
	}
	if err := fm.ClearOwner("hub"); err != nil {
		t.Fatal(err)
	}
	if len(lastSrv) != 1 || len(lastHub) != 0 {
		t.Fatalf("after ClearOwner(hub): want 1 srv & 0 hub, got %d & %d", len(lastSrv), len(lastHub))
	}
}

func TestRenderNetfilterHookHubNetmap(t *testing.T) {
	spokeRule := HubFirewallRule{
		ID:                "spoke",
		KernelIface:       "nwg5",
		Role:              "spoke",
		HubSubnet:         "10.188.0.1/32",
		LocalSubnets:      []string{"192.168.1.0/24"},
		RemoteSubnets:     []string{"192.168.1.0/24", "10.188.1.0/24"},
		AllowHubToSpoke:   true,
		NetmapRealCIDR:    "192.168.1.0/24",
		NetmapVirtualCIDR: "192.168.109.0/24",
	}
	hubRule := HubFirewallRule{
		ID:                "wg",
		KernelIface:       "nwg5",
		Role:              "hub",
		HubSubnet:         "10.188.0.1/24",
		LocalSubnets:      []string{"192.168.1.0/24"},
		MasqueradeToCIDRs: []string{"192.168.109.0/24"},
	}

	script := RenderNetfilterHookAll(nil, []HubFirewallRule{spokeRule, hubRule}, "")
	wants := []string{
		`insmod "/lib/modules/${KVER}/xt_NETMAP.ko"`,
		"ensure_top_rule nat PREROUTING -i nwg5 -d 192.168.109.0/24 -m comment --comment KEENLOOM_HUB_spoke -j NETMAP --to 192.168.1.0/24",
		"ensure_top_rule nat POSTROUTING -o nwg5 -s 192.168.1.0/24 -m comment --comment KEENLOOM_HUB_spoke -j NETMAP --to 192.168.109.0/24",
		"ensure_top_rule nat POSTROUTING -d 192.168.109.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
	}
	for _, want := range wants {
		if !strings.Contains(script, want) {
			t.Errorf("missing expected NETMAP rule:\n%s", want)
		}
	}
	if strings.Contains(script, "-s 192.168.1.0/24 -d 192.168.1.0/24") {
		t.Errorf("unexpected self-loop NAT RETURN rule in script:\n%s", script)
	}
}

func TestRenderNetfilterHookHubClientPeers(t *testing.T) {
	hubRule := HubFirewallRule{
		ID:               "wg",
		KernelIface:      "nwg5",
		Role:             "hub",
		HubSubnet:        "10.100.0.1/24",
		PortalIP:         "10.100.0.254",
		PortalListenPort: 7780,
		LocalSubnets:     []string{"192.168.1.0/24"},
		ClientPeers: []HubClientPeerRule{
			{
				TunnelIP:      "10.100.0.5",
				AllowHubLAN:   true,
				RemoteSubnets: []string{"192.168.2.0/24"},
				AllowNodes:    true,
			},
			{
				TunnelIP:      "10.100.0.6",
				AllowHubLAN:   true,
				AllowNodes:    true,
				AllowInternet: true,
			},
			{
				TunnelIP:      "10.100.0.7",
				AllowInternet: true,
				InternetOnly:  true,
			},
		},
	}

	script := RenderNetfilterHookAll(nil, []HubFirewallRule{hubRule}, "")
	wants := []string{
		"ensure_top_rule filter INPUT -m conntrack --ctstate DNAT -p tcp --dport 7780 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule nat PREROUTING -d 10.100.0.254/32 -p tcp --dport 80 -m comment --comment KEENLOOM_HUB_wg -j REDIRECT --to-ports 7780",
		"ensure_top_rule filter FORWARD -i nwg5 -s 10.100.0.5/32 -d 192.168.1.0/24 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD -i nwg5 -o nwg5 -s 10.100.0.5/32 -d 10.100.0.0/24 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD -i nwg5 -o nwg5 -s 10.100.0.5/32 -d 192.168.2.0/24 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule nat POSTROUTING -s 10.100.0.5/32 -d 192.168.1.0/24 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
		"ensure_top_rule nat POSTROUTING -s 10.100.0.5/32 -d 192.168.2.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
		"ensure_top_rule filter FORWARD -i nwg5 -s 10.100.0.6/32 ! -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule nat POSTROUTING -s 10.100.0.6/32 ! -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
		"ensure_top_rule filter FORWARD -i nwg5 -s 10.100.0.7/32 -d 192.168.0.0/16 -m comment --comment KEENLOOM_HUB_wg -j REJECT",
		"ensure_top_rule filter INPUT -i nwg5 -s 10.100.0.7/32 -m comment --comment KEENLOOM_HUB_wg -j REJECT",
		"ensure_top_rule filter INPUT -i nwg5 -s 10.100.0.7/32 -m conntrack --ctstate DNAT -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule filter INPUT -i nwg5 -s 10.100.0.7/32 -p tcp --dport 7780 -m comment --comment KEENLOOM_HUB_wg -j REJECT",
		"ensure_top_rule filter INPUT -i nwg5 -s 10.100.0.7/32 -p udp --dport 53 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
	}
	for _, want := range wants {
		if !strings.Contains(script, want) {
			t.Errorf("missing expected client peer rule:\n%s\nin script:\n%s", want, script)
		}
	}
}

func TestRenderNetfilterHookVKTurnFullAccessToHub(t *testing.T) {
	srvRules := []ServerFirewallRule{
		{ID: "srv_full", KernelIface: "opkgtun5", Subnet: "10.77.66.1/24", AccessMode: "full", NATOutIface: "eth3"},
		{ID: "srv_inet", KernelIface: "opkgtun6", Subnet: "10.77.67.1/24", AccessMode: "internet"},
	}
	hubRules := []HubFirewallRule{
		{
			ID:                "wg",
			KernelIface:       "nwg5",
			Role:              "hub",
			HubSubnet:         "10.100.0.1/24",
			LocalSubnets:      []string{"192.168.1.0/24"},
			AllowSpokeToSpoke: true,
			ForwardPeers: []HubPeerForwardRule{
				{TunnelIP: "10.100.0.2", Subnets: []string{"192.168.2.0/24"}, Profile: "bidirectional", AllowSpokeToSpoke: true},
				{TunnelIP: "10.100.0.3", Subnets: []string{"192.168.3.0/24"}, Profile: "bidirectional", AllowSpokeToSpoke: true},
			},
		},
	}

	script := RenderNetfilterHookAll(srvRules, hubRules, "")
	wants := []string{
		"ensure_top_rule filter FORWARD -i opkgtun5 -d 192.168.2.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule nat POSTROUTING -s 10.77.66.0/24 -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
		"ensure_top_rule filter FORWARD -i nwg5 -s 10.100.0.2/32 -d 192.168.1.0/24 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule filter FORWARD -i nwg5 -o nwg5 -s 10.100.0.2/32 -d 192.168.3.0/24 -m comment --comment KEENLOOM_HUB_wg -j ACCEPT",
		"ensure_top_rule nat POSTROUTING -s 10.100.0.2/32 -o nwg5 -m comment --comment KEENLOOM_HUB_wg -j MASQUERADE",
	}
	for _, want := range wants {
		if !strings.Contains(script, want) {
			t.Errorf("missing expected VK TURN full-access Hub rule:\n%s\nin script:\n%s", want, script)
		}
	}
	if strings.Contains(script, "-i opkgtun6 -d 192.168.2.0/24 -o nwg5") {
		t.Errorf("internet-only VK TURN server must NOT get access to Hub node subnets")
	}
}
