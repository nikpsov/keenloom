package routing

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

var fetchFailed = errors.New("не удалось загрузить подписку по HTTPS с публичного адреса")
var excluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func publicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range excluded {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// Dial the checked IP, keeping the original hostname for HTTPS verification.
func subscriptionDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, fetchFailed
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if e != nil {
		return nil, fetchFailed
	}
	var dialer net.Dialer
	for _, ip := range ips {
		ip = ip.Unmap()
		if !publicIPv4(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, fetchFailed
}
func fetch(ctx context.Context, link string) ([]byte, error) {
	u, e := url.Parse(link)
	if e != nil || len(link) > 8192 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, fetchFailed
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if e != nil {
		return nil, fetchFailed
	}
	client := http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: subscriptionDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, e := client.Do(req)
	if e != nil {
		return nil, fetchFailed
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fetchFailed
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, maxImport+1))
	if e != nil || len(body) > maxImport {
		return nil, fetchFailed
	}
	return body, nil
}
