package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/keendnscloud"
)

func TestKeenDNSCloudEndpoints(t *testing.T) {
	st, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	mgr := keendnscloud.New(keendnscloud.Deps{
		Run:    func(context.Context, string, string, ...string) error { return nil },
		Output: func(context.Context, string, ...string) (string, error) { return "", nil },
		ResolveTarget: func(target string) (string, bool) {
			if target == "iface:opkgtun5" {
				return "opkgtun5", true
			}
			return "", false
		},
	})

	srv := NewServer(ServerConfig{
		Settings:     st,
		DevNoAuth:    true,
		KeenDNSCloud: mgr,
	})
	defer srv.Close()

	// GET initial state
	req := httptest.NewRequest(http.MethodGet, "/api/system/keendns-cloud", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// PUT without target when enabled -> 400
	body := bytes.NewBufferString(`{"enabled":true,"target":""}`)
	req = httptest.NewRequest(http.MethodPut, "/api/system/keendns-cloud", body)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty target status = %d, want 400", rec.Code)
	}

	// PUT valid target (always) -> 200 and active
	body = bytes.NewBufferString(`{"mode":"always","target":"iface:opkgtun5"}`)
	req = httptest.NewRequest(http.MethodPut, "/api/system/keendns-cloud", body)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT valid status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var resp keenDNSCloudResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Mode != "always" || !resp.Enabled || resp.Target != "iface:opkgtun5" || !resp.Status.Active || resp.Status.Interface != "opkgtun5" {
		t.Fatalf("unexpected PUT response: %+v", resp)
	}

	// Disable -> 200
	body = bytes.NewBufferString(`{"mode":"off","target":"iface:opkgtun5"}`)
	req = httptest.NewRequest(http.MethodPut, "/api/system/keendns-cloud", body)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT disable status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if st.Get().EffectiveKeenDNSCloudMode() != "off" {
		t.Fatalf("expected mode=off in settings store, got %q", st.Get().EffectiveKeenDNSCloudMode())
	}
}
