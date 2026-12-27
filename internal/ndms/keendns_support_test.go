package ndms

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSupportsKeenDNS(t *testing.T) {
	t.Run("components with ndns and cloudcontrol", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/rci/show/version" {
				_, _ = w.Write([]byte(`{"release":"5.01.C.10.0-0","ndw":{"components":"base,cloudcontrol,ddns,ndns,wireguard"}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		c := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
		if !c.SupportsKeenDNS(context.Background()) {
			t.Fatal("expected SupportsKeenDNS=true when ndns/cloudcontrol present")
		}
	})

	t.Run("components without ndns and cloudcontrol (custom firmware)", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/rci/show/version" {
				_, _ = w.Write([]byte(`{"release":"5.00.C.11.0-0","ndw":{"components":"base,ddns,opkg,wireguard"}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		c := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
		if c.SupportsKeenDNS(context.Background()) {
			t.Fatal("expected SupportsKeenDNS=false when neither ndns nor cloudcontrol present")
		}
	})

	t.Run("fallback to 404 on show/ndns and show/cloud when components empty", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path == "/rci/show/version" {
				_, _ = w.Write([]byte(`{"release":"4.01.C.0.0-0"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		c := NewClient(ClientOptions{BaseURL: srv.URL + "/rci"})
		if c.SupportsKeenDNS(context.Background()) {
			t.Fatal("expected SupportsKeenDNS=false when components empty and both /show/ndns and /show/cloud return 404")
		}
		before := calls.Load()
		if c.SupportsKeenDNS(context.Background()) || calls.Load() != before {
			t.Fatal("expected cached absence without further RCI requests")
		}
	})
}
