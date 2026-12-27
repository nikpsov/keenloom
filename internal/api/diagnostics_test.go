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

func TestDiagnosticsMasksIdentity(t *testing.T) {
	text := strings.Join([]string{
		`[auth] ndw2 failed for "user-test" via http://[ip-5]/auth: invalid credentials`,
		`[auth] ndw4 phase 1: 401 without data for "user-test"`,
		`[hub] Хаб test-name // office (Wireguard5 :51823, asc=true, peers=3) применён`,
		`[hub] входящий check-in от узла test-name (дом) ([ip-6]): model=KN-0000 reported=[] virt=[ip-1]/24`,
		`[hub] Узел test-name (Wireguard5 -> [ip-2]:51823, ip=[ip-3], asc=true) применён`,
		`[hub] узел test-name (10.1.1.2) отключился (goodbye)`,
		`[hub] Узел test-name приостановлен (тумблер выключен)`,
		`[RAW] Сессия kl-test-name-qwdtt-c1 зарегистрирована (ip=[ip-22], getConf=false)`,
		`{"username":"user-test","session_id":"private-id"}`,
	}, "\n")
	got := SanitizeLogText(text)
	for _, secret := range []string{"user-test", "test-name", "private-id", "office", "дом"} {
		if strings.Contains(got, secret) {
			t.Fatalf("unmasked %s: %s", secret, got)
		}
	}
	for _, expected := range []string{"ndw2 failed", "peers=3", "model=KN-0000", "getConf=false", "Wireguard5", "goodbye"} {
		if !strings.Contains(got, expected) {
			t.Fatal(got)
		}
	}
}
