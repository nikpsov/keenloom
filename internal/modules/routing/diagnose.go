package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type DiagnoseRequest struct {
	Host      string `json:"host"`
	DeviceMAC string `json:"deviceMac,omitempty"`
	CheckExit bool   `json:"checkExit,omitempty"`
}

type DiagnoseMatchedRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"` // 1-based позиция в списке правил
	Reason   string `json:"reason"`
}

type DiagnoseResult struct {
	Input          string               `json:"input"`
	NormalizedHost string               `json:"normalizedHost"`
	IsIP           bool                 `json:"isIp"`
	DeviceName     string               `json:"deviceName,omitempty"`
	MatchedRule    *DiagnoseMatchedRule `json:"matchedRule,omitempty"`
	Target         string               `json:"target"`
	TargetLabel    string               `json:"targetLabel"`
	BypassKernel   bool                 `json:"bypassKernel"`
	Explanation    string               `json:"explanation"`
	DelayMs        *int                 `json:"delayMs,omitempty"`
	ExitIP         string               `json:"exitIp,omitempty"`
	ProbeError     string               `json:"probeError,omitempty"`
}

// DiagnoseHost выполняет трассировку домена или IPv4 по активным правилам сверху вниз
// (с учётом устройства/политики, пресетов, своих списков и тегов GeoSite/GeoIP)
// и при запущенном ядре может измерить задержку выхода и реальный внешний IP.
func (m *Manager) DiagnoseHost(ctx context.Context, req DiagnoseRequest) (DiagnoseResult, error) {
	raw := strings.TrimSpace(req.Host)
	if raw == "" {
		return DiagnoseResult{}, fmt.Errorf("укажите домен или IP-адрес для проверки")
	}

	cfg := m.store.Get()
	snap := m.Snapshot(ctx)

	var dev *DeviceInfo
	if mac := normalizeMAC(req.DeviceMAC); mac != "" {
		for i := range snap.Devices {
			if snap.Devices[i].MAC == mac {
				d := snap.Devices[i]
				dev = &d
				break
			}
		}
	}

	res := EvaluateHost(cfg, snap, m.listCache, raw, dev)

	// Если ядро запущено и выход идёт через VPN/подписку/группу — замеряем задержку через Clash API
	if m.isRunning() && res.Target != TargetDirect && res.Target != TargetBlock {
		m.stateMu.RLock()
		tag := m.targets[res.Target]
		m.stateMu.RUnlock()
		if tag == "" || tag == TargetBlock || tag == TargetDirect {
			res.ProbeError = "Выбранный выход недоступен"
			return res, nil
		}
		if delay, err := m.clash.ProbeDelay(ctx, tag); err == nil {
			res.DelayMs = &delay
		} else {
			res.ProbeError = err.Error()
		}
		if req.CheckExit {
			if ip, err := m.fetchExitIP(ctx, tag); err == nil {
				res.ExitIP = ip
			} else {
				res.ProbeError = err.Error()
			}
		}
	}

	return res, nil
}

