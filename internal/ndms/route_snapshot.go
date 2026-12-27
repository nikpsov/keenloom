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
	// Нумерация действует в пределах снимка. Сырые имена и адреса не выводятся.
	targets := map[string]string{}
	nets := map[string]int{}
	devices := map[string]int{}
	alias := func(index map[string]int, key string) int {
		if index[key] == 0 {
			index[key] = len(index) + 1
		}
		return index[key]
	}
	for _, p := range plans {
		for _, routes := range [][]string{p.Desired, p.Applied} {
			for _, cidr := range routes {
				hits[routeKey{p.Interface, cidr}] = 0
				targets[cidr] = ""
				alias(nets, cidr)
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
		if targets[cidr] == "" {
			targets[cidr] = f[0]
		}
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
		var details []string
		problems := 0
		detail := func(cidr, reason, actual string) {
			problems++
			if len(details) >= 16 {
				return
			}
			_, mask, _ := strings.Cut(cidr, "/")
			if prefix, err := strconv.Atoi(mask); err == nil && prefix >= 0 && prefix <= 32 {
				got := "none"
				if actual != "" {
					got = fmt.Sprintf("if-%d", alias(devices, actual))
				}
				details = append(details, fmt.Sprintf("routes#%d %s net-%d/%d expected=if-%d actual=%s", i+1, reason, nets[cidr], prefix, alias(devices, p.Interface), got))
			}
		}
		for _, cidr := range p.Desired {
			if desired[cidr] {
				continue
			}
			desired[cidr] = true
			n := hits[routeKey{p.Interface, cidr}]
			if n > 0 {
				matched++
				duplicates += n - 1
				if n > 1 {
					detail(cidr, "duplicate", p.Interface)
				}
			} else if targets[cidr] != "" {
				other++
				detail(cidr, "other_interface", targets[cidr])
			} else {
				missing++
				detail(cidr, "missing", "")
			}
		}
		for _, cidr := range p.Applied {
			if !desired[cidr] && hits[routeKey{p.Interface, cidr}] > 0 {
				stale++
				detail(cidr, "stale", p.Interface)
			}
		}
		lines = append(lines, fmt.Sprintf("routes#%d scope=%s table=main expected=%d matched=%d missing=%d other_interface=%d duplicates=%d stale=%d", i+1, scope, len(desired), matched, missing, other, duplicates, stale))
		lines = append(lines, details...)
		if problems > len(details) {
			lines = append(lines, fmt.Sprintf("routes#%d omitted=%d", i+1, problems-len(details)))
		}
	}
	return lines
}
