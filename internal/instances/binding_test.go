package instances

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/engines/qwdtt"
)

func TestClientBindingCompatibility(t *testing.T) {
	for _, tc := range []struct{ engine, old, min string }{
		{"mrtt", "1.8.0-kl6", "1.8.0-kl7"}, {"qwdtt", "1.5.1-kl8", "1.5.1-kl9"},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "instances.json")
			store, err := NewStore(path)
			if err != nil {
				t.Fatal(err)
			}
			cm := cores.NewManager(dir, "aarch64-3.10", "", nil)
			reg := engines.NewRegistry(mrtt.NewAdapter(), qwdtt.NewAdapter())
			e := tc.engine
			if err := os.Mkdir(filepath.Join(dir, e), 0700); err != nil {
				t.Fatal(err)
			}
			write := func(name, value string) {
				t.Helper()
				if err := os.WriteFile(cm.BinaryPath(e, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(e+"-client", "fixture")
			setVersion := func(v string) { write("meta.json", `{"engine":"`+e+`","version":"`+v+`"}`) }
			setVersion(tc.old)
			inst, err := store.Save(engines.Instance{ID: "c1", Name: "home", Role: engines.RoleClient, Engine: e, Enabled: true, AuthMode: engines.AuthVKTeams, Config: []byte(`{"host":"router.example","password":"test"}`)})
			if err != nil {
				t.Fatal(err)
			}
			entry := &runningEntry{stopCh: make(chan struct{})}
			m := &Manager{store: store, registry: reg, cores: cm, running: map[string]*runningEntry{inst.ID: entry}}
			ctx := t.Context()
			adapter, _ := reg.Get(e)
			spec, err := adapter.BuildClientSpec(ctx, &inst, "test", dir, cm.BinaryPath, nil)
			if err != nil || slices.Contains(spec.Args, "-bind-iface") {
				t.Fatalf("legacy launch: %v", err)
			}
			read := func() []byte {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			before := read()
			wan := "UsbLte0"
			for _, mode := range []string{"always", "auto"} {
				_, err = m.Update(ctx, inst.ID, InstancePatch{BindWAN: &wan, ActivationMode: &mode})
				if err == nil || !strings.Contains(err.Error(), tc.min) {
					t.Fatalf("update %s: %v", mode, err)
				}
				if m.running[inst.ID] != entry || !bytes.Equal(before, read()) {
					t.Fatal("replaced process or config")
				}
				select {
				case <-entry.stopCh:
					t.Fatal("stopped running client")
				default:
				}
			}
			other := inst
			other.ID = ""
			other.Name = "other"
			other.BindWAN = wan
			other.Enabled = false
			if _, err = m.Create(ctx, other); err == nil || !bytes.Equal(before, read()) {
				t.Fatal("created incompatible client")
			}
			inst.BindWAN = wan
			if _, err = store.Save(inst); err != nil {
				t.Fatal(err)
			}
			bound := engines.WithBindIface(ctx, "wwan0")
			for _, v := range []string{tc.old, "manual", "manual-upload", "garbage", "1.99.0", "", tc.min, "1.9.0-kl1"} {
				setVersion(v)
				want := v == tc.min || v == "1.9.0-kl1"
				cap := cm.ListStatusFor([]string{e})[0].WANBinding
				if cap.Supported != want || cap.Minimum != tc.min {
					t.Fatalf("%s: %+v", v, cap)
				}
				if err := m.validateBinding(inst); (err == nil) != want {
					t.Fatalf("validation %s: %v", v, err)
				}
				spec, err := adapter.BuildClientSpec(bound, &inst, "test", dir, cm.BinaryPath, nil)
				if (err == nil) != want || want && !strings.Contains(strings.Join(spec.Args, " "), "-bind-iface wwan0") {
					t.Fatalf("flags %s: %v", v, err)
				}
				if !want {
					if err := m.Restart(ctx, inst.ID); err == nil || m.running[inst.ID] != entry {
						t.Fatalf("restart %s: %v", v, err)
					}
				}
			}
			for _, bad := range []string{"{", `{"engine":"other","version":"1.9.0-kl1"}`} {
				write("meta.json", bad)
				if cm.ListStatusFor([]string{e})[0].WANBinding.Supported || m.validateBinding(inst) == nil {
					t.Fatal("invalid metadata")
				}
			}
			setVersion(tc.min)
			if err := os.Remove(cm.BinaryPath(e, e+"-client")); err != nil {
				t.Fatal(err)
			}
			if cm.ListStatusFor([]string{e})[0].WANBinding.Supported || m.validateBinding(inst) == nil {
				t.Fatal("missing client")
			}
			inst.Enabled = false
			if _, err := store.Save(inst); err != nil {
				t.Fatal(err)
			}
			empty := ""
			if saved, err := m.Update(ctx, inst.ID, InstancePatch{BindWAN: &empty}); err != nil || saved.BindWAN != "" {
				t.Fatalf("clear: %v", err)
			}
		})
	}
}
