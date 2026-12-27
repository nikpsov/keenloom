package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
)

func TestSanitizeLogText(t *testing.T) {
	in := strings.Join([]string{
		`link=qwdtt://1.2.3.4:56100:56101:27:mySecretPass:vkt`,
		`GET /auth?pass=supersecret&foo=bar`,
		`{"password":"myPassword123","vk_token":"vk1.a.abcdef","ok":true}`,
		`run -pass secretFlag -host 1.2.3.4`,
		`X-NDM-Challenge: deadbeef1234`,
		`Authorization: Bearer bearer-secret`, `--password 'two wordSecret'`, `-password left&rightSecret`, `https://name:hiddenPass@host/`, `Cookie: auth=first; session=second`,
		`wireguard private-key secretWG)`, `wireguard peer PUB preshared-key secretPSK`,
		`{"password":"two words","authorization":"Bearer x-secret"}`,
	}, "\n")

	out := SanitizeLogText(in)
	for _, forbidden := range []string{"mySecretPass", "supersecret", "myPassword123", "vk1.a.abcdef", "secretFlag", "deadbeef1234", "bearer-secret", "second", "secretWG", "secretPSK", "words", "x-secret", "wordSecret", "rightSecret", "hiddenPass"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("expected %q to be masked, got:\n%s", forbidden, out)
		}
	}
	if !strings.Contains(out, "foo=bar") || !strings.Contains(out, `"ok":true`) {
		t.Fatalf("non-secret content was unexpectedly altered:\n%s", out)
	}
}

func TestDiagnosticsDownloadAndServiceLogs(t *testing.T) {
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "keenloom.log"), []byte("line1\n192.0.2.15\npassword=topsecret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "qwdtt-c1.log"), []byte("12:00:00 started 192.0.2.15 qwdtt://host:1:2:9:secretpw\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := config.NewSettingsStore(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{
		Settings:    st,
		DevNoAuth:   true,
		LogsDir:     logsDir,
		EntwareArch: "mipsel-3.4",
	})
	defer srv.Close()

	// 1. Service logs JSON
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/logs?tail=10", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "line1") {
		t.Fatalf("unexpected /api/system/logs response: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Diagnostics download (sanitized)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/system/diagnostics/logs", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec2.Code)
	}
	body := rec2.Body.String()
	if !strings.Contains(body, "=== Network Diagnostics ===") || !strings.Contains(body, "interfaces ") {
		t.Fatal(body)
	}
	if !strings.Contains(body, "entware=mipsel-3.4") || !strings.Contains(body, "Instance Log (qwdtt-c1.log)") {
		t.Fatalf("missing expected diagnostic sections:\n%s", body)
	}
	if strings.Contains(body, "192.0.2.15") || strings.Count(body, "[ip-1]") != 2 {
		t.Fatal("address pseudonyms inconsistent")
	}
	if strings.Contains(body, "topsecret") || strings.Contains(body, "secretpw") {
		t.Fatalf("secrets leaked into diagnostic download:\n%s", body)
	}
}
