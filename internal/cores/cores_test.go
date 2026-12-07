package cores

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func makeTestTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestCoresManifestVerifyAndInstall(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	archive := makeTestTarGz(t, map[string][]byte{
		"mrtt-client": []byte("#!/bin/sh\necho ok\n"),
		"mrtt-server": []byte("#!/bin/sh\necho srv\n"),
	})
	sum := sha256.Sum256(archive)
	shaHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cores-manifest.json":
			m := Manifest{
				GeneratedAt: "2026-12-06T00:00:00Z",
				Engines: map[string]EngineManifestEntry{
					"mrtt": {
						Version:     "1.5.0",
						UpstreamSHA: "b99c4e3",
						Binaries:    []string{"mrtt-client", "mrtt-server"},
						Artifacts: map[string]ArchArtifact{
							"aarch64-3.10": {URL: srv.URL + "/mrtt.tar.gz", SHA256: shaHex, Size: int64(len(archive))},
						},
					},
				},
			}
			rawUnsigned, _ := json.Marshal(m)
			m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, rawUnsigned))
			_ = json.NewEncoder(w).Encode(m)
		case "/mrtt.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir(), "aarch64-3.10", pubB64, srv.Client())
	if _, err := mgr.RefreshManifest(context.Background(), srv.URL+"/cores-manifest.json"); err != nil {
		t.Fatalf("RefreshManifest: %v", err)
	}

	var lastPct int
	meta, err := mgr.InstallFromManifest(context.Background(), "mrtt", func(pct int) { lastPct = pct })
	if err != nil {
		t.Fatalf("InstallFromManifest: %v", err)
	}
	if meta.Version != "1.5.0" || lastPct != 100 || !mgr.HasBinary("mrtt", "mrtt-client") {
		t.Fatalf("unexpected install result: meta=%+v pct=%d", meta, lastPct)
	}
}

func TestIsVersionLess(t *testing.T) {
	cases := []struct {
		cur, min string
		want     bool
	}{
		{"0.0.11", "0.0.12", true},
		{"0.0.12", "0.0.12", false},
		{"0.0.13-dev.4", "0.0.13", false},
		{"0.0.12-dev.9", "0.0.13", true},
		{"v0.1.0", "0.0.99", false},
		{"0.1.0-dev", "0.0.12", false},
		{"0.0.10", "", false},
	}
	for _, tc := range cases {
		if got := isVersionLess(tc.cur, tc.min); got != tc.want {
			t.Errorf("isVersionLess(%q, %q) = %v, want %v", tc.cur, tc.min, got, tc.want)
		}
	}
}
