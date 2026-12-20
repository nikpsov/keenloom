package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxSubscriptionBytes = 2 << 20 // 2 МиБ — защита от обрезанных/огромных ответов
	maxSubServers        = 256
)

type FetchSubResult struct {
	Servers  []ParsedOutbound
	UserInfo *SubInfo
}

// FetchSubscription скачивает и разбирает подписку (base64/plain URI, sing-box JSON, Clash YAML).
func FetchSubscription(ctx context.Context, client *http.Client, sub Subscription) (FetchSubResult, error) {
	rawURL := strings.TrimSpace(sub.URL)
	if rawURL == "" {
		return FetchSubResult{}, errors.New("не указан URL подписки")
	}
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return FetchSubResult{}, errors.New("URL подписки должен начинаться с http:// или https://")
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return FetchSubResult{}, err
	}
	ua := strings.TrimSpace(sub.UserAgent)
	if ua == "" {
		ua = "keenloom/1.0 sing-box"
	}
	req.Header.Set("User-Agent", ua)
	if sub.HWIDEnabled && strings.TrimSpace(sub.HWID) != "" {
		req.Header.Set("x-hwid", strings.TrimSpace(sub.HWID))
		req.Header.Set("x-device-os", "Linux")
	}

	resp, err := client.Do(req)
	if err != nil {
		return FetchSubResult{}, fmt.Errorf("загрузка подписки: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FetchSubResult{}, fmt.Errorf("сервер подписки вернул HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionBytes+1))
	if err != nil {
		return FetchSubResult{}, fmt.Errorf("чтение подписки: %w", err)
	}
	if len(body) > maxSubscriptionBytes {
		return FetchSubResult{}, errors.New("размер ответа подписки превышает лимит 2 МиБ")
	}

	servers, err := ParseSubscriptionPayload(string(body))
	if err != nil {
		return FetchSubResult{}, err
	}
	return FetchSubResult{
		Servers:  servers,
		UserInfo: parseSubscriptionUserinfo(resp.Header.Get("Subscription-Userinfo")),
	}, nil
}

// ParseSubscriptionPayload разбирает тело подписки (JSON, Clash YAML, plain или base64 список ссылок).
func ParseSubscriptionPayload(raw string) ([]ParsedOutbound, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("подписка вернула пустой ответ")
	}

	// 1. sing-box JSON
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if items, err := parseRawJSONOutbounds(trimmed); err == nil && len(items) > 0 {
			return dedupeAndCap(items), nil
		}
	}

	// 2. Clash/Mihomo YAML (содержит блок proxies:)
	if looksLikeClashYAML(trimmed) {
		if items := parseClashProxies(trimmed); len(items) > 0 {
			return dedupeAndCap(items), nil
		}
	}

	// 3. Обычный список ссылок
	if items, err := ParseConnectionSource(trimmed); err == nil && len(items) > 0 {
		return dedupeAndCap(items), nil
	}

	// 4. Base64-кодированный список ссылок (стандартный формат v2ray-подписок)
	if decoded, err := decodeBase64Flexible(trimmed); err == nil {
		decStr := strings.TrimSpace(string(decoded))
		if items, err := ParseConnectionSource(decStr); err == nil && len(items) > 0 {
			return dedupeAndCap(items), nil
		}
		if looksLikeClashYAML(decStr) {
			if items := parseClashProxies(decStr); len(items) > 0 {
				return dedupeAndCap(items), nil
			}
		}
	}

	return nil, errors.New("в подписке не найдено поддерживаемых серверов")
}

