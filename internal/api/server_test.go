package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/config"
)

type stubAuth struct {
	wantLogin string
	wantPass  string
}

func (s stubAuth) Authenticate(_ context.Context, login, password string) error {
	if login == s.wantLogin && password == s.wantPass {
		return nil
	}
	return auth.ErrInvalidCredentials
}

func TestAuthAndSettingsFlow(t *testing.T) {
	dir := t.TempDir()
	st, err := config.NewSettingsStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("settings store: %v", err)
	}

	srv := NewServer(ServerConfig{
		Settings:          st,
		Authenticator:     stubAuth{wantLogin: "admin", wantPass: "secret"},
		RouterLimiterFile: filepath.Join(dir, "rl.json"),
		MemInfoFn:         func() (int, int) { return 512, 320 },
	})
	defer srv.Close()

	// Unauthenticated request to protected API -> 401
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/info", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Login -> 200 + session cookie
	loginBody := bytes.NewBufferString(`{"login":"admin","password":"secret"}`)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", loginBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected login 200, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != auth.SessionCookieName {
		t.Fatalf("missing session cookie")
	}
	sessCookie := cookies[0]

	// Authenticated system info -> 200
	req := httptest.NewRequest(http.MethodGet, "/api/system/info", nil)
	req.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memTotalMB":512`) {
		t.Fatalf("unexpected info response: %d %s", rec.Code, rec.Body.String())
	}

	// Patch settings -> 200
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/settings", bytes.NewBufferString(`{"listenPort":2244}`))
	patchReq.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, patchReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		RestartRequired bool            `json:"restartRequired"`
		Settings        config.Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal patch resp: %v", err)
	}
	if !resp.RestartRequired || resp.Settings.ListenPort != 2244 {
		t.Fatalf("unexpected patch result: %+v", resp)
	}
}
