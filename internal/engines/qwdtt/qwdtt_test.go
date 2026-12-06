package qwdtt

import (
	"strings"
	"testing"
)

func TestQWDTTLinkCanonicalQueryRoundTrip(t *testing.T) {
	enc, err := EncodeLink(LinkPayload{
		Scheme:     "qwdtt",
		Name:       "Home Router",
		Host:       "109.106.138.237",
		DTLSPort:   55000,
		RawPort:    55001,
		ClientPort: 9000,
		Workers:    27,
		Mode:       "raw",
		Password:   "aab0682515ccb98c17886b95",
		VKHashes:   []string{"https://vk.ru/call/join/AbCdEf123"},
	})
	if err != nil {
		t.Fatalf("EncodeLink qwdtt: %v", err)
	}
	if !strings.HasPrefix(enc, "qwdtt://config?") || !strings.Contains(enc, "raw=55001") {
		t.Fatalf("expected canonical qwdtt://config?...&raw=55001, got %q", enc)
	}
	dec, err := DecodeLink(enc)
	if err != nil {
		t.Fatalf("DecodeLink qwdtt: %v", err)
	}
	if dec.Host != "109.106.138.237" || dec.DTLSPort != 55000 || dec.RawPort != 55001 || dec.Workers != 27 || dec.Mode != "raw" ||
		dec.Password != "aab0682515ccb98c17886b95" || dec.Name != "Home Router" ||
		len(dec.VKHashes) != 1 || dec.VKHashes[0] != "AbCdEf123" {
		t.Fatalf("unexpected canonical roundtrip: %+v", dec)
	}
}

func TestQWDTTLinkColonAndJSONRoundTrip(t *testing.T) {
	// Colon IPv4 format
	raw := "qwdtt://1.2.3.4:56100:56101:9000:pass123:https://vk.ru/call/join/AbCdEf123"
	dec, err := DecodeLink(raw)
	if err != nil {
		t.Fatalf("DecodeLink colon: %v", err)
	}
	if dec.Host != "1.2.3.4" || dec.DTLSPort != 56100 || dec.Password != "pass123" || len(dec.VKHashes) != 1 || dec.VKHashes[0] != "AbCdEf123" {
		t.Fatalf("unexpected colon decode: %+v", dec)
	}

	// Legacy wdtt:// + IPv6 base64 JSON round-trip
	enc6, err := EncodeLink(LinkPayload{
		Scheme:   "wdtt",
		Host:     "2001:db8::1",
		DTLSPort: 56000,
		Password: "pw6",
		VKHashes: []string{"vk.com/call/join/HashXYZ"},
	})
	if err != nil {
		t.Fatalf("EncodeLink ipv6: %v", err)
	}
	dec6, err := DecodeLink(enc6)
	if err != nil {
		t.Fatalf("DecodeLink ipv6: %v", err)
	}
	if dec6.Scheme != "wdtt" || dec6.Host != "2001:db8::1" || dec6.VKHashes[0] != "HashXYZ" {
		t.Fatalf("unexpected ipv6 roundtrip: %+v", dec6)
	}
}

func FuzzDecodeQWDTTLink(f *testing.F) {
	f.Add("qwdtt://1.2.3.4:56100:56101:9000:pw:abc")
	f.Add("wdtt://invalid")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = DecodeLink(s)
	})
}
