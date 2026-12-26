package backup

import (
	"github.com/nikpsov/keenloom/internal/config"
	"os"
	"testing"
)

type replacingWriter struct {
	*os.File
	path string
	t    *testing.T
}

func (w *replacingWriter) Write(b []byte) (int, error) {
	if w.path != "" {
		if e := config.WriteFileAtomic(w.path, []byte(`{"listenPort":8899}`), 0600); e != nil {
			w.t.Fatal(e)
		}
		w.path = ""
	}
	return w.File.Write(b)
}
func TestExportRejectsConcurrentReplacement(t *testing.T) {
	p, _, _, m, _ := setupTestEnv(t)
	if e := config.WriteFileAtomic(p.SettingsFile(), []byte(`{"listenPort":8888}`), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.CreateTemp(t.TempDir(), "a")
	if e != nil {
		t.Fatal(e)
	}
	_, e = m.ExportToWriter(&replacingWriter{f, p.SettingsFile(), t}, nil, KindManual, nil)
	f.Close()
	if e == nil {
		t.Fatal("changed file accepted")
	}
}
