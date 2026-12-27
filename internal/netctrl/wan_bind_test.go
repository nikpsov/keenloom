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
	var sawDel, sawFlush bool
	for _, c := range cmds {
		if c == "ip rule del oif eth3 lookup 1097 pref 1097" {
			sawDel = true
		}
		if c == "ip route flush table 1097" {
			sawFlush = true
		}
	}
	if !sawDel || !sawFlush {
		t.Fatalf("expected del and flush on last Release, got cmds=%v", cmds)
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
	if len(cmds) != 1 || cmds[0] != "ip route replace default via 10.12.0.2 dev eth3 src 10.12.0.99 table 1097" {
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
	if len(cmds) < 2 || cmds[0] != "ip route replace default dev wwan0 src 100.80.75.154 table 1097" {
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