// SyncSubscriptionServers применяет фильтры и 3-уровневое сохранение ID серверов
// ((addr+cred+name) -> (addr+name) -> (addr+cred)), чтобы не сбрасывался выбранный сервер.
func SyncSubscriptionServers(existing []SubServer, parsed []ParsedOutbound, includeRe, excludeRe string) ([]SubServer, error) {
	var inc, exc *regexp.Regexp
	var err error
	if strings.TrimSpace(includeRe) != "" {
		inc, err = regexp.Compile("(?i)" + includeRe)
		if err != nil {
			return nil, fmt.Errorf("некорректный фильтр включения: %w", err)
		}
	}
	if strings.TrimSpace(excludeRe) != "" {
		exc, err = regexp.Compile("(?i)" + excludeRe)
		if err != nil {
			return nil, fmt.Errorf("некорректный фильтр исключения: %w", err)
		}
	}

	usedOld := make(map[int]bool, len(existing))
	matchOld := func(p ParsedOutbound) (SubServer, bool) {
		// Уровень 1: server + port + credHash + name
		for i, o := range existing {
			if !usedOld[i] && o.Server == p.Server && o.ServerPort == p.ServerPort && o.CredHash == p.CredHash && o.Name == p.Name {
				usedOld[i] = true
				return o, true
			}
		}
		// Уровень 2: server + port + name
		for i, o := range existing {
			if !usedOld[i] && o.Server == p.Server && o.ServerPort == p.ServerPort && o.Name == p.Name {
				usedOld[i] = true
				return o, true
			}
		}
		// Уровень 3: server + port + credHash
		for i, o := range existing {
			if !usedOld[i] && o.Server == p.Server && o.ServerPort == p.ServerPort && o.CredHash == p.CredHash && p.CredHash != "" {
				usedOld[i] = true
				return o, true
			}
		}
		return SubServer{}, false
	}

	out := make([]SubServer, 0, len(parsed))
	for _, p := range parsed {
		if inc != nil && !inc.MatchString(p.Name) {
			continue
		}
		if exc != nil && exc.MatchString(p.Name) {
			continue
		}
		srv := SubServer{
			ID:         newID("srv"),
			Name:       p.Name,
			Protocol:   p.Protocol,
			Server:     p.Server,
			ServerPort: p.ServerPort,
			CredHash:   p.CredHash,
			Outbound:   cloneMap(p.Outbound),
		}
		if old, ok := matchOld(p); ok {
			srv.ID = old.ID
			srv.Excluded = old.Excluded
		}
		out = append(out, srv)
		if len(out) >= maxSubServers {
			break
		}
	}
	return out, nil
}

func parseSubscriptionUserinfo(header string) *SubInfo {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	var info SubInfo
	found := false
	for _, part := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			info.Upload = n
			found = true
		case "download":
			info.Download = n
			found = true
		case "total":
			info.Total = n
			found = true
		case "expire":
			info.Expire = n
			found = true
		}
	}
	if !found {
		return nil
	}
	return &info
}

func dedupeAndCap(items []ParsedOutbound) []ParsedOutbound {
	seen := make(map[string]bool, len(items))
	out := make([]ParsedOutbound, 0, min(len(items), maxSubServers))
	for _, it := range items {
		raw, _ := json.Marshal(it.Outbound)
		sum := sha256.Sum256(raw)
		key := hex.EncodeToString(sum[:8])
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, it)
		if len(out) >= maxSubServers {
			break
		}
	}
	return out
}

func looksLikeClashYAML(s string) bool {
	return strings.Contains(s, "\nproxies:") || strings.HasPrefix(s, "proxies:")
}

// parseClashProxies — компактный парсер блока `proxies:` в Clash/Mihomo YAML без тяжёлых зависимостей.
func parseClashProxies(raw string) []ParsedOutbound {
	lines := strings.Split(raw, "\n")
	inProxies := false
	var cur map[string]string
	var results []ParsedOutbound

	flush := func() {
		if len(cur) == 0 {
			return
		}
		if p, ok := clashMapToOutbound(cur); ok {
			results = append(results, p)
		}
		cur = nil
	}

	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && strings.HasSuffix(trim, ":") {
			if trim == "proxies:" {
				inProxies = true
				continue
			}
			if inProxies {
				flush()
				inProxies = false
			}
			continue
		}
		if !inProxies {
			continue
		}
		// Поддержка inline flow-объектов `- {name: ..., type: ..., server: ..., port: ...}`
		if strings.HasPrefix(trim, "- {") && strings.HasSuffix(trim, "}") {
			flush()
			inner := strings.TrimSuffix(strings.TrimPrefix(trim, "- {"), "}")
			m := parseInlineYAMLMap(inner)
			if p, ok := clashMapToOutbound(m); ok {
				results = append(results, p)
			}
			continue
		}
		if strings.HasPrefix(trim, "- ") {
			flush()
			cur = map[string]string{}
			trim = strings.TrimSpace(strings.TrimPrefix(trim, "- "))
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(trim, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && v != "" {
			cur[k] = v
		}
	}
	flush()
	return results
}

func parseInlineYAMLMap(s string) map[string]string {
	m := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && v != "" {
			m[k] = v
		}
	}
	return m
}

