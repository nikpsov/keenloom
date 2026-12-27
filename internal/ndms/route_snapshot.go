package ndms

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// RoutePlan содержит только назначения последней попытки применения.
// Адреса и пользовательские имена не попадают в сводку.
type RoutePlan struct {
	Interface        string
	ViaExit          bool
	Desired, Applied []string
}

func RouteSnapshot(plans []RoutePlan) []string {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return []string{"routes table=main status=unavailable"}
	}
	defer f.Close()
	return compareRoutes(f, plans, binary.NativeEndian)
}

type routeKey struct{ iface, cidr string }

func compareRoutes(r io.Reader, plans []RoutePlan, order binary.ByteOrder) []string {
	// Храним только интересующие нас префиксы, даже при большой таблице.
	hits := map[routeKey]int{}
	targets := map[string]bool{}
	for _, p := range plans {
		for _, routes := range [][]string{p.Desired, p.Applied} {
			for _, cidr := range routes {
				hits[routeKey{p.Interface, cidr}] = 0
				targets[cidr] = false
			}
		}
	}
	sc := bufio.NewScanner(r)
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), "Iface") {
		return []string{"routes table=main status=unavailable"}
	}
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 {
			return []string{"routes table=main status=incomplete"}
		}
		dest, e1 := strconv.ParseUint(f[1], 16, 32)
		flags, e2 := strconv.ParseUint(f[3], 16, 32)
		mask, e3 := strconv.ParseUint(f[7], 16, 32)
		if e1 != nil || e2 != nil || e3 != nil {
			return []string{"routes table=main status=incomplete"}
		}
		if flags&1 == 0 || flags&0x200 != 0 {
			continue
		}
		var ip, maskBytes [4]byte
		order.PutUint32(ip[:], uint32(dest))
		order.PutUint32(maskBytes[:], uint32(mask))
		bits, width := net.IPMask(maskBytes[:]).Size()
		if width != 32 {
			continue
		}
		cidr := netip.PrefixFrom(netip.AddrFrom4(ip), bits).String()
		if _, ok := targets[cidr]; !ok {
			continue
		}
		targets[cidr] = true
		k := routeKey{f[0], cidr}
		if _, ok := hits[k]; ok {
			hits[k]++
		}
	}
	if sc.Err() != nil {
		return []string{"routes table=main status=incomplete"}
	}
	var lines []string
	for i, p := range plans {
		if p.Interface == "" {
			lines = append(lines, fmt.Sprintf("routes#%d table=main status=unresolved", i+1))
			continue
		}
		desired := map[string]bool{}
		scope := "wireguard"
		if p.ViaExit {
			scope = "endpoint"
		}
		var matched, missing, other, duplicates, stale int
		for _, cidr := range p.Desired {
			if desired[cidr] {
				continue
			}
			desired[cidr] = true
			n := hits[routeKey{p.Interface, cidr}]
			if n > 0 {
				matched++
				duplicates += n - 1
			} else if targets[cidr] {
				other++
			} else {
				missing++
			}
		}
		for _, cidr := range p.Applied {
			if !desired[cidr] && hits[routeKey{p.Interface, cidr}] > 0 {
				stale++
			}
		}
		lines = append(lines, fmt.Sprintf("routes#%d scope=%s table=main expected=%d matched=%d missing=%d other_interface=%d duplicates=%d stale=%d", i+1, scope, len(desired), matched, missing, other, duplicates, stale))
	}
	return lines
}
