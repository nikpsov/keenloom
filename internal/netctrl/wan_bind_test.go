package netctrl

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/nikpsov/keenloom/internal/ndms"
)

func TestWANBindManagerLifecycle(t *testing.T) {
	var cmds []string
	var rulesOut string
	var rpfCalls []string

	mgr := NewWANBindManager(WANBindDeps{
		ForceLinux: true,
		Run: func(_ context.Context, name string, args ...string) error {
			line := name + " " + strings.Join(args, " ")
			cmds = append(cmds, line)
			if len(args) >= 8 && args[0] == "rule" && args[1] == "add" {
				rulesOut += args[7] + ":\tfrom all oif " + args[3] + " lookup " + args[5] + "\n"
			}
			return nil
		},
		Output: func(_ context.Context, _ string, _ ...string) (string, error) {
			return rulesOut, nil
		},
		EnsureRPFilter: func(iface string) {
			rpfCalls = append(rpfCalls, iface)
		},
	})

	ctx := context.Background()
	wan := ndms.WANInfo{
		ID:         "UsbLte0",
		SystemName: "eth3",
		Address:    "10.12.0.5",
		Gateway:    "10.12.0.1",
		Connected:  true,
	}

	sys, err := mgr.Acquire(ctx, "inst-1", wan)
	if err != nil {
		t.Fatalf("Acquire inst-1: %v", err)
	}
	if sys != "eth3" {
		t.Fatalf("got sys=%q, want eth3", sys)
	}
	if len(rpfCalls) != 1 || rpfCalls[0] != "eth3" {
		t.Fatalf("unexpected rp_filter calls: %v", rpfCalls)
	}

	// Второй инстанс на том же WAN должен переиспользовать таблицу 1097 и не дублировать ip rule.
	if _, err := mgr.Acquire(ctx, "inst-2", wan); err != nil {
		t.Fatalf("Acquire inst-2: %v", err)
	}
	addCount := 0
	for _, c := range cmds {
		if strings.Contains(c, "ip rule add oif eth3 lookup 1097 pref 1097") {
			addCount++
		}
	}
	if addCount != 1 {
		t.Fatalf("expected 1 ip rule add, got %d (cmds=%v)", addCount, cmds)
	}

	// Снятие первого инстанса НЕ должно удалять таблицу.
	mgr.Release(ctx, "inst-1")
	for _, c := range cmds {
		if strings.Contains(c, "ip rule del") {
			t.Fatalf("unexpected ip rule del while inst-2 still holds ref: %v", cmds)
		}
	}

	// Снятие последнего инстанса удаляет правило и таблицу.
	mgr.Release(ctx, "inst-2")
	var sawDel, sawRouteDel bool
	for _, c := range cmds {
		if c == "ip rule del oif eth3 lookup 1097 pref 1097" {
			sawDel = true
		}
		if c == "ip route del default dev eth3 table 1097 proto 242" {
			sawRouteDel = true
		}
	}
	if !sawDel || !sawRouteDel {
		t.Fatalf("expected rule and route deletion on last Release, got cmds=%v", cmds)
	}
}

func TestWANBindManagerRefreshByNDMSID(t *testing.T) {
	var cmds []string
	mgr := NewWANBindManager(WANBindDeps{
		ForceLinux: true,
		Run: func(_ context.Context, name string, args ...string) error {
			cmds = append(cmds, name+" "+strings.Join(args, " "))
			return nil
		},
		Output: func(_ context.Context, _ string, _ ...string) (string, error) {
			if len(cmds) == 0 {
				return "", nil
			}
			return "1097:\tfrom all oif eth3 lookup 1097\n", nil
		},
		EnsureRPFilter: func(string) {},
	})

	ctx := context.Background()
	_, err := mgr.Acquire(ctx, "inst-1", ndms.WANInfo{
		ID:         "UsbLte0",
		SystemName: "eth3",
		Address:    "10.12.0.5",
		Gateway:    "10.12.0.1",
		Connected:  true,
	})
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	cmds = nil

	mgr.RefreshByNDMSID(ctx, "UsbLte0", func(context.Context, string) (ndms.WANInfo, bool, error) {
		return ndms.WANInfo{
			ID:         "UsbLte0",
			SystemName: "eth3",
			Address:    "10.12.0.99",
			Gateway:    "10.12.0.2",
			Connected:  true,
		}, true, nil
	})
	if len(cmds) != 1 || cmds[0] != "ip route replace default via 10.12.0.2 dev eth3 src 10.12.0.99 table 1097 proto 242" {
		t.Fatalf("unexpected refresh cmds: %v", cmds)
	}
}

