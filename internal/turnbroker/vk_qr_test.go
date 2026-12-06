package turnbroker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestVKQRManagerFullFlow(t *testing.T) {
	var pollStep atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("act") == "get_anonym_token":
			_, _ = w.Write([]byte(`{"type":"okay","data":{"access_token":"anonym.mock"}}`))
		case strings.HasPrefix(r.URL.Path, "/method/auth.getAuthCode"):
			_, _ = w.Write([]byte(`{"response":{"auth_code":"AbCd12","auth_hash":"hash999","auth_url":"https://qr.vk.ru/ca?q=AbCd12","expires_in":180}}`))
		case strings.HasPrefix(r.URL.Path, "/method/auth.checkAuthCode"):
			n := pollStep.Add(1)
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"response":{"status":0}}`))
			case 2:
				_, _ = w.Write([]byte(`{"response":{"status":1}}`))
			default:
				_, _ = w.Write([]byte(`{"response":{"status":2,"super_app_token":"sat.mock","user_id":123456}}`))
			}
		case r.URL.Query().Get("act") == "connect_code_auth":
			http.SetCookie(w, &http.Cookie{Name: "remixsid", Value: "mock-sid"})
			_, _ = w.Write([]byte(`{"type":"okay","data":{}}`))
		case r.URL.Query().Get("act") == "web_token":
			if c, err := r.Cookie("remixsid"); err != nil || c.Value != "mock-sid" {
				t.Errorf("expected remixsid cookie on web_token, got err=%v", err)
			}
			_, _ = w.Write([]byte(`{"type":"okay","data":{"access_token":"vk1.a.qr-final-token","user_id":123456}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewVKQRManager(srv.Client().Transport)
	mgr.loginBase = srv.URL
	mgr.apiBase = srv.URL

	started, err := mgr.Start(context.Background(), "Мой VK", "", "keenloom-test")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.SessionID == "" || started.AuthURL != "https://qr.vk.ru/ca?q=AbCd12" || !strings.HasPrefix(started.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected Start result: %+v", started)
	}

	p1, err := mgr.Poll(context.Background(), started.SessionID)
	if err != nil || p1.Status != "pending" {
		t.Fatalf("poll 1: %+v err=%v", p1, err)
	}
	p2, err := mgr.Poll(context.Background(), started.SessionID)
	if err != nil || p2.Status != "scanned" {
		t.Fatalf("poll 2: %+v err=%v", p2, err)
	}
	p3, err := mgr.Poll(context.Background(), started.SessionID)
	if err != nil || p3.Status != "confirmed" || p3.Token != "vk1.a.qr-final-token" || p3.UserID != 123456 || p3.Label != "Мой VK" {
		t.Fatalf("poll 3: %+v err=%v", p3, err)
	}
}
