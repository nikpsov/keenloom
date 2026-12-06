package mrtt

import (
	"testing"
)

func TestMRTTLinkRoundTripAndBindingGrant(t *testing.T) {
	orig := LinkPayload{
		Name:     "home-router",
		Host:     "home.keenetic.link",
		PeerPort: 56000,
		Password: "secret-user-pw-123",
		Workers:  9,
		SA: &ServerAccess{
			Pin:      "sha256/abcDEF123456==",
			Provider: "max",
			BindPort: 56002,
			DNS:      "t.example.org",
			DNSKey:   "0123456789abcdef0123456789abcdef",
		},
	}

	encoded, err := EncodeLink(orig)
	if err != nil {
		t.Fatalf("EncodeLink: %v", err)
	}
	decoded, err := DecodeLink(encoded)
	if err != nil {
		t.Fatalf("DecodeLink: %v", err)
	}
	if decoded.Host != orig.Host || decoded.Password != orig.Password || decoded.SA == nil || decoded.SA.Pin != orig.SA.Pin || decoded.SA.Provider != "max" {
		t.Fatalf("round-trip mismatch: got %+v", decoded)
	}

	g1 := DeriveBindingGrant("vk", "pw1")
	g2 := DeriveBindingGrant("vk", "pw1")
	g3 := DeriveBindingGrant("max", "pw1")
	if len(g1) != 43 || g1 != g2 || g1 == g3 {
		t.Fatalf("unexpected grants: g1=%q g3=%q", g1, g3)
	}
}

func TestEnsureServerTLSIdempotent(t *testing.T) {
	dir := t.TempDir()
	_, _, _, pin1, err := EnsureServerTLS(dir, "home.keenetic.link")
	if err != nil {
		t.Fatalf("EnsureServerTLS 1: %v", err)
	}
	_, _, _, pin2, err := EnsureServerTLS(dir, "home.keenetic.link")
	if err != nil {
		t.Fatalf("EnsureServerTLS 2: %v", err)
	}
	if pin1 == "" || pin1 != pin2 {
		t.Fatalf("expected stable TLS pin, got %q vs %q", pin1, pin2)
	}
}

func FuzzDecodeMRTTLink(f *testing.F) {
	f.Add("mrtt://invalid")
	f.Add("not-a-link")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = DecodeLink(s)
	})
}
