package turnbroker

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"
)

// BindOptions задаёт привязку исходящих соединений turnbroker к конкретному Linux-интерфейсу WAN
// и прямым DNS-серверам (в обход локального ndnproxy роутера).
type BindOptions struct {
	Interface  string   // Linux-имя интерфейса (например, eth3, ppp0)
	DNSServers []string // IPv4 DNS модема; если пусто — используются резервные публичные (Yandex DNS)
}

var defaultBoundDNS = []string{"77.88.8.8", "77.88.8.1"}

// newBoundDialer создаёт net.Dialer с SO_BINDTODEVICE и прямым Go DNS-резолвером через тот же интерфейс.
func newBoundDialer(opts BindOptions, timeout time.Duration) *net.Dialer {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctrl := bindSocketToDevice(strings.TrimSpace(opts.Interface))
	d := &net.Dialer{
		Timeout: timeout,
		Control: ctrl,
	}
	if strings.TrimSpace(opts.Interface) != "" {
		servers := normalizeDNSServers(opts.DNSServers)
		dnsDialer := &net.Dialer{Timeout: 5 * time.Second, Control: ctrl}
		d.Resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				var lastErr error
				for _, srv := range servers {
					conn, err := dnsDialer.DialContext(ctx, network, net.JoinHostPort(srv, "53"))
					if err == nil {
						return conn, nil
					}
					lastErr = err
				}
				return nil, lastErr
			},
		}
	}
	return d
}

// newBoundHTTPClient создаёт одноразовый http.Client с DisableKeepAlives и SO_BINDTODEVICE.
func newBoundHTTPClient(opts BindOptions, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	d := newBoundDialer(opts, timeout)
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:         d.DialContext,
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}

func normalizeDNSServers(in []string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, s := range in {
		s = strings.TrimSpace(s)
		if ip := net.ParseIP(s); ip != nil && ip.To4() != nil && !seen[ip.String()] {
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	for _, fb := range defaultBoundDNS {
		if !seen[fb] {
			seen[fb] = true
			out = append(out, fb)
		}
	}
	return out
}