// EvaluateHost — чистая детерминированная трассировка правил (100% тестируемая без запуска sing-box).
func EvaluateHost(cfg Config, snap RouterSnapshot, lc *ListCache, rawHost string, dev *DeviceInfo) DiagnoseResult {
	res := DiagnoseResult{
		Input:  rawHost,
		Target: TargetDirect,
	}
	if dev != nil {
		res.DeviceName = dev.Name
	}

	host := strings.TrimSpace(rawHost)
	if ip := net.ParseIP(host).To4(); ip != nil {
		res.NormalizedHost = ip.String()
		res.IsIP = true
	} else {
		cleaned := cleanDomain(strings.ToLower(host))
		if ip2 := net.ParseIP(cleaned).To4(); ip2 != nil {
			res.NormalizedHost = ip2.String()
			res.IsIP = true
		} else {
			res.NormalizedHost = cleaned
		}
	}

	var parsedIP net.IP
	if res.IsIP {
		parsedIP = net.ParseIP(res.NormalizedHost).To4()
	}

	seenFullVPNBelow := false
	for _, r := range cfg.Rules {
		if r.Enabled && r.Match.Kind == "all" && r.Target != TargetDirect {
			seenFullVPNBelow = true
			break
		}
	}

	seenNonDirect := false
	for idx, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		if !scopeMatchesDevice(r.Scope, dev) {
			if r.Target != TargetDirect {
				seenNonDirect = true
			}
			continue
		}

		reason, matched := matchHostAgainstRule(r, res.NormalizedHost, parsedIP, lc)
		if !matched {
			if r.Target != TargetDirect {
				seenNonDirect = true
			}
			continue
		}

		res.MatchedRule = &DiagnoseMatchedRule{
			ID:       r.ID,
			Name:     r.Name,
			Priority: idx + 1,
			Reason:   reason,
		}
		res.Target = r.Target
		res.TargetLabel = resolveTargetHumanLabel(r.Target, cfg, snap.Interfaces)

		switch r.Target {
		case TargetDirect:
			// Проверяем, обходит ли правило sing-box целиком в ядре Linux
			if r.Match.Kind == "all" && !seenNonDirect {
				res.BypassKernel = true
				res.Explanation = "Сработало верхнее правило-исключение: трафик полностью обходит ядро sing-box (HWNAT / полная скорость)."
			} else if !seenFullVPNBelow || res.IsIP {
				res.BypassKernel = true
				res.Explanation = "Сработало правило «Напрямую»: трафик идёт в обход VPN на скорости ядра роутера (HWNAT)."
			} else {
				res.BypassKernel = false
				res.Explanation = "Сработало доменное исключение «Напрямую» поверх правила «Весь трафик» — обрабатывается через direct-выход ядра."
			}
		case TargetBlock:
			res.BypassKernel = false
			res.Explanation = "Доступ к этому адресу будет заблокирован правилом."
		default:
			res.BypassKernel = false
			res.Explanation = fmt.Sprintf("Трафик направляется через «%s» (селективный FakeIP / CIDR).", res.TargetLabel)
		}
		return res
	}

	res.Target = TargetDirect
	res.TargetLabel = "Напрямую (WAN)"
	res.BypassKernel = true
	res.Explanation = "Ни одно правило не совпало — трафик идёт напрямую в обход sing-box на полной скорости роутера (HWNAT)."
	return res
}

