package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nikpsov/keenloom/internal/cores"
)

func TestSignFileRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "cores-manifest.json")
	m := cores.Manifest{
		GeneratedAt: "2026-12-06T12:00:00Z",
		Engines: map[string]cores.EngineManifestEntry{
			"mrtt": {
				Version:     "1.5.0",
				UpstreamSHA: "b99c4e3",
				Binaries:    []string{"mrtt-client", "mrtt-server"},
				Artifacts: map[string]cores.ArchArtifact{
					"aarch64-3.10": {URL: "https://example.invalid/mrtt.tar.gz", SHA256: "abc", Size: 123},
				},
			},
		},
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// Test signing with 64-byte private key and with 32-byte seed.
	for name, keyBytes := range map[string][]byte{"full": priv, "seed": priv.Seed()} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(dir, "signed-"+name+".json")
			if err := signFile(p, out, base64.StdEncoding.EncodeToString(keyBytes)); err != nil {
				t.Fatalf("signFile(%s): %v", name, err)
			}
			signedBytes, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			var got cores.Manifest
			if err := json.Unmarshal(signedBytes, &got); err != nil {
				t.Fatal(err)
			}
			if err := cores.VerifySignature(base64.StdEncoding.EncodeToString(pub), got); err != nil {
				t.Fatalf("VerifySignature(%s): %v", name, err)
			}
		})
	}
}
