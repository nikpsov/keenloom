package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

func TestKeeneticNDW2(t *testing.T) {
	const (
		wantLogin = "admin"
		wantPass  = "s3cr3t!"
		realm     = "Keenetic"
		challenge = "abcdef1234567890"
	)
	expectedHash := hashNDW2(wantLogin, wantPass, realm, challenge)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Method == http.MethodGet {
			http.SetCookie(w, &http.Cookie{Name: "ndm_sid", Value: "sid1"})
			w.Header().Set("X-NDM-Challenge", challenge)
			w.Header().Set("X-NDM-Realm", realm)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if ck, err := r.Cookie("ndm_sid"); err != nil || ck.Value != "sid1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["login"] == wantLogin && body["password"] == expectedHash {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewKeeneticClientWithBaseURL(srv.URL)
	if err := client.Authenticate(context.Background(), wantLogin, wantPass); err != nil {
		t.Fatalf("expected ndw2 success, got %v", err)
	}
	if err := client.Authenticate(context.Background(), wantLogin, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestKeeneticNDW4(t *testing.T) {
	const (
		wantLogin = "admin"
		wantPass  = "router-pass-52"
		snonce    = "serverNonceB64=="
		iter      = uint32(1)
		memcost   = uint32(1024)
	)
	salt := []byte("0123456789abcdef")
	saltB64 := base64.StdEncoding.EncodeToString(salt)
	key := argon2.IDKey([]byte(wantPass), salt, iter, memcost, 1, 64)
	clientKey := hmacSHA3_512(key, ndw4ClientKeyLabel)
	storedKey := sha3.Sum512(clientKey)
	serverKey := hmacSHA3_512(key, ndw4ServerKeyLabel)

	var lastAuthMsg, lastSigB64 string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Add("WWW-Authenticate", `x-ndw4-interactive endpoint="/auth"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)

		// Phase 3
		if sp, ok := body["signature-proof"]; ok {
			gotProof, _ := base64.StdEncoding.DecodeString(sp)
			recovered := xorBytes(gotProof, hmacSHA3_512(storedKey[:], lastAuthMsg+";signature4="+lastSigB64))
			gotStored := sha3.Sum512(recovered)
			if hmac.Equal(gotStored[:], storedKey[:]) {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Phase 2
		if pr, ok := body["proof"]; ok {
			gotProof, _ := base64.StdEncoding.DecodeString(pr)
			recovered := xorBytes(gotProof, hmacSHA3_512(storedKey[:], lastAuthMsg))
			gotStored := sha3.Sum512(recovered)
			sig := hmacSHA3_512(serverKey, lastAuthMsg)
			if !hmac.Equal(gotStored[:], storedKey[:]) {
				// Simulate router sending mismatched signature on wrong password
				sig[0] ^= 0xff
			}
			lastSigB64 = base64.StdEncoding.EncodeToString(sig)
			data, _ := json.Marshal(map[string]string{"signature": lastSigB64})
			w.Header().Set(ndw4DataHeader, base64.StdEncoding.EncodeToString(data))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Phase 1
		if body["login"] != wantLogin {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		cnonce := body["nonce"]
		lastAuthMsg = fmt.Sprintf(
			"login1=%s,nonce1=%s;iter2=%d,memcost2=%d,nonce2=%s,salt2=%s;login3=%s,nonce3=%s",
			wantLogin, cnonce, iter, memcost, snonce, saltB64, wantLogin, snonce,
		)
		params, _ := json.Marshal(ndw4Params{Salt: saltB64, Nonce: snonce, Iter: iter, Memcost: memcost})
		w.Header().Set(ndw4DataHeader, base64.StdEncoding.EncodeToString(params))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewKeeneticClientWithBaseURL(srv.URL)
	if err := client.Authenticate(context.Background(), wantLogin, wantPass); err != nil {
		t.Fatalf("expected ndw4 success, got %v", err)
	}
	if err := client.Authenticate(context.Background(), wantLogin, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on wrong pass, got %v", err)
	}
	if err := client.Authenticate(context.Background(), "unknown", wantPass); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on unknown user, got %v", err)
	}
}

func TestKeenetic52DualSchemePrefersNDW2(t *testing.T) {
	const (
		wantLogin = "admin"
		wantPass  = "pass52"
		realm     = "Keenetic Test"
		challenge = "test-challenge-520-abcdef123456"
	)
	expectedHash := hashNDW2(wantLogin, wantPass, realm, challenge)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "tok1"})
			w.Header().Add("WWW-Authenticate", `x-ndw2-interactive realm="`+realm+`" challenge="`+challenge+`"`)
			w.Header().Set("X-NDM-Realm", realm)
			w.Header().Set("X-NDM-Challenge", challenge)
			w.Header().Add("WWW-Authenticate", `x-ndw4-interactive endpoint="/auth" data="e30="`)
			w.Header().Set("X-NDM-Data", "e30=")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["login"] == wantLogin && body["password"] == expectedHash {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewKeeneticClientWithBaseURL(srv.URL)
	if err := client.Authenticate(context.Background(), wantLogin, wantPass); err != nil {
		t.Fatalf("expected dual-scheme ndw2 success, got %v", err)
	}
}

func TestRouterLimiterPersist(t *testing.T) {
	p := filepath.Join(t.TempDir(), "router-login.json")
	now := time.Unix(1700000000, 0)

	rl := newRouterLimiter(p, func() time.Time { return now })

	for i := 0; i < routerMaxFailures; i++ {
		if _, blocked := rl.Begin(); blocked {
			t.Fatalf("unexpected block at attempt %d", i)
		}
		rl.Fail()
		rl.Done()
	}
	if _, blocked := rl.Begin(); !blocked {
		t.Fatalf("expected block after %d failures", routerMaxFailures)
	}

	// Reload from disk and verify block survives restart
	now = now.Add(time.Minute)
	rl2 := newRouterLimiter(p, func() time.Time { return now })
	if _, blocked := rl2.Begin(); !blocked {
		t.Fatalf("expected persisted block")
	}
	now = now.Add(routerWindow)
	if _, blocked := rl2.Begin(); blocked {
		t.Fatalf("expected unblock after window")
	}
	rl2.Done()
}
