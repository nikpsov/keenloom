package hub

import (
	"crypto/rand"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

func normalizeCIDRList(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		canon, _, _, err := ndms.NormalizeNetworkCIDR(raw)
		if err != nil || seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, canon)
	}
	return out
}

func filterSafeSubnets(reported, hubLocal []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range reported {
		if ndms.IsDangerousRouteCIDR(raw) {
			continue
		}
		canon, _, _, err := ndms.NormalizeNetworkCIDR(raw)
		if err != nil || seen[canon] {
			continue
		}
		if overlapsAny(canon, hubLocal) {
			continue
		}
		seen[canon] = true
		out = append(out, canon)
	}
	return out
}

func overlapsAny(cidr string, list []string) bool {
	for _, other := range list {
		if ndms.CIDRsOverlap(cidr, other) {
			return true
		}
	}
	return false
}

func isLANInterface(name string) bool {
	return strings.HasPrefix(name, "Bridge") || strings.HasPrefix(name, "Home") || strings.HasPrefix(name, "Guest")
}

func toSet(in []string) map[string]bool {
	m := make(map[string]bool, len(in))
	for _, s := range in {
		m[s] = true
	}
	return m
}

func equalStringSlices(a, b []string) bool {
	return slices.Equal(a, b)
}

func pickFreeUDPPort(start int) int {
	used := netctrl.ScanSystemPorts()
	for p := start; p < start+200 && p <= 65535; p++ {
		if !used.UDP[p] {
			return p
		}
	}
	return start
}

func pickFreeTCPPort(start int) int {
	used := netctrl.ScanSystemPorts()
	for p := start; p < start+200 && p <= 65535; p++ {
		if !used.TCP[p] {
			return p
		}
	}
	return start
}

// generateDefaultASC генерирует случайный валидный набор параметров обфускации AmneziaWG 1.0
// (совместимый со всеми прошивками KeeneticOS 5.0.x / 5.1.x / 5.2.x).
func generateDefaultASC() *ndms.WireGuardASC {
	jc := randIntRange(3, 6)
	jmin := randIntRange(40, 55)
	jmax := randIntRange(70, 110)
	s1 := randIntRange(15, 120)
	s2 := randIntRange(15, 120)
	// Инвариант AmneziaWG: handshake init (148 B) и handshake response (92 B) отличаются на 56 байт,
	// поэтому s1+56 != s2 гарантирует различимость типов пакетов после добавления мусорного префикса.
	for s1+56 == s2 {
		s2 = randIntRange(15, 120)
	}
	usedH := map[int]bool{}
	nextH := func() int {
		for {
			h := randIntRange(5, 2147483647)
			if !usedH[h] {
				usedH[h] = true
				return h
			}
		}
	}
	return &ndms.WireGuardASC{
		Jc:   jc,
		Jmin: jmin,
		Jmax: jmax,
		S1:   s1,
		S2:   s2,
		H1:   nextH(),
		H2:   nextH(),
		H3:   nextH(),
		H4:   nextH(),
	}
}

func randIntRange(minVal, maxVal int) int {
	if maxVal <= minVal {
		return minVal
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(maxVal-minVal+1)))
	if err != nil {
		return minVal
	}
	return minVal + int(n.Int64())
}

const ndmsCacheTTL = 5 * time.Minute

func equalStringMap(a, b map[string]string) bool {
	return maps.Equal(a, b)
}

func samePeerRoutes(a, b []RemotePeerInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].TunnelIP != b[i].TunnelIP {
			return false
		}
	}
	return true
}

func equalRemotePeers(a, b []RemotePeerInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name || a[i].TunnelIP != b[i].TunnelIP ||
			a[i].Online != b[i].Online || a[i].Model != b[i].Model || a[i].DisplayModel != b[i].DisplayModel ||
			a[i].ModelOverride != b[i].ModelOverride || a[i].OSVersion != b[i].OSVersion ||
			a[i].KeenloomVer != b[i].KeenloomVer || a[i].RemoteAdmin != b[i].RemoteAdmin ||
			a[i].KeenloomPort != b[i].KeenloomPort || a[i].NDMSHTTPPort != b[i].NDMSHTTPPort ||
			a[i].VirtualSubnet != b[i].VirtualSubnet || a[i].VirtualSourceBridge != b[i].VirtualSourceBridge ||
			a[i].VirtualSourceCIDR != b[i].VirtualSourceCIDR ||
			!slices.Equal(a[i].Services, b[i].Services) ||
			!equalStringSlices(a[i].Subnets, b[i].Subnets) || !equalStringMap(a[i].SubnetNames, b[i].SubnetNames) {
			return false
		}
	}
	return true
}
