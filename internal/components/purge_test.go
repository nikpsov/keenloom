package components

import (
	"context"
	"github.com/nikpsov/keenloom/internal/config"
	"testing"
)

func TestPurgeDisabledAfterBootstrap(t *testing.T) {
	p := config.Paths{DataDir: t.TempDir(), RunDir: t.TempDir()}
	s, e := NewStore(p.ComponentsFile())
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Set("base", ComponentRecord{Installed: true}); e != nil {
		t.Fatal(e)
	}
	m := NewManager(s, PlatformContext{Paths: p})
	b := &stubModule{desc: Descriptor{ID: "base"}}
	m.Register(b)
	ctx := context.Background()
	m.Bootstrap(ctx)
	_, e = m.Uninstall(ctx, "base", true)
	if e != nil || b.purged != 1 || b.started != 0 {
		t.Fatal(e, b.purged, b.started)
	}
}
