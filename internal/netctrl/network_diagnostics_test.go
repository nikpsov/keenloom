package netctrl

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWANBindDiagnostics(t *testing.T) {
	m := NewWANBindManager(WANBindDeps{ForceLinux: true, Output: func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "rule show":
			return "1097: from all oif eth30 lookup 1097\n1098: from all oif eth4 lookup 1098", nil
		case "route show table 1097 default":
			return "default via 192.0.2.1 dev eth3", nil
		default:
			return "", errors.New("ip failed")
		}
	}})
	m.slots["eth3"] = &wanBindSlot{table: 1097}
	m.slots["eth4"] = &wanBindSlot{table: 1098}
	if got := m.Diagnostics(); got != "wan_bind active=2 matching_rules=1 matching_defaults=1 unknown_defaults=1" {
		t.Fatal(got)
	}
}

func TestFirewallDiagnosticRecovery(t *testing.T) {
	m := NewFirewallManager("", "")
	m.applyFn = func(string, string, []ServerFirewallRule) error { return errors.New("private") }
	for range 2 {
		if m.SetRules("a", nil) == nil {
			t.Fatal("expected failure")
		}
	}
	m.applyFn = func(string, string, []ServerFirewallRule) error { return nil }
	if err := m.ClearOwner("a"); err != nil {
		t.Fatal(err)
	}
	if got := m.Diagnostics(); !strings.Contains(got, "last_apply=ok count=2") || !strings.Contains(got, "recovered=true") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
}
