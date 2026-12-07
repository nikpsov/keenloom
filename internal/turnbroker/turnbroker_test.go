package turnbroker

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/pierrec/lz4/v4"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/nikpsov/keenloom/internal/accounts"
)

func TestVKBrokerFullChainAndRemixSID(t *testing.T) {
	var callsSrv *httptest.Server
	callsSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.FormValue("method") {
		case "auth.anonymLogin":
			_, _ = w.Write([]byte(`{"session_key":"sk-123"}`))
		case "vchat.startConversation":
			_, _ = w.Write([]byte(`{"conversationId":"conv-uuid-1"}`))
		case "vchat.getConversationParams":
			_, _ = w.Write([]byte(`{"turn_server":{"username":"turn-u","credential":"turn-p","urls":["turn:1.2.3.4:3478?transport=udp"]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer callsSrv.Close()

	vkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("act") == "web_token":
			if ck, err := r.Cookie("remixsid"); err == nil && ck.Value == "good-cookie" {
				_, _ = w.Write([]byte(`{"type":"okay","data":{"access_token":"vk1.a.exchanged"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"type":"error"}`))
		case strings.HasSuffix(r.URL.Path, "/messages.getCallToken"):
			_, _ = w.Write([]byte(`{"response":{"token":"call-tok-999","api_base_url":"` + callsSrv.URL + `"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer vkSrv.Close()

	dir := t.TempDir()
	vault, err := accounts.NewVault(filepath.Join(dir, "acc"), filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	vkc := NewVKClient(vkSrv.Client())
	vkc.APIURL = vkSrv.URL
	vkc.LoginURL = vkSrv.URL
	vkc.CallsURL = callsSrv.URL
	vkc.SkipHostCheck = true

	broker := NewBroker(vault, vkc, nil)

	tok, err := broker.ExchangeVKRemixSID(context.Background(), "good-cookie")
	if err != nil || tok != "vk1.a.exchanged" {
		t.Fatalf("ExchangeVKRemixSID: tok=%q err=%v", tok, err)
	}

	meta, err := vault.Save("", "VK test", accounts.AccountSecret{Transport: "vk", Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	updatedMeta, lease, err := broker.CheckAccount(context.Background(), meta.ID)
	if err != nil {
		t.Fatalf("CheckAccount VK: %v", err)
	}
	if updatedMeta.Status != accounts.StatusOK || lease.Username != "turn-u" || lease.Password != "turn-p" {
		t.Fatalf("unexpected VK lease/meta: %+v %+v", updatedMeta, lease)
	}
	// Проверяем, что conversation_id сохранился в Vault.
	sec, _ := vault.GetSecret(meta.ID)
	if sec.ConversationID != "conv-uuid-1" {
		t.Fatalf("expected persisted conversation_id, got %q", sec.ConversationID)
	}
}

func TestVKBrokerAutoRefreshOnError5(t *testing.T) {
	callsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.FormValue("method") {
		case "auth.anonymLogin":
			_, _ = w.Write([]byte(`{"session_key":"sk-refreshed"}`))
		case "vchat.startConversation":
			_, _ = w.Write([]byte(`{"conversationId":"conv-refreshed"}`))
		case "vchat.getConversationParams":
			_, _ = w.Write([]byte(`{"turn_server":{"username":"turn-u2","credential":"turn-p2","urls":["turn:1.2.3.4:3478?transport=udp"]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer callsSrv.Close()

	vkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("act") == "web_token":
			if ck, err := r.Cookie("remixsid"); err == nil && ck.Value == "long-lived-sid" {
				_, _ = w.Write([]byte(`{"type":"okay","data":{"access_token":"vk1.a.refreshed"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"type":"error"}`))
		case strings.HasSuffix(r.URL.Path, "/messages.getCallToken"):
			_ = r.ParseForm()
			if r.FormValue("access_token") == "vk1.a.expired" {
				_, _ = w.Write([]byte(`{"error":{"error_code":5,"error_msg":"User authorization failed: access_token has expired"}}`))
				return
			}
			if r.FormValue("access_token") == "vk1.a.refreshed" {
				_, _ = w.Write([]byte(`{"response":{"token":"call-tok-ok","api_base_url":"` + callsSrv.URL + `"}}`))
				return
			}
			http.Error(w, "unexpected token", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer vkSrv.Close()

	dir := t.TempDir()
	vault, err := accounts.NewVault(filepath.Join(dir, "acc"), filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	vkc := NewVKClient(vkSrv.Client())
	vkc.APIURL = vkSrv.URL
	vkc.LoginURL = vkSrv.URL
	vkc.CallsURL = callsSrv.URL
	vkc.SkipHostCheck = true

	broker := NewBroker(vault, vkc, nil)
	meta, err := vault.Save("", "VK AutoRefresh", accounts.AccountSecret{
		Transport: "vk",
		Token:     "vk1.a.expired",
		Cookies:   "remixlang=0; remixsid=long-lived-sid",
	})
	if err != nil {
		t.Fatal(err)
	}

	updatedMeta, lease, err := broker.CheckAccount(context.Background(), meta.ID)
	if err != nil {
		t.Fatalf("CheckAccount after expired token failed: %v", err)
	}
	if updatedMeta.Status != accounts.StatusOK || lease.Username != "turn-u2" {
		t.Fatalf("unexpected meta/lease: %+v %+v", updatedMeta, lease)
	}
	sec, err := vault.GetSecret(meta.ID)
	if err != nil || sec.Token != "vk1.a.refreshed" {
		t.Fatalf("expected refreshed token persisted in vault, got %q err=%v", sec.Token, err)
	}
}

func TestMAXBrokerWebSocketLZ4AndTokenRotation(t *testing.T) {
	callsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.FormValue("method") {
		case "auth.anonymLogin":
			_, _ = w.Write([]byte(`{"session_key":"max-sk"}`))
		case "vchat.startConversation":
			_, _ = w.Write([]byte(`{"error_code":1114,"error_msg":"ignored"}`))
		case "vchat.getConversationParams":
			_, _ = w.Write([]byte(`{"turn_servers":[{"username":"max-u","password":"max-p","urls":["turn:5.6.7.8:3478"]}]}`))
		}
	}))
	defer callsSrv.Close()

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		conn := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)

		for {
			var hdr [10]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			length := binary.BigEndian.Uint32(hdr[6:10]) & 0xFFFFFF
			body := make([]byte, length)
			if _, err := io.ReadFull(conn, body); err != nil {
				return
			}
			seq := binary.BigEndian.Uint16(hdr[2:4])
			op := binary.BigEndian.Uint16(hdr[4:6])

			var respMap map[string]any
			compressLZ4 := false
			switch op {
			case 6:
				respMap = map[string]any{"ok": true}
			case 19:
				compressLZ4 = true // проверим LZ4 распаковку + ротацию токена!
				respMap = map[string]any{
					"tokenAttrs": map[string]any{
						"LOGIN": map[string]any{"token": "max-rotated-token-2"},
					},
				}
			case 158:
				respMap = map[string]any{"token": "max-call-token-xyz"}
			}
			raw, _ := msgpack.Marshal(respMap)
			var flag byte
			if compressLZ4 {
				dst := make([]byte, lz4.CompressBlockBound(len(raw)))
				n, err := lz4.CompressBlock(raw, dst, nil)
				if err == nil && n > 0 {
					raw = dst[:n]
					flag = 2
				}
			}
			out := make([]byte, 10, 10+len(raw))
			out[0] = 10
			out[1] = 1
			binary.BigEndian.PutUint16(out[2:4], seq)
			binary.BigEndian.PutUint16(out[4:6], op)
			binary.BigEndian.PutUint32(out[6:10], uint32(len(raw)))
			out[6] = flag
			out = append(out, raw...)
			_, _ = io.Copy(conn, bytes.NewReader(out))
		}
	}))
	defer wsSrv.Close()

	dir := t.TempDir()
	vault, _ := accounts.NewVault(filepath.Join(dir, "acc"), filepath.Join(dir, "vault.key"))
	maxc := NewMAXClient(wsSrv.Client())
	maxc.WebURL = "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	maxc.CallsURL = callsSrv.URL

	broker := NewBroker(vault, nil, maxc)
	meta, err := vault.Save("", "MAX group", accounts.AccountSecret{
		Transport: "web",
		Token:     "max-initial-token-1",
		DeviceID:  "dev-12345",
		GroupID:   "-100500",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, lease, err := broker.CheckAccount(context.Background(), meta.ID)
	if err != nil {
		t.Fatalf("CheckAccount MAX: %v", err)
	}
	if lease.Username != "max-u" || lease.Password != "max-p" {
		t.Fatalf("unexpected MAX lease: %+v", lease)
	}
	// Проверяем немедленное сохранение ротированного токена!
	sec, _ := vault.GetSecret(meta.ID)
	if sec.Token != "max-rotated-token-2" {
		t.Fatalf("expected rotated MAX token persisted, got %q", sec.Token)
	}
}

func TestRendezvousPickDeterministic(t *testing.T) {
	pool := []string{"vk-1", "max-1", "vk-2"}
	a := RendezvousPick("user-42", pool)
	b := RendezvousPick("user-42", pool)
	if a == "" || a != b {
		t.Fatalf("RendezvousPick not deterministic: %q vs %q", a, b)
	}
}

func FuzzDecodeMAXAppBody(f *testing.F) {
	f.Add(byte(0), []byte{0x80})
	f.Add(byte(2), []byte{0x01, 0x02, 0x03})
	f.Add(byte(0xff), []byte{0x28, 0xb5, 0x2f, 0xfd})
	f.Fuzz(func(t *testing.T, flag byte, data []byte) {
		_, _ = DecodeMAXAppBody(flag, data)
	})
}