func clashMapToOutbound(m map[string]string) (ParsedOutbound, bool) {
	typ := strings.ToLower(m["type"])
	host := m["server"]
	port := parseAnyInt(m["port"], 0)
	if host == "" || port <= 0 || port > 65535 {
		return ParsedOutbound{}, false
	}
	name := firstNonEmpty(m["name"], fmt.Sprintf("%s %s", strings.ToUpper(typ), host))
	switch typ {
	case "vless":
		uuid := m["uuid"]
		if uuid == "" {
			return ParsedOutbound{}, false
		}
		ob := map[string]any{"type": "vless", "server": host, "server_port": port, "uuid": uuid, "packet_encoding": "xudp"}
		if m["flow"] != "" {
			ob["flow"] = m["flow"]
		}
		if isTruthy(m["tls"]) || m["public-key"] != "" {
			tlsObj := map[string]any{"enabled": true, "server_name": firstNonEmpty(m["servername"], m["sni"], host)}
			if isTruthy(m["skip-cert-verify"]) {
				tlsObj["insecure"] = true
			}
			if fp := m["client-fingerprint"]; fp != "" {
				tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			}
			if pbk := m["public-key"]; pbk != "" {
				r := map[string]any{"enabled": true, "public_key": pbk}
				if sid := m["short-id"]; sid != "" {
					r["short_id"] = sid
				}
				tlsObj["reality"] = r
			}
			ob["tls"] = tlsObj
		}
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "vless", Server: host, ServerPort: port, CredHash: hashStrings("vless", uuid), Outbound: ob}, true
	case "trojan":
		pass := m["password"]
		if pass == "" {
			return ParsedOutbound{}, false
		}
		ob := map[string]any{"type": "trojan", "server": host, "server_port": port, "password": pass}
		tlsObj := map[string]any{"enabled": true, "server_name": firstNonEmpty(m["sni"], host)}
		if isTruthy(m["skip-cert-verify"]) {
			tlsObj["insecure"] = true
		}
		ob["tls"] = tlsObj
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "trojan", Server: host, ServerPort: port, CredHash: hashStrings("trojan", pass), Outbound: ob}, true
	case "ss":
		method := firstNonEmpty(m["cipher"], m["method"])
		pass := m["password"]
		if method == "" {
			return ParsedOutbound{}, false
		}
		ob := map[string]any{"type": "shadowsocks", "server": host, "server_port": port, "method": method, "password": pass}
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "shadowsocks", Server: host, ServerPort: port, CredHash: hashStrings("shadowsocks", method, pass), Outbound: ob}, true
	case "hysteria2":
		pass := m["password"]
		if pass == "" {
			return ParsedOutbound{}, false
		}
		ob := map[string]any{"type": "hysteria2", "server": host, "server_port": port, "password": pass}
		tlsObj := map[string]any{"enabled": true, "server_name": firstNonEmpty(m["sni"], host)}
		if isTruthy(m["skip-cert-verify"]) {
			tlsObj["insecure"] = true
		}
		ob["tls"] = tlsObj
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "hysteria2", Server: host, ServerPort: port, CredHash: hashStrings("hysteria2", pass), Outbound: ob}, true
	case "vmess":
		uuid := m["uuid"]
		if uuid == "" {
			return ParsedOutbound{}, false
		}
		ob := map[string]any{"type": "vmess", "server": host, "server_port": port, "uuid": uuid, "security": firstNonEmpty(m["cipher"], "auto"), "alter_id": parseAnyInt(m["alterid"], 0)}
		if isTruthy(m["tls"]) {
			ob["tls"] = map[string]any{"enabled": true, "server_name": firstNonEmpty(m["servername"], m["sni"], host)}
		}
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "vmess", Server: host, ServerPort: port, CredHash: hashStrings("vmess", uuid), Outbound: ob}, true
	case "socks5":
		ob := map[string]any{"type": "socks", "server": host, "server_port": port, "version": "5"}
		if m["username"] != "" {
			ob["username"] = m["username"]
		}
		if m["password"] != "" {
			ob["password"] = m["password"]
		}
		return ParsedOutbound{Name: name, Kind: "link", Protocol: "socks", Server: host, ServerPort: port, CredHash: hashStrings("socks", m["username"]), Outbound: ob}, true
	default:
		return ParsedOutbound{}, false
	}
}
