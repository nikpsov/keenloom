package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/modules/hub"
)

func TestPortalHubRouteNoTrailingSlash(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		DataDir: filepath.Join(dir, "etc"),
		RunDir:  filepath.Join(dir, "run"),
	}
	_ = paths.EnsureDirs()
	store, err := config.NewSettingsStore(paths.SettingsFile())
	if err != nil {
		t.Fatal(err)
	}
	compStore, err := components.NewStore(paths.ComponentsFile())
	if err != nil {
		t.Fatal(err)
	}
	compMgr := components.NewManager(compStore, components.PlatformContext{
		Paths:    paths,
		Settings: store,
	})
	hubMod := hub.NewModule()
	compMgr.Register(hubMod)
	if _, err := compMgr.Install(context.Background(), hub.ModuleID); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(ServerConfig{
		Settings:   store,
		Components: compMgr,
		DevNoAuth:  true,
	})
	defer srv.Close()

	for _, path := range []string{"/api/portal/hub/data", "/api/portal/hub"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		t.Logf("GET %s -> status=%d location=%q body=%s", path, rec.Code, rec.Header().Get("Location"), rec.Body.String())
		if rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusFound {
			t.Fatalf("%s: unexpected redirect to %q", path, rec.Header().Get("Location"))
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404 JSON when hub not configured, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
}
