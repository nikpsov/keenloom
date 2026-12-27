package ndms

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRouteReconciliationPartialFailure(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Parse string }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if fail.Load() && !strings.Contains(payload.Parse, "192.0.2.2 ") {
			fmt.Fprint(w, `{"status":"error","message":"argument parse error."}`)
			return
		}
		fmt.Fprint(w, "{}")
	}))
	defer srv.Close()
	mgr := NewOpkgTunManager(NewClient(ClientOptions{BaseURL: srv.URL + "/rci"}), nil)
	wanted := []string{"192.0.2.2/32", "192.0.2.3/32"}
	applied := []string{"192.0.2.1/32"}
	if kept, err := mgr.ReconcileRoutes(t.Context(), "Wireguard5", []string{"invalid"}, applied); err == nil || !slices.Equal(kept, applied) || len(mgr.RouteFailures()) != 0 {
		t.Fatal("invalid plan changed old routes")
	}
	for range 2 {
		next, err := mgr.ReconcileRoutes(t.Context(), "Wireguard5", wanted, applied)
		if err == nil || !strings.Contains(err.Error(), "remove route") || !strings.Contains(err.Error(), "add route") || !slices.Equal(next, []string{"192.0.2.1/32", "192.0.2.2/32"}) {
			t.Fatal(next, err)
		}
		applied = next
	}
	fail.Store(false)
	next, err := mgr.ReconcileRoutes(t.Context(), "Wireguard5", wanted, applied)
	if err != nil || !slices.Equal(next, wanted) {
		t.Fatal(next, err)
	}
	lines := mgr.RouteFailures()
	if len(lines) != 2 {
		t.Fatal(lines)
	}
	for _, line := range lines {
		if !strings.Contains(line, "count=2") || !strings.Contains(line, "reason=argument_parse_error recovered=true") || strings.Contains(line, "192.0.") {
			t.Fatal(line)
		}
	}
	for i := range 40 {
		mgr.routeErrors.record("add", "test", fmt.Sprint(i), fmt.Errorf("private"))
	}
	if len(mgr.RouteFailures()) != 32 {
		t.Fatal("unbounded history")
	}
}

func TestRouteSnapshot(t *testing.T) {
	plans := []RoutePlan{{Interface: "nwg5", Desired: []string{"10.0.0.1/32", "192.0.2.0/24", "10.0.0.2/32"}, Applied: []string{"10.0.0.3/32"}}}
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		var table strings.Builder
		table.WriteString("Iface Destination Gateway Flags RefCnt Use Metric Mask\n")
		row := func(name string, ip, mask []byte) {
			fmt.Fprintf(&table, "%s %08X 0 0001 0 0 0 %08X\n", name, order.Uint32(ip), order.Uint32(mask))
		}
		for range 2 {
			row("nwg5", []byte{10, 0, 0, 1}, []byte{255, 255, 255, 255})
		}
		row("eth1", []byte{192, 0, 2, 0}, []byte{255, 255, 255, 0})
		row("nwg5", []byte{10, 0, 0, 3}, []byte{255, 255, 255, 255})
		lines := compareRoutes(strings.NewReader(table.String()), plans, order)
		line := lines[0]
		if len(lines) != 5 || !strings.Contains(lines[1], "duplicate net-1/32") || !strings.Contains(lines[2], "other_interface net-2/24") || !strings.Contains(lines[3], "actual=none") || !strings.Contains(lines[4], "stale net-4/32") {
			t.Fatal(lines)
		}
		for _, secret := range []string{"nwg5", "eth1", "10.0.", "192.0."} {
			if strings.Contains(strings.Join(lines, " "), secret) {
				t.Fatal(lines)
			}
		}
		if !strings.Contains(line, "expected=3 matched=1 missing=1 other_interface=1 duplicates=1 stale=1") || strings.Contains(line, "10.0.") {
			t.Fatal(line)
		}
	}
	if !strings.Contains(compareRoutes(strings.NewReader("Iface\nbad"), plans, binary.NativeEndian)[0], "incomplete") {
		t.Fatal("truncated table")
	}
}

func TestRouteDetailLimit(t *testing.T) {
	p := RoutePlan{Interface: "private"}
	for i := 1; i <= 20; i++ {
		p.Desired = append(p.Desired, fmt.Sprintf("192.0.2.%d/32", i))
	}
	lines := compareRoutes(strings.NewReader("Iface Destination\n"), []RoutePlan{p}, binary.NativeEndian)
	if len(lines) != 18 || lines[17] != "routes#1 omitted=4" {
		t.Fatal(lines)
	}
}
