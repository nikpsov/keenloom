package instances

import (
	"context"
	"errors"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/ndms"
	"testing"
	"testing/synctest"
	"time"
)

func TestAutoSurvivesRequestCancellation(t *testing.T) {
	s, e := NewStore(t.TempDir() + "/i.json")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Save(engines.Instance{ID: "c1", Engine: "qwdtt", Role: engines.RoleClient, BindWAN: "UsbLte0", ActivationMode: engines.ActivationAuto, Enabled: true})
	if e != nil {
		t.Fatal(e)
	}
	synctest.Test(t, func(t *testing.T) {
		n := 0
		m := &Manager{store: s, listWANsFn: func(context.Context) ([]ndms.WANInfo, error) { n++; return nil, errors.New("mock") }}
		ctx, cancel := context.WithCancel(context.Background())
		m.StartAutoFailover(ctx)
		cancel()
		synctest.Wait()
		m.StartAutoFailover(context.Background())
		time.Sleep(time.Minute)
		synctest.Wait()
		if n != 4 {
			t.Errorf("checks %d", n)
		}
		m.stopAutoFailoverLoop()
		synctest.Wait()
		m.StartAutoFailover(context.Background())
		time.Sleep(time.Minute)
		synctest.Wait()
		if n != 8 {
			t.Errorf("after restart %d", n)
		}
		m.stopAutoFailoverLoop()
	})
}

func TestConcurrentAddUser(t *testing.T) {
	s, e := NewStore(t.TempDir() + "/i.json")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Save(engines.Instance{ID: "s1", Role: engines.RoleServer, Engine: "mrtt"})
	if e != nil {
		t.Fatal(e)
	}
	m := &Manager{store: s}
	done := make(chan error, 16)
	start := make(chan bool)
	for i := 0; i < 16; i++ {
		go func() {
			<-start
			_, e := m.AddUser(context.Background(), "s1", engines.ServerUser{Name: "Test"})
			done <- e
		}()
	}
	close(start)
	for i := 0; i < 16; i++ {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	v, _ := s.Get("s1")
	if len(v.Users) != 16 {
		t.Fatal(len(v.Users))
	}
	reopened, err := NewStore(s.path)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := reopened.Get("s1")
	ids := map[string]bool{}
	for _, user := range stored.Users {
		ids[user.ID] = true
	}
	if len(ids) != 16 {
		t.Fatal(len(ids))
	}
}