func TestWANBindManagerResolvesLogicalNDMSName(t *testing.T) {
	var cmds []string
	mgr := NewWANBindManager(WANBindDeps{
		ForceLinux: true,
		Run: func(_ context.Context, name string, args ...string) error {
			cmds = append(cmds, name+" "+strings.Join(args, " "))
			return nil
		},
		Output: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "", nil
		},
		EnsureRPFilter: func(string) {},
		ResolveIface: func(sysName, ipAddr string) string {
			if sysName == "UsbQmi0" && ipAddr == "100.80.75.154" {
				return "wwan0"
			}
			return sysName
		},
	})

	sys, err := mgr.Acquire(context.Background(), "inst-1", ndms.WANInfo{
		ID:         "UsbQmi0",
		SystemName: "UsbQmi0",
		Address:    "100.80.75.154",
		Connected:  true,
	})
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if sys != "wwan0" {
		t.Fatalf("got sys=%q, want wwan0", sys)
	}
	if len(cmds) < 2 || cmds[0] != "ip route replace default dev wwan0 src 100.80.75.154 table 1097 proto 242" {
		t.Fatalf("unexpected cmds: %v", cmds)
	}
}

func TestRefreshEventsMergesBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewWANBindManager(WANBindDeps{})
		m.slots["eth1"] = &wanBindSlot{ndmsID: "UsbLte0"}
		events := []ndms.Event{{ID: "UsbLte0", Type: "iflayerchanged"}, {ID: "UsbLte0", Type: "ifipchanged"}}
		calls := 0
		hold := make(chan struct{})
		fetch := func(context.Context, string) (ndms.WANInfo, bool, error) {
			calls++
			<-hold
			return ndms.WANInfo{}, false, nil
		}
		m.RefreshEvents(t.Context(), []ndms.Event{{ID: "UsbLte0", Type: "ifdestroyed"}, {ID: "Wireguard5", Type: "ifipchanged"}}, fetch)
		synctest.Wait()
		if calls != 0 {
			t.Fatal(calls)
		}
		m.RefreshEvents(t.Context(), events, fetch)
		synctest.Wait()
		for range 20 {
			m.RefreshEvents(t.Context(), events, fetch)
		}
		synctest.Wait()
		if calls != 1 {
			t.Fatal(calls)
		}
		close(hold)
		synctest.Wait()
		if calls != 2 {
			t.Fatal(calls)
		}
	})
}

func TestWANBindCleanupOwnership(t *testing.T) {
	const rules = "1097: from all lookup 2000\n1098: from all oif eth1 lookup 1098\n1099: from all oif eth2 lookup 1099\n1100: from all oif eth3 lookup 1100\n1113: from all oif eth4 lookup 1113"
	for _, tc := range []struct{ name, routes, want string }{
		{"foreign", "default dev eth1 table 1098 proto static\ndefault dev eth9 table 1099 proto 242\ndefault dev eth4 table 1113 proto 242", ""},
		{"owned", "default via 10.1.1.1 dev eth3 table 1100 proto 242\n10.0.0.0/8 dev eth5 table 1100 proto static", "rule del oif eth3 lookup 1100 pref 1100\nroute del default dev eth3 table 1100 proto 242"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			m := NewWANBindManager(WANBindDeps{ForceLinux: true,
				Run: func(_ context.Context, _ string, a ...string) error {
					got = append(got, strings.Join(a, " "))
					return nil
				},
				Output: func(_ context.Context, _ string, a ...string) (string, error) {
					if a[0] == "rule" {
						return rules, nil
					}
					return tc.routes, nil
				},
			})
			m.CleanupAll(t.Context())
			if strings.Join(got, "\n") != tc.want {
				t.Fatalf("cleanup: %v", got)
			}
		})
	}
}

func TestWANBindSkipsOccupiedTables(t *testing.T) {
	m := NewWANBindManager(WANBindDeps{ForceLinux: true, Output: func(_ context.Context, _ string, a ...string) (string, error) {
		if a[0] == "rule" {
			return "1097: from all lookup 1098", nil
		}
		return "default dev eth2 table 1099 proto static", nil
	}})
	if n, err := m.allocTableLocked(t.Context()); err != nil || n != 1100 {
		t.Fatalf("table=%d err=%v", n, err)
	}
}
