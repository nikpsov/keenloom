package keendnscloud

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"time"
)

const probeTimeout = 3 * time.Second

// defaultProbeHosts — реальные HTTPS-узлы облака Keenetic/Netcraze для быстрой TCP-проверки (:443).
var defaultProbeHosts = []string{
	"cloud.keenetic.net:443",
	"broker.keenetic.cloud:443",
}

// DefaultProbeDirect проверяет доступность облака Keenetic напрямую (в обход KL_KDNS через BypassMark).
func DefaultProbeDirect(ctx context.Context, addrs []string) bool {
	dialer := &net.Dialer{
		Timeout: probeTimeout,
		Control: probeSocketControl("", BypassMark),
	}
	return probeEndpoints(ctx, dialer, probeCandidates(addrs))
}

// DefaultProbeTunnel проверяет сквозную доступность облака Keenetic через конкретный интерфейс туннеля.
// Использует Mark (таблица 1096) + SO_BINDTODEVICE, чтобы работать и для туннелей без default в main.
func DefaultProbeTunnel(ctx context.Context, iface string, addrs []string) bool {
	if !ValidInterface(iface) {
		return false
	}
	dialer := &net.Dialer{
		Timeout: probeTimeout,
		Control: probeSocketControl(iface, Mark),
	}
	return probeEndpoints(ctx, dialer, probeCandidates(addrs))
}

func probeCandidates(addrs []string) []string {
	out := make([]string, 0, 4)
	// Сначала используем конкретные /32 IPv4 облачных серверов (не зависит от DNS внутри туннеля).
	for _, a := range addrs {
		if strings.Contains(a, "/") {
			continue
		}
		if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
			out = append(out, net.JoinHostPort(ip.String(), "443"))
			if len(out) >= 2 {
				break
			}
		}
	}
	return append(out, defaultProbeHosts...)
}

func probeEndpoints(ctx context.Context, dialer *net.Dialer, endpoints []string) bool {
	for _, ep := range endpoints {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		conn, err := dialer.DialContext(pctx, "tcp4", ep)
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}
