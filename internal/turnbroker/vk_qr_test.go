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
	if !strings.Contains(p3.Cookies, "remixsid=mock-sid") {
		t.Fatalf("expected remixsid cookie in PollResult, got %q", p3.Cookies)
	}
}

func TestVKQRManagerNeedOTPFlow(t *testing.T) {
	var validated atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("act") == "get_anonym_token":
			_, _ = w.Write([]byte(`{"type":"okay","data":{"access_token":"anonym.mock"}}`))
		case strings.HasPrefix(r.URL.Path, "/method/auth.getAuthCode"):
			_, _ = w.Write([]byte(`{"response":{"auth_code":"AbCd12","auth_hash":"hashOTP","auth_url":"https://qr.vk.ru/ca?q=AbCd12","expires_in":180}}`))
		case strings.HasPrefix(r.URL.Path, "/method/auth.checkAuthCode"):
			if !validated.Load() {
				_, _ = w.Write([]byte(`{"response":{"status":5}}`))
				return
			}
			_, _ = w.Write([]byte(`{"response":{"status":2,"access_token":"vk1.a.otp-ok","user_id":777888}}`))
		case strings.HasPrefix(r.URL.Path, "/method/auth.validateAuthCode"):
			_ = r.ParseForm()
			if r.FormValue("auth_hash") != "hashOTP" {
				t.Errorf("unexpected auth_hash: %q", r.FormValue("auth_hash"))
			}
			if r.FormValue("validation_code") == "654321" {
				validated.Store(true)
				_, _ = w.Write([]byte(`{"response":{"status":0}}`))
				return
			}
			_, _ = w.Write([]byte(`{"response":{"status":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewVKQRManager(srv.Client().Transport)
	mgr.loginBase = srv.URL
	mgr.apiBase = srv.URL

	started, err := mgr.Start(context.Background(), "OTP VK", "", "keenloom-test")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	p1, err := mgr.Poll(context.Background(), started.SessionID)
	if err != nil || p1.Status != "need_otp" {
		t.Fatalf("expected need_otp, got %+v err=%v", p1, err)
	}

	vBad, err := mgr.ValidateCode(context.Background(), started.SessionID, "111111")
	if err != nil || vBad.Status != "incorrect" {
		t.Fatalf("expected incorrect, got %+v err=%v", vBad, err)
	}

	vOk, err := mgr.ValidateCode(context.Background(), started.SessionID, "654 321")
	if err != nil || vOk.Status != "ok" {
		t.Fatalf("expected ok, got %+v err=%v", vOk, err)
	}

	p2, err := mgr.Poll(context.Background(), started.SessionID)
	if err != nil || p2.Status != "confirmed" || p2.Token != "vk1.a.otp-ok" || p2.UserID != 777888 {
		t.Fatalf("expected confirmed after OTP, got %+v err=%v", p2, err)
	}
}
