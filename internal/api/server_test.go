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
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/modules/vkturn"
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

func TestModularComponentsAndVKTurnAPIIntegration(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()

	st, _ := config.NewSettingsStore(paths.SettingsFile())
	coreMgr := cores.NewManager(filepath.Join(dir, "cores"), "aarch64-3.10", "", nil)
	compStore, _ := components.NewStore(paths.ComponentsFile())
	compMgr := components.NewManager(compStore, components.PlatformContext{
		Paths:    paths,
		Settings: st,
		Exits:    exitreg.NewRegistry(nil),
		Cores:    coreMgr,
	})
	compMgr.Register(vkturn.NewModule())

	srv := NewServer(ServerConfig{
		Settings:   st,
		DevNoAuth:  true,
		Components: compMgr,
	})
	defer srv.Close()

	// 0. Before installing vk-turn, module API must return 409 COMPONENT_INACTIVE
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/instances", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "COMPONENT_INACTIVE") {
		t.Fatalf("expected 409 COMPONENT_INACTIVE before install, got %d %s", rec.Code, rec.Body.String())
	}

	// Install vk-turn component via API
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/components/vk-turn/install", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"active"`) {
		t.Fatalf("install vk-turn failed: %d %s", rec.Code, rec.Body.String())
	}

	// 1. Download MV3 extension ZIP
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/extension/download?origin=http://192.168.1.1:7780", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" || rec.Body.Len() < 100 {
		t.Fatalf("extension zip failed: code=%d ct=%s len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}

	// 2. Decode qwdtt:// link
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/modules/vk-turn/links/decode",
		bytes.NewBufferString(`{"link":"qwdtt://1.2.3.4:56100:56101:9000:pw1:hash1"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"engine":"qwdtt"`) {
		t.Fatalf("decode qwdtt failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Create MRTT server -> add user -> get mrtt:// link
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/modules/vk-turn/instances",
		bytes.NewBufferString(`{"name":"host1","role":"server","engine":"mrtt","enabled":false,"config":{"externalHost":"home.keenetic.link","udpPort":56000,"bindPort":56002}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("create server failed: %d %s", rec.Code, rec.Body.String())
	}
	var created engines.Instance
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/modules/vk-turn/instances/"+created.ID+"/users",
		bytes.NewBufferString(`{"name":"Phone","maxWorkers":9}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("add user failed: %d %s", rec.Code, rec.Body.String())
	}
	var user engines.ServerUser
	_ = json.Unmarshal(rec.Body.Bytes(), &user)

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/instances/"+created.ID+"/users/"+user.ID+"/link", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mrtt://`) || !strings.Contains(rec.Body.String(), `"qrDataUrl":"data:image/png;base64,`) {
		t.Fatalf("user link failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3a. Suggest free defaults for qWDTT (must avoid existing server's subnet & ports)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/instances/suggest?engine=qwdtt", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"rawPort":`) || !strings.Contains(rec.Body.String(), `"subnet":"10.77.67.1/24"`) {
		t.Fatalf("suggest qwdtt failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3b. Patch server (edit defaultWorkers & name, preserving externalHost/udpPort)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/modules/vk-turn/instances/"+created.ID,
		bytes.NewBufferString(`{"name":"host1-tuned","config":{"defaultWorkers":27}}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"host1-tuned"`) || !strings.Contains(rec.Body.String(), `"home.keenetic.link"`) {
		t.Fatalf("patch server failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. List cores scoped to vk-turn
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/cores", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mrtt"`) {
		t.Fatalf("list cores failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Uninstall vk-turn with purgeData=true -> module API blocked again
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/components/vk-turn/uninstall",
		bytes.NewBufferString(`{"purgeData":true}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"not_installed"`) {
		t.Fatalf("uninstall vk-turn failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/modules/vk-turn/instances", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 after uninstall, got %d", rec.Code)
	}
}
