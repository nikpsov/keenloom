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
	"errors"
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
		{"0.0.13~dev.4", "0.0.13", false},
		{"0.0.12~dev.9", "0.0.13", true},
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

func TestRefreshManifestWithFallback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	sign := func(ver string) Manifest {
		m := Manifest{
			GeneratedAt: "2026-12-13T00:00:00Z",
			Engines: map[string]EngineManifestEntry{
				"qwdtt": {Version: ver, Binaries: []string{"qwdtt-server", "qwdtt-client"}},
			},
		}
		raw, _ := json.Marshal(m)
		m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
		return m
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/branch-dev/cores-manifest.json":
			_ = json.NewEncoder(w).Encode(sign("1.5.1-kl3"))
		case "/branch-ui-only/cores-manifest.json":
			http.NotFound(w, r)
		case "/branch-bad-sig/cores-manifest.json":
			m := sign("1.5.1-kl3")
			m.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
			_ = json.NewEncoder(w).Encode(m)
		case "/cores-latest/cores-manifest.json":
			_ = json.NewEncoder(w).Encode(sign("1.5.1-kl2"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir(), "aarch64-3.10", pubB64, srv.Client())

	// 1. Primary 200 -> используется branch-dev.
	m, used, err := mgr.RefreshManifestWithFallback(context.Background(), srv.URL+"/branch-dev/cores-manifest.json", srv.URL+"/cores-latest/cores-manifest.json")
	if err != nil {
		t.Fatalf("primary 200 failed: %v", err)
	}
	if m.Engines["qwdtt"].Version != "1.5.1-kl3" || used != srv.URL+"/branch-dev/cores-manifest.json" {
		t.Fatalf("unexpected primary result: ver=%q used=%q", m.Engines["qwdtt"].Version, used)
	}

	// 2. Primary 404 -> безопасный откат на cores-latest.
	m, used, err = mgr.RefreshManifestWithFallback(context.Background(), srv.URL+"/branch-ui-only/cores-manifest.json", srv.URL+"/cores-latest/cores-manifest.json")
	if err != nil {
		t.Fatalf("fallback on 404 failed: %v", err)
	}
	if m.Engines["qwdtt"].Version != "1.5.1-kl2" || used != srv.URL+"/cores-latest/cores-manifest.json" || mgr.ManifestURL() != used {
		t.Fatalf("unexpected fallback result: ver=%q used=%q", m.Engines["qwdtt"].Version, used)
	}

	// 3. Невалидная подпись Ed25519 на primary НЕ должна молча откатываться.
	if _, _, err := mgr.RefreshManifestWithFallback(context.Background(), srv.URL+"/branch-bad-sig/cores-manifest.json", srv.URL+"/cores-latest/cores-manifest.json"); err == nil {
		t.Fatalf("expected signature verification error, got nil")
	}
}

func TestRoleLifecycle(t *testing.T) {
	for _, engine := range []string{"mrtt", "qwdtt"} {
		t.Run(engine, func(t *testing.T) {
			server, client := engine+"-server", engine+"-client"
			files := map[string][]byte{server: []byte("srv"), client: []byte("cli")}
			if engine == "mrtt" {
				files["mdtt-client"] = []byte("dns")
			}
			full := makeTestTarGz(t, files)
			delete(files, server)
			archives := map[string][]byte{"/full": full, "/client": makeTestTarGz(t, files), "/server": makeTestTarGz(t, map[string][]byte{server: []byte("srv")})}
			requests := make(chan string, 10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.URL.Path
				_, _ = w.Write(archives[r.URL.Path])
			}))
			defer srv.Close()
			mgr := NewManager(t.TempDir(), "arch", "", srv.Client())
			arts := map[string]ArchArtifact{}
			add := func(key, path string) {
				hash := sha256.Sum256(archives[path])
				arts[key] = ArchArtifact{URL: srv.URL + path, SHA256: hex.EncodeToString(hash[:]), Size: int64(len(archives[path]))}
			}
			add("arch", "/full")
			entry := EngineManifestEntry{Version: "1", Artifacts: arts, Binaries: append(names(engine, "client"), server)}
			mgr.manifest = &Manifest{Engines: map[string]EngineManifestEntry{engine: entry}}
			install := func(role, path string) {
				t.Helper()
				if _, err := mgr.InstallRoles(t.Context(), engine, role, nil); err != nil {
					t.Fatal(err)
				}
				if got := <-requests; got != path {
					t.Fatalf("downloaded %s instead of %s", got, path)
				}
			}
			check := func(s, c bool) {
				t.Helper()
				if mgr.HasBinary(engine, server) != s || mgr.HasBinary(engine, client) != c || mgr.HasBinary(engine, "mdtt-client") != (engine == "mrtt" && c) {
					t.Fatal(mgr.ListStatusFor([]string{engine}))
				}
			}
			if _, err := mgr.InstallRoles(t.Context(), engine, "unknown", nil); err == nil {
				t.Fatal("accepted invalid role")
			}
			install("server", "/full")
			check(true, false)
			add("arch/server", "/server")
			add("arch/client", "/client")
			install("", "/server")
			check(true, false)
			install("client", "/client")
			check(true, true)
			st := mgr.ListStatusFor([]string{engine})[0]
			if st.Roles[0].InstalledBytes != 3 || st.Roles[1].InstalledBytes != int64(3*len(files)) {
				t.Fatal(st)
			}
			mgr.SetRemovalGuard(engine, func(_, role string) error {
				if role == "client" {
					return errors.New("in use")
				}
				return nil
			})
			mgr.SetRemovalGuard("other", func(string, string) error { return nil })
			if mgr.Delete(engine) == nil || mgr.DeleteRole(engine, "client") == nil {
				t.Fatal("removed configured client")
			}
			if err := mgr.DeleteRole(engine, "server"); err != nil {
				t.Fatal(err)
			}
			check(false, true)
			install("", "/client")
			check(false, true)
			entry.Version = "2"
			mgr.manifest.Engines[engine] = entry
			install("server", "/full")
			check(true, true)
			if _, err := mgr.InstallFromTarGz(engine, "manual", "", "", bytes.NewReader(archives["/client"])); err == nil {
				t.Fatal("lost server on partial upload")
			}
			check(true, true)
			mgr.SetRemovalGuard(engine, nil)
			if err := mgr.DeleteRole(engine, "client"); err != nil {
				t.Fatal(err)
			}
			check(true, false)
			add("arch/server", "/client")
			if _, err := mgr.InstallRoles(t.Context(), engine, "server", nil); err == nil {
				t.Fatal("accepted wrong archive")
			}
			check(true, false)
			if err := mgr.DeleteRole(engine, "server"); err != nil {
				t.Fatal(err)
			}
			check(false, false)
			if _, err := mgr.InstallFromTarGz(engine, "manual", "", "", bytes.NewReader(archives["/client"])); err != nil {
				t.Fatal(err)
			}
			check(false, true)
			if _, err := mgr.InstallFromTarGz(engine, "manual", "", "", bytes.NewReader(full)); err != nil {
				t.Fatal(err)
			}
			check(false, true)
		})
	}
}
