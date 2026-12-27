package netctrl

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUpdateTransportFallbackOnly(t *testing.T) {
	st, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}

	// Поднимаем тестовый HTTP-прокси, который отвечает 200 OK.
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-proxy"))
	}))
	defer proxySrv.Close()

	if _, err := st.Update(func(s *config.Settings) {
		s.UpdateConnection = "proxy:" + proxySrv.URL
		s.UpdateFallbackOnly = true
	}); err != nil {
		t.Fatalf("Update settings: %v", err)
	}

	directShouldFail := false
	directCalls := 0
	tracker := &UpdateRouteTracker{}
	tr := UpdateTransport{
		Settings: st,
		Tracker:  tracker,
		DirectRoundTripper: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			directCalls++
			if directShouldFail {
				return nil, errors.New("connection reset by peer")
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("direct-ok")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	// 1. Прямой канал работает -> запрос уходит напрямую, прокси не трогаем.
	req, _ := http.NewRequest(http.MethodGet, "http://example.invalid/manifest.json", nil)
	capture, route := CaptureUpdateRoute(req.Context())
	resp, err := tr.RoundTrip(req.WithContext(capture))
	if err != nil {
		t.Fatalf("RoundTrip direct ok: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "direct-ok" {
		t.Fatalf("body = %q, want direct-ok", string(body))
	}
	if status := tracker.Status(st.Get()); status.Mode != "auto" || status.LastRoute != "direct" || status.DirectOK == nil || !*status.DirectOK {
		t.Fatalf("unexpected tracker status (direct): %+v", status)
	}

	// 2. Прямой канал упал -> авто-переключение на прокси.
	directShouldFail = true
	resp, err = tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip fallback to proxy: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "via-proxy" {
		t.Fatalf("body = %q, want via-proxy", string(body))
	}
	if status := tracker.Status(st.Get()); status.LastRoute != "proxy" || status.DirectOK == nil || *status.DirectOK {
		t.Fatalf("unexpected tracker status (proxy fallback): %+v", status)
	}

	if *route != "direct" {
		t.Fatalf("unrelated proxy request changed package route: %s", *route)
	}
	// 3. Повторный запрос в пределах кэша не ждёт повторно прямой таймаут.
	prevCalls := directCalls
	resp, err = tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip cached fallback: %v", err)
	}
	_ = resp.Body.Close()
	if directCalls != prevCalls {
		t.Fatalf("expected direct probe to be cached, directCalls %d -> %d", prevCalls, directCalls)
	}
}
