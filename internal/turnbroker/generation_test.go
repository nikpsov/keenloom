package turnbroker

import (
	"context"
	"github.com/nikpsov/keenloom/internal/accounts"
	"testing"
	"time"
)

func TestReusedIDRejectsOldLease(t *testing.T) {
	v, e := accounts.NewVault(t.TempDir(), t.TempDir()+"/key")
	if e != nil {
		t.Fatal(e)
	}
	a, e := v.Save("", "A", accounts.AccountSecret{Transport: "vk", Token: "old"})
	if e != nil {
		t.Fatal(e)
	}
	b := NewBroker(v, nil, nil)
	b.cache[a.ID] = cachedLease{TURNLease{Username: "previous", ExpiresAt: time.Now().Add(time.Minute)}, v.Generation(a.ID)}
	if e = v.Delete(a.ID); e != nil {
		t.Fatal(e)
	}
	next, e := v.Save("", "B", accounts.AccountSecret{Transport: "vk", Token: "new"})
	if e != nil {
		t.Fatal(e)
	}
	if next.ID != a.ID {
		t.Skip("ID not reused")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, e := b.AcquireForAccount(ctx, next.ID, false)
	if got.Username == "previous" || e == nil {
		t.Fatal("stale lease")
	}
}

func TestBoundTeamsReusesClientAndBudget(t *testing.T) {
	b := NewBroker(nil, nil, nil)
	opts := BindOptions{Interface: "wan0", DNSServers: []string{"192.0.2.1"}}
	a := b.teamsFor(opts)
	if a != b.teamsFor(opts) {
		t.Fatal("cache lost")
	}
	opts.DNSServers = []string{"192.0.2.2"}
	other := b.teamsFor(opts)
	if a == other || other.teamsBudget != b.teams.teamsBudget {
		t.Fatal("incorrect route or budget")
	}
	a.lockedUntil = time.Now().Add(time.Minute)
	if _, err := other.FetchTURN(t.Context(), true); err == nil {
		t.Fatal("limit lost")
	}
}
