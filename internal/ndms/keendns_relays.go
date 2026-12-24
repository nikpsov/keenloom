package ndms

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const keendnsAbsentBackoff = time.Hour

type keendnsCache struct {
	mu               sync.Mutex
	ndnsAbsentUntil  time.Time
	cloudAbsentUntil time.Time
}

// GetKeenDNSRelays возвращает IPv4-адреса и домены реле-серверов облака Keenetic/Netcraze
// из RCI (/show/ndns и /show/cloud). При 404 запоминает паузу на час, чтобы не спамить NDMS.
func (c *Client) GetKeenDNSRelays(ctx context.Context) ([]netip.Addr, []string, error) {
	if c == nil {
		return nil, nil, nil
	}
	var addrs []netip.Addr
	var domains []string
	seenIP := make(map[netip.Addr]bool)
	seenDom := make(map[string]bool)

	addIP := func(ip netip.Addr) {
		ip = ip.Unmap()
		if !ip.Is4() || seenIP[ip] {
			return
		}
		seenIP[ip] = true
		addrs = append(addrs, ip)
	}
	addDom := func(d string) {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seenDom[d] {
			return
		}
		seenDom[d] = true
		domains = append(domains, d)
	}

	var firstErr error
	if !c.isNDNSAbsent() {
		var raw json.RawMessage
		err := c.Get(ctx, "/show/ndns", &raw)
		if err != nil {
			if isRCIStatus404(err) {
				c.markNDNSAbsent()
			} else {
				firstErr = err
			}
		} else {
			ips, doms := parseNDNSRelays(raw)
			for _, ip := range ips {
				addIP(ip)
			}
			for _, d := range doms {
				addDom(d)
			}
		}
	}

	if !c.isCloudAbsent() {
		var raw json.RawMessage
		err := c.Get(ctx, "/show/cloud", &raw)
		if err != nil {
			if isRCIStatus404(err) {
				c.markCloudAbsent()
			} else if firstErr == nil {
				firstErr = err
			}
		} else {
			for _, ip := range parseCloudTargetIPs(raw) {
				addIP(ip)
			}
		}
	}

	if len(addrs) > 0 || len(domains) > 0 {
		return addrs, domains, nil
	}
	return nil, nil, firstErr
}

func isRCIStatus404(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "HTTP 404") || strings.Contains(s, "404 Not Found")
}

func (c *Client) isNDNSAbsent() bool {
	c.keendns.mu.Lock()
	defer c.keendns.mu.Unlock()
	return time.Now().Before(c.keendns.ndnsAbsentUntil)
}

func (c *Client) markNDNSAbsent() {
	c.keendns.mu.Lock()
	c.keendns.ndnsAbsentUntil = time.Now().Add(keendnsAbsentBackoff)
	c.keendns.mu.Unlock()
}

func (c *Client) isCloudAbsent() bool {
	c.keendns.mu.Lock()
	defer c.keendns.mu.Unlock()
	return time.Now().Before(c.keendns.cloudAbsentUntil)
}

func (c *Client) markCloudAbsent() {
	c.keendns.mu.Lock()
	c.keendns.cloudAbsentUntil = time.Now().Add(keendnsAbsentBackoff)
	c.keendns.mu.Unlock()
}

func parseNDNSRelays(raw []byte) ([]netip.Addr, []string) {
	var v struct {
		TTP struct {
			Tunnel []struct {
				Target       string `json:"target"`
				TargetRemote string `json:"target-remote"`
			} `json:"tunnel"`
		} `json:"ttp"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, nil
	}
	var ips []netip.Addr
	var doms []string
	for _, t := range v.TTP.Tunnel {
		if remote := strings.TrimSpace(t.TargetRemote); remote != "" {
			host := remote
			if h, _, err := net.SplitHostPort(remote); err == nil {
				host = h
			}
			if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
				ips = append(ips, ip)
			}
		}
		if target := strings.TrimSpace(t.Target); target != "" {
			host := target
			if h, _, err := net.SplitHostPort(target); err == nil {
				host = h
			}
			host = strings.ToLower(strings.TrimSpace(host))
			if host != "" {
				if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
					ips = append(ips, ip)
				} else {
					doms = append(doms, host)
				}
			}
		}
	}
	return ips, doms
}

func parseCloudTargetIPs(raw []byte) []netip.Addr {
	var v struct {
		TargetHost  string          `json:"target-host"`
		TargetHostU string          `json:"target_host"`
		TargetList  json.RawMessage `json:"target-list"`
		TargetListU json.RawMessage `json:"target_list"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	var out []netip.Addr
	addToken := func(tok string) {
		s := strings.TrimSpace(tok)
		if s == "" {
			return
		}
		if h, _, err := net.SplitHostPort(s); err == nil {
			s = h
		}
		if ip, err := netip.ParseAddr(s); err == nil && ip.Is4() {
			out = append(out, ip)
		}
	}
	addFromString := func(s string) {
		for _, f := range strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
		}) {
			addToken(f)
		}
	}
	ingestList := func(rm json.RawMessage) {
		if len(rm) == 0 {
			return
		}
		var str string
		if err := json.Unmarshal(rm, &str); err == nil {
			addFromString(str)
			return
		}
		var arr []string
		if err := json.Unmarshal(rm, &arr); err == nil {
			for _, item := range arr {
				addFromString(item)
			}
		}
	}
	addToken(v.TargetHost)
	addToken(v.TargetHostU)
	ingestList(v.TargetList)
	ingestList(v.TargetListU)
	return out
}