func scopeMatchesDevice(sc RuleScope, dev *DeviceInfo) bool {
	if sc.Kind == "" || sc.Kind == "all" || dev == nil {
		return true
	}
	switch sc.Kind {
	case "devices":
		for _, m := range sc.DeviceMACs {
			if normalizeMAC(m) == dev.MAC {
				return true
			}
		}
		return false
	case "policies":
		if dev.PolicyID == "" {
			return false
		}
		for _, p := range sc.PolicyIDs {
			if p == dev.PolicyID {
				return true
			}
		}
		return false
	case "segments":
		if dev.Interface == "" {
			return false
		}
		for _, s := range sc.Segments {
			if s == dev.Interface {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func matchHostAgainstRule(r Rule, host string, ip net.IP, lc *ListCache) (string, bool) {
	if r.Match.Kind == "all" {
		return "правило для всего трафика", true
	}

	// 1. Пользовательские записи (домены, суффиксы, ключевые слова, IP/CIDR)
	parsed := SplitEntries(r.Match.Entries)
	if ip != nil {
		for _, c := range parsed.CIDRs {
			if cidrContainsIP(c, ip) {
				return fmt.Sprintf("совпал со своим IP/подсетью %s", c), true
			}
		}
	} else if host != "" {
		for _, d := range parsed.Domains {
			if host == d {
				return fmt.Sprintf("совпал с точным доменом %s", d), true
			}
		}
		for _, s := range parsed.DomainSuffixes {
			if domainMatchesSuffix(host, s) {
				return fmt.Sprintf("совпал с доменом %s", s), true
			}
		}
		for _, kw := range parsed.DomainKeywords {
			if strings.Contains(host, kw) {
				return fmt.Sprintf("совпал с ключевым словом %q", kw), true
			}
		}
	}

	// 2. Пресеты сервисов (по встроенным доменам и подсетям)
	for _, pid := range r.Match.Presets {
		preset, ok := PresetByID(pid)
		if !ok {
			continue
		}
		if ip != nil {
			for _, c := range preset.FallbackCIDRs {
				if cidrContainsIP(c, ip) {
					return fmt.Sprintf("совпал с пресетом «%s» (%s)", preset.Name, c), true
				}
			}
		} else if host != "" {
			for _, s := range preset.FallbackDomains {
				if domainMatchesSuffix(host, s) {
					return fmt.Sprintf("совпал с пресетом «%s» (%s)", preset.Name, s), true
				}
			}
		}
	}

	// 3. Кэшированные теги geosite.dat / geoip.dat
	if lc != nil {
		for _, gt := range r.Match.GeoTags {
			tag := strings.ToLower(strings.TrimSpace(gt.Tag))
			if tag == "" {
				continue
			}
			if gt.Kind == "geoip" && ip != nil {
				if ext, ok := lc.LoadGeoIPTag(tag); ok {
					for _, c := range ext.CIDRs {
						if cidrContainsIP(c, ip) {
							return fmt.Sprintf("совпал с тегом geoip:%s (%s)", tag, c), true
						}
					}
				}
			} else if gt.Kind == "geosite" && ip == nil && host != "" {
				if ext, ok := lc.LoadGeoSiteTag(tag); ok {
					for _, d := range ext.Domains {
						if host == d {
							return fmt.Sprintf("совпал с тегом geosite:%s (%s)", tag, d), true
						}
					}
					for _, s := range ext.DomainSuffixes {
						if domainMatchesSuffix(host, s) {
							return fmt.Sprintf("совпал с тегом geosite:%s (%s)", tag, s), true
						}
					}
					for _, kw := range ext.DomainKeywords {
						if strings.Contains(host, kw) {
							return fmt.Sprintf("совпал с тегом geosite:%s (%q)", tag, kw), true
						}
					}
				}
			}
		}
	}

	return "", false
}

func domainMatchesSuffix(host, suffix string) bool {
	return host == suffix || strings.HasSuffix(host, "."+suffix)
}

func cidrContainsIP(cidr string, ip net.IP) bool {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	return ipNet.Contains(ip)
}

func resolveTargetHumanLabel(target string, cfg Config, ifaces []InterfaceTarget) string {
	switch {
	case target == TargetDirect:
		return "Напрямую (исключение)"
	case target == TargetBlock:
		return "Заблокировать"
	case strings.HasPrefix(target, "sub:"):
		id := strings.TrimPrefix(target, "sub:")
		for _, s := range cfg.Subscriptions {
			if s.ID == id {
				return "Подписка: " + s.Name
			}
		}
	case strings.HasPrefix(target, "conn:"):
		id := strings.TrimPrefix(target, "conn:")
		for _, c := range cfg.Connections {
			if c.ID == id {
				return c.Name
			}
		}
	case strings.HasPrefix(target, "group:"):
		id := strings.TrimPrefix(target, "group:")
		for _, g := range cfg.Groups {
			if g.ID == id {
				return "Группа: " + g.Name
			}
		}
	default:
		for _, it := range ifaces {
			if it.ID == target {
				return it.Name
			}
		}
	}
	return target
}

func targetToClashTag(target string) string {
	switch {
	case strings.HasPrefix(target, "sub:"):
		return "sub-" + sanitizeTag(strings.TrimPrefix(target, "sub:"))
	case strings.HasPrefix(target, "conn:"):
		return "conn-" + sanitizeTag(strings.TrimPrefix(target, "conn:"))
	case strings.HasPrefix(target, "group:"):
		return "grp-" + sanitizeTag(strings.TrimPrefix(target, "group:"))
	default:
		return ""
	}
}

func (m *Manager) fetchExitIP(ctx context.Context, tag string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.ipify.org?format=json", nil)
	if err != nil {
		return "", err
	}
	proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", DefaultProbePort), User: url.UserPassword(tag, "probe")}
	client := &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	var obj struct {
		IP string `json:"ip"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		return "", err
	}
	return strings.TrimSpace(obj.IP), nil
}
