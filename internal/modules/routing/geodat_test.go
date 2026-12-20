package routing

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/netctrl"
)

func protoVarint(fieldNum uint64, val uint64) []byte {
	var b bytes.Buffer
	var tmp [10]byte
	n := binary.PutUvarint(tmp[:], (fieldNum<<3)|0)
	b.Write(tmp[:n])
	n = binary.PutUvarint(tmp[:], val)
	b.Write(tmp[:n])
	return b.Bytes()
}

func protoBytes(fieldNum uint64, payload []byte) []byte {
	var b bytes.Buffer
	var tmp [10]byte
	n := binary.PutUvarint(tmp[:], (fieldNum<<3)|2)
	b.Write(tmp[:n])
	n = binary.PutUvarint(tmp[:], uint64(len(payload)))
	b.Write(tmp[:n])
	b.Write(payload)
	return b.Bytes()
}

func buildTestGeoSiteDat(t *testing.T, dir string) string {
	t.Helper()
	var yt bytes.Buffer
	yt.Write(protoBytes(1, []byte("YOUTUBE")))
	// RootDomain (2) -> suffix
	var d1 bytes.Buffer
	d1.Write(protoVarint(1, 2))
	d1.Write(protoBytes(2, []byte("youtube.com")))
	yt.Write(protoBytes(2, d1.Bytes()))
	// Full (3) -> exact
	var d2 bytes.Buffer
	d2.Write(protoVarint(1, 3))
	d2.Write(protoBytes(2, []byte("studio.youtube.com")))
	yt.Write(protoBytes(2, d2.Bytes()))
	// Plain (0) -> keyword
	var d3 bytes.Buffer
	d3.Write(protoVarint(1, 0))
	d3.Write(protoBytes(2, []byte("googlevideo")))
	yt.Write(protoBytes(2, d3.Bytes()))
	// Regex (1) -> должен пропускаться ради RAM/CPU
	var d4 bytes.Buffer
	d4.Write(protoVarint(1, 1))
	d4.Write(protoBytes(2, []byte(`^r[0-9]+\.googlevideo\.com$`)))
	yt.Write(protoBytes(2, d4.Bytes()))

	var other bytes.Buffer
	other.Write(protoBytes(1, []byte("CATEGORY-ADS")))
	var o1 bytes.Buffer
	o1.Write(protoVarint(1, 2))
	o1.Write(protoBytes(2, []byte("ads.example.com")))
	other.Write(protoBytes(2, o1.Bytes()))

	var root bytes.Buffer
	root.Write(protoBytes(1, yt.Bytes()))
	root.Write(protoBytes(1, other.Bytes()))

	path := filepath.Join(dir, "geosite.dat")
	if err := os.WriteFile(path, root.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func buildTestGeoIPDat(t *testing.T, dir string) string {
	t.Helper()
	var ru bytes.Buffer
	ru.Write(protoBytes(1, []byte("RU")))
	var c1 bytes.Buffer
	c1.Write(protoBytes(1, net.ParseIP("5.255.255.0").To4()))
	c1.Write(protoVarint(2, 24))
	ru.Write(protoBytes(2, c1.Bytes()))
	// IPv6 запись (16 байт) — должна игнорироваться в IPv4-first режиме
	var c2 bytes.Buffer
	c2.Write(protoBytes(1, net.ParseIP("2a02:6b8::").To16()))
	c2.Write(protoVarint(2, 32))
	ru.Write(protoBytes(2, c2.Bytes()))

	var root bytes.Buffer
	root.Write(protoBytes(1, ru.Bytes()))

	path := filepath.Join(dir, "geoip.dat")
	if err := os.WriteFile(path, root.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStreamingGeoDatExtractorAndCompile(t *testing.T) {
	dir := t.TempDir()
	gsPath := buildTestGeoSiteDat(t, dir)
	giPath := buildTestGeoIPDat(t, dir)

	tags, err := ListGeoDatTags(gsPath, "geosite")
	if err != nil || len(tags) != 2 {
		t.Fatalf("ListGeoDatTags failed: err=%v tags=%#v", err, tags)
	}
	if tags[0].Tag != "category-ads" || tags[1].Tag != "youtube" || tags[1].Count != 4 {
		t.Fatalf("unexpected tags: %#v", tags)
	}

	sites, err := ExtractGeoSiteTags(gsPath, []string{"youtube"}, 100)
	if err != nil {
		t.Fatalf("ExtractGeoSiteTags failed: %v", err)
	}
	yt := sites["youtube"]
	if len(yt.Domains) != 1 || yt.Domains[0] != "studio.youtube.com" {
		t.Fatalf("unexpected domains: %#v", yt.Domains)
	}
	if len(yt.DomainSuffixes) != 1 || yt.DomainSuffixes[0] != "youtube.com" {
		t.Fatalf("unexpected suffixes: %#v", yt.DomainSuffixes)
	}
	if len(yt.DomainKeywords) != 1 || yt.DomainKeywords[0] != "googlevideo" {
		t.Fatalf("unexpected keywords: %#v", yt.DomainKeywords)
	}

	ips, err := ExtractGeoIPTags(giPath, []string{"ru"}, 100)
	if err != nil {
		t.Fatalf("ExtractGeoIPTags failed: %v", err)
	}
	if len(ips["ru"].CIDRs) != 1 || ips["ru"].CIDRs[0] != "5.255.255.0/24" {
		t.Fatalf("unexpected geoip cidrs: %#v", ips["ru"].CIDRs)
	}

	// Сохраняем нарезанные теги в ListCache и проверяем Compile + Multi-hop chain + мульти-сегментный фаервол
	lc := NewListCache(filepath.Join(dir, "lists"))
	if err := lc.SaveGeoSiteTag(yt); err != nil {
		t.Fatal(err)
	}
	if err := lc.SaveGeoIPTag(ips["ru"]); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Settings.Segments = []string{"Bridge0", "Bridge1"}
	cfg.Settings.IncludeServerTunnels = true
	cfg.Connections = []Connection{
		{ID: "nl", Name: "NL", Kind: "link", Protocol: "vless", Server: "nl.example.com", Outbound: map[string]any{"type": "vless", "server": "nl.example.com", "server_port": 443, "uuid": "u1"}},
	}
	cfg.Groups = []OutboundGroup{
		{ID: "chain1", Name: "VK TURN -> NL", Mode: "chain", Members: []string{"exit:vk1", "conn:nl"}},
	}
	cfg.Rules = []Rule{
		{
			ID:      "r_ru",
			Name:    "РФ напрямую",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "list", GeoTags: []GeoTagRef{{Kind: "geoip", Tag: "ru"}}},
			Target:  TargetDirect,
		},
		{
			ID:      "r_yt",
			Name:    "YouTube через цепочку",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "list", GeoTags: []GeoTagRef{{Kind: "geosite", Tag: "youtube"}}},
			Target:  "group:chain1",
		},
		{
			ID:      "r_all",
			Name:    "Остальное в NL",
			Enabled: true,
			Scope:   RuleScope{Kind: "all"},
			Match:   RuleMatch{Kind: "all"},
			Target:  "conn:nl",
		},
	}

	snap := RouterSnapshot{
		Segments: []SegmentInfo{
			{ID: "Bridge0", Description: "Home", KernelIface: "br0", CIDR: "192.168.1.0/24"},
			{ID: "Bridge1", Description: "Guest", KernelIface: "br1", CIDR: "192.168.2.0/24"},
		},
		ServerTuns: []string{"opkgtun6"},
		Interfaces: []InterfaceTarget{
			{ID: "exit:vk1", Kind: "exit", Name: "VK TURN", KernelIface: "opkgtun5", Available: true},
		},
	}

	plan, err := Compile(CompileInput{
		Config:     cfg,
		Snapshot:   snap,
		ActiveCore: CoreFull,
		RunDir:     "/var/run/keenloom/routing",
		ListCache:  lc,
	})
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if len(plan.Firewall.BypassDstCIDRs) != 1 || plan.Firewall.BypassDstCIDRs[0] != "5.255.255.0/24" {
		t.Fatalf("geoip:ru should promote into KL_BYPASS_NET, got %#v", plan.Firewall.BypassDstCIDRs)
	}

	script := netctrl.RenderNetfilterHookComplete(nil, nil, &plan.Firewall, "/var/run/keenloom/netfilter.lock")
	for _, ifc := range []string{"-i br0", "-i br1", "-i opkgtun6"} {
		if !strings.Contains(script, ifc+" -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_DNS") {
			t.Fatalf("missing per-segment DNS jump for %s", ifc)
		}
		if !strings.Contains(script, ifc+" -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_TCP") {
			t.Fatalf("missing per-segment TCP jump for %s", ifc)
		}
		if !strings.Contains(script, ifc+" -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_UDP") {
			t.Fatalf("missing per-segment UDP jump for %s", ifc)
		}
	}
}
