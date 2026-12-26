package vkturn

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/instances"
)

func TestStopReportsPersistenceFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "instances.json")
	store, err := instances.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(engines.Instance{ID: "test", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	mgr := instances.NewManager(config.Paths{RunDir: dir}, store, nil, nil, nil, nil, nil, nil, nil)
	h := newInstanceHandlers(mgr)
	for id, want := range map[string]int{"test": http.StatusInternalServerError, "missing": http.StatusNotFound} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h.Stop(w, req)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", id, w.Code, want)
		}
	}
	if inst, _ := store.Get("test"); !inst.Enabled {
		t.Fatal("lost saved state")
	}
}
