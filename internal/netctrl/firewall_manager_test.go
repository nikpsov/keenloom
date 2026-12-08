package netctrl

import (
	"testing"
)

func TestFirewallManagerMultiOwner(t *testing.T) {
	var applied [][]ServerFirewallRule
	fm := NewFirewallManager("/tmp/hook.sh", "/tmp/hook.lock")
	fm.applyFn = func(_, _ string, rules []ServerFirewallRule) error {
		cp := make([]ServerFirewallRule, len(rules))
		copy(cp, rules)
		applied = append(applied, cp)
		return nil
	}

	if err := fm.SetRules("vk-turn", []ServerFirewallRule{{ID: "mrtt-s1", UDPPort: 56000}}); err != nil {
		t.Fatal(err)
	}
	if err := fm.SetRules("sing-box", []ServerFirewallRule{{ID: "sb-1", TCPPort: 1080}}); err != nil {
		t.Fatal(err)
	}

	all := fm.AllRules()
	if len(all) != 2 || all[0].ID != "sb-1" || all[1].ID != "mrtt-s1" {
		t.Fatalf("expected sorted rules [sb-1, mrtt-s1], got %+v", all)
	}

	if err := fm.ClearOwner("vk-turn"); err != nil {
		t.Fatal(err)
	}
	all = fm.AllRules()
	if len(all) != 1 || all[0].ID != "sb-1" {
		t.Fatalf("expected only sing-box rule remaining, got %+v", all)
	}
	if len(applied) != 3 {
		t.Fatalf("expected 3 apply calls, got %d", len(applied))
	}
}
