package turnbroker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestVKTeamsClientFetchTURNAndCache(t *testing.T) {
	var guestCalls int32
	expUnix := time.Now().Add(8 * time.Hour).Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v149/rapi/auth/guest":
			atomic.AddInt32(&guestCalls, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  map[string]any{"code": 20000},
				"results": map[string]any{"token": "guest-tok", "sn": "123@guest"},
			})
		case "/api/v149/wim/aim/startSession":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"statusCode": 200,
					"data":       map[string]any{"aimsid": "aim-123"},
				},
			})
		case "/api/v149/rapi/okcalls/getAuthToken":
			if r.Header.Get("X-Teams-Aimsid") != "aim-123" {
				http.Error(w, "missing aimsid", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  map[string]any{"code": 20000},
				"results": map[string]any{"token": "ok-auth-tok"},
			})
		case "/fb.do":
			_ = r.ParseForm()
			switch r.FormValue("method") {
			case "auth.anonymLogin":
				_ = json.NewEncoder(w).Encode(map[string]any{"session_key": "sess-xyz"})
			case "vchat.startConversation":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"turn_server": map[string]any{
						"username":   fmt.Sprintf("%d:guest", expUnix),
						"credential": "secret-pass",
						"urls":       []string{"turn:90.156.236.88:19302", "turn:91.231.135.188:19302"},
					},
				})
			default:
				http.Error(w, "unknown method", http.StatusBadRequest)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewVKTeamsClient(srv.Client())
	cli.TeamsURL = srv.URL
	cli.CallsURL = srv.URL + "/fb.do"

	lease1, err := cli.FetchTURN(context.Background(), false)
	if err != nil {
		t.Fatalf("FetchTURN #1 failed: %v", err)
	}
	if !strings.HasSuffix(lease1.Username, ":guest") || lease1.Password != "secret-pass" || len(lease1.URLs) != 2 {
		t.Fatalf("unexpected lease: %+v", lease1)
	}
	if time.Until(lease1.ExpiresAt) < 7*time.Hour {
		t.Fatalf("expected ~8h TTL minus margin, got %v", time.Until(lease1.ExpiresAt))
	}

	// Повторный вызов без bypassCache должен вернуть кэш без новых запросов.
	lease2, err := cli.FetchTURN(context.Background(), false)
	if err != nil {
		t.Fatalf("FetchTURN #2 failed: %v", err)
	}
	if lease2.Username != lease1.Username || atomic.LoadInt32(&guestCalls) != 1 {
		t.Fatalf("expected cached response (guestCalls=%d)", atomic.LoadInt32(&guestCalls))
	}
}
