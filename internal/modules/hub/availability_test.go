package hub

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func totals(v availabilityView) hourView {
	var total hourView
	for _, h := range v.Hours {
		total.Up += h.Up
		total.Observed += h.Observed
		total.Outages += h.Outages
	}
	return total
}

func TestAvailabilityTransitions(t *testing.T) {
	m := &Manager{}
	t0 := time.Unix(1700000100, 0)
	send := func(sec int) {
		m.setNodeRuntime("a", nodeRuntimeState{lastCheckin: t0.Add(time.Duration(sec) * time.Second)})
	}
	send(0)
	check := func(sec int, want hourView) {
		t.Helper()
		var view availabilityView
		strip := m.nodeRT["a"].history.snapshot(t0.Unix()+int64(sec), &view)
		if len(strip) != 24 || totals(view) != want {
			t.Fatalf("at %d: %s %+v, want %+v", sec, strip, totals(view), want)
		}
	}
	check(0, hourView{})
	check(150, hourView{150, 150, 0})
	send(150)
	check(301, hourView{301, 300, 1})
	send(360)
	m.setNodeRuntime("a", nodeRuntimeState{disconnectedAt: t0.Add(420 * time.Second)})
	check(600, hourView{420, 360, 1})
	send(660)
	check(720, hourView{480, 420, 1})
	check(720, hourView{480, 420, 1})
	check(720+2*86400, hourView{86220, 0, 0})
	check(0, hourView{})
}

func TestHistoryClockCorrection(t *testing.T) {
	start := time.Now()
	a := availability{origin: start.Add(-time.Minute)}
	stamp := a.timestamp(start)
	if got := a.timestamp(start.Add(10 * time.Second)); got != stamp+10 {
		t.Fatal(got)
	}
	a.advance(stamp)
	if a.timestamp(start.Add(-time.Second)) != stamp {
		t.Fatal("late packet moved cursor back")
	}
}

func TestAvailabilityAPI(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Save(Config{Role: RoleHub, Hub: &HubConfig{Nodes: []HubNode{{ID: "x", Enabled: true}}}}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{store: store}
	m.setNodeRuntime("x", nodeRuntimeState{lastCheckin: time.Now().Add(-time.Minute)})
	h := &apiHandlers{mgr: m}
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("id", "x")
	w := httptest.NewRecorder()
	h.Availability(w, req)
	var view availabilityView
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || totals(view).Up < 60 || !strings.Contains(m.nodeAvailability("x", nil), "+") {
		t.Fatal(w.Body.String())
	}
	req.SetPathValue("id", "unknown")
	w = httptest.NewRecorder()
	h.Availability(w, req)
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestServiceIdentity(t *testing.T) {
	prior := []NodeService{{ID: "s-one"}, {ID: "s-two"}}
	next := []NodeService{{ID: "s-two", Name: "rename"}, {ID: "s-two"}, {ID: "foreign"}}
	serviceIDs(next, prior)
	if next[0].ID != "s-two" || next[1].ID == next[0].ID || next[2].ID == "foreign" {
		t.Fatal(next)
	}
}

func BenchmarkHubHistory15Nodes(b *testing.B) {
	var histories [15]availability
	now := time.Now().Unix()
	for i := range histories {
		histories[i].advance(now)
		histories[i].deadline = now + 150
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range histories {
			histories[j].snapshot(now+int64(i), nil)
		}
	}
}
