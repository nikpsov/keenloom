package routing

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type ParsedOutbound struct {
	Name       string
	Kind       string // "link" | "wireguard" | "amneziawg" | "raw"
	Protocol   string
	Server     string
	ServerPort int
	CredHash   string
	Outbound   map[string]any
}

var allowedRawOutboundTypes = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"hysteria2":   true,
	"tuic":        true,
	"anytls":      true,
	"trusttunnel": true,
	"wireguard":   true,
	"masque":      true,
	"socks":       true,
	"http":        true,
	"ssh":         true,
	"tor":         true,
	"shadowtls":   true,
}

// ParseConnectionSource разбирает ссылку VPN, .conf WireGuard/AmneziaWG, Amnezia vpn:// или JSON outbound.
func ParseConnectionSource(raw string) ([]ParsedOutbound, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("пустые данные подключения")
	}

	// WireGuard / AmneziaWG .conf (проверяем раньше JSON, т.к. начинается с '[Interface]')
	if strings.Contains(trimmed, "[Interface]") && strings.Contains(trimmed, "[Peer]") {
		p, err := parseWireGuardConf(trimmed)
		if err != nil {
			return nil, err
		}
		return []ParsedOutbound{p}, nil
	}

	// Сырой JSON outbound или массив outbounds
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return parseRawJSONOutbounds(trimmed)
	}

	// Одна или несколько ссылок построчно
	lines := strings.Split(trimmed, "\n")
	var out []ParsedOutbound
	var firstErr error
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "vpn://") {
			items, err := parseAmneziaVPNLink(line)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			out = append(out, items...)
			continue
		}
		p, err := ParseShareLink(line)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("не удалось распознать ссылку или конфиг подключения")
	}
	return out, nil
}

// ParseShareLink разбирает стандартную VPN-ссылку (vless, vmess, trojan, ss, hy2, tuic, anytls, tt, socks5, http).
func ParseShareLink(raw string) (ParsedOutbound, error) {
	raw = strings.TrimSpace(raw)
	scheme, _, ok := strings.Cut(raw, "://")
	if !ok {
		return ParsedOutbound{}, errors.New("неверный формат ссылки (ожидается схема://...)")
	}
	switch strings.ToLower(scheme) {
	case "vless":
		return parseVLESS(raw)
	case "vmess":
		return parseVMess(raw)
	case "trojan":
		return parseTrojan(raw)
	case "ss":
		return parseShadowsocks(raw)
	case "hysteria2", "hy2":
		return parseHysteria2(raw)
	case "tuic":
		return parseTUIC(raw)
	case "anytls":
		return parseAnyTLS(raw)
	case "tt":
		return parseTrustTunnel(raw)
	case "socks", "socks5", "socks5h":
		return parseSocks(raw)
	case "http", "https":
		return parseHTTPProxy(raw)
	default:
		return ParsedOutbound{}, fmt.Errorf("неподдерживаемый протокол ссылки: %s", scheme)
	}
}

func parseVLESS(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("vless URL: %w", err)
	}
	uuid := strings.TrimSpace(u.User.Username())
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if uuid == "" || host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка VLESS: нужен UUID, адрес и порт")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "vless",
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
	}
	if flow := strings.TrimSpace(q.Get("flow")); flow != "" {
		ob["flow"] = flow
	}
	if enc := strings.TrimSpace(q.Get("encryption")); enc != "" && enc != "none" {
		ob["encryption"] = enc
	}
	if pe := strings.TrimSpace(q.Get("packetEncoding")); pe != "" {
		ob["packet_encoding"] = pe
	} else {
		ob["packet_encoding"] = "xudp"
	}

	applyTLSFromQuery(ob, q, host, false)
	applyTransportFromQuery(ob, q, host)

	name := decodeFragment(u.Fragment, fmt.Sprintf("VLESS %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "vless",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("vless", uuid, q.Get("pbk"), q.Get("sid"), q.Get("type"), q.Get("path")),
		Outbound:   ob,
	}, nil
}

func parseTrojan(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("trojan URL: %w", err)
	}
	pass := u.User.Username()
	if p2, ok := u.User.Password(); ok && p2 != "" {
		pass = pass + ":" + p2
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if pass == "" || host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка Trojan")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "trojan",
		"server":      host,
		"server_port": port,
		"password":    pass,
	}
	applyTLSFromQuery(ob, q, host, true)
	applyTransportFromQuery(ob, q, host)
	name := decodeFragment(u.Fragment, fmt.Sprintf("Trojan %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "trojan",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("trojan", pass, q.Get("sni"), q.Get("type"), q.Get("path")),
		Outbound:   ob,
	}, nil
}

func parseVMess(raw string) (ParsedOutbound, error) {
	body := strings.TrimPrefix(raw, "vmess://")
	body = strings.TrimPrefix(body, "VMESS://")
	decoded, err := decodeBase64Flexible(body)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("vmess base64: %w", err)
	}
	var v struct {
		PS   string `json:"ps"`
		Add  string `json:"add"`
		Port any    `json:"port"`
		ID   string `json:"id"`
		Aid  any    `json:"aid"`
		Scy  string `json:"scy"`
		Net  string `json:"net"`
		Type string `json:"type"`
		Host string `json:"host"`
		Path string `json:"path"`
		TLS  string `json:"tls"`
		SNI  string `json:"sni"`
		ALPN string `json:"alpn"`
		FP   string `json:"fp"`
	}
	if err := json.Unmarshal(decoded, &v); err != nil {
		return ParsedOutbound{}, fmt.Errorf("vmess json: %w", err)
	}
	port := parseAnyInt(v.Port, 443)
	if v.Add == "" || v.ID == "" || port <= 0 || port > 65535 {
		return ParsedOutbound{}, errors.New("некорректная ссылка VMess")
	}
	sec := strings.TrimSpace(v.Scy)
	if sec == "" {
		sec = "auto"
	}
	ob := map[string]any{
		"type":        "vmess",
		"server":      v.Add,
		"server_port": port,
		"uuid":        v.ID,
		"security":    sec,
		"alter_id":    parseAnyInt(v.Aid, 0),
	}
	if strings.EqualFold(v.TLS, "tls") {
		tlsObj := map[string]any{"enabled": true}
		sni := firstNonEmpty(v.SNI, v.Host, v.Add)
		if sni != "" {
			tlsObj["server_name"] = sni
		}
		if v.ALPN != "" {
			tlsObj["alpn"] = splitCSV(v.ALPN)
		}
		if v.FP != "" {
			tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": v.FP}
		}
		ob["tls"] = tlsObj
	}
	netType := strings.ToLower(strings.TrimSpace(v.Net))
	switch netType {
	case "ws":
		tr := map[string]any{"type": "ws", "path": firstNonEmpty(v.Path, "/")}
		if v.Host != "" {
			tr["headers"] = map[string]any{"Host": v.Host}
		}
		ob["transport"] = tr
	case "grpc":
		ob["transport"] = map[string]any{"type": "grpc", "service_name": v.Path}
	case "http", "h2":
		tr := map[string]any{"type": "http", "path": firstNonEmpty(v.Path, "/")}
		if v.Host != "" {
			tr["host"] = splitCSV(v.Host)
		}
		ob["transport"] = tr
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade", "path": firstNonEmpty(v.Path, "/")}
		if v.Host != "" {
			tr["host"] = v.Host
		}
		ob["transport"] = tr
	}
	name := strings.TrimSpace(v.PS)
	if name == "" {
		name = fmt.Sprintf("VMess %s", v.Add)
	}
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "vmess",
		Server:     v.Add,
		ServerPort: port,
		CredHash:   hashStrings("vmess", v.ID, v.Net, v.Path),
		Outbound:   ob,
	}, nil
}

func parseShadowsocks(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("ss URL: %w", err)
	}
	var method, password, host string
	var port int

	if u.User != nil && u.Host != "" {
		host = u.Hostname()
		port, err = parsePort(u.Port(), 0)
		if err != nil || port == 0 {
			return ParsedOutbound{}, errors.New("некорректный порт Shadowsocks")
		}
		if pass, hasPass := u.User.Password(); hasPass {
			method = u.User.Username()
			password = pass
		} else {
			dec, derr := decodeBase64Flexible(u.User.Username())
			if derr != nil {
				return ParsedOutbound{}, fmt.Errorf("ss userinfo base64: %w", derr)
			}
			m, p, ok := strings.Cut(string(dec), ":")
			if !ok {
				return ParsedOutbound{}, errors.New("некорректные учётные данные Shadowsocks")
			}
			method, password = m, p
		}
	} else {
		// Legacy ss://base64(method:pass@host:port)#name
		body := strings.TrimPrefix(raw, "ss://")
		body = strings.TrimPrefix(body, "SS://")
		body, frag, _ := strings.Cut(body, "#")
		body, _, _ = strings.Cut(body, "?")
		dec, derr := decodeBase64Flexible(body)
		if derr != nil {
			return ParsedOutbound{}, fmt.Errorf("ss legacy base64: %w", derr)
		}
		creds, hostPort, ok := strings.Cut(string(dec), "@")
		if !ok {
			return ParsedOutbound{}, errors.New("некорректная legacy-ссылка Shadowsocks")
		}
		m, p, ok := strings.Cut(creds, ":")
		if !ok {
			return ParsedOutbound{}, errors.New("некорректный метод Shadowsocks")
		}
		h, portStr, herr := net.SplitHostPort(hostPort)
		if herr != nil {
			return ParsedOutbound{}, fmt.Errorf("ss host:port: %w", herr)
		}
		port, err = parsePort(portStr, 0)
		if err != nil || port == 0 {
			return ParsedOutbound{}, errors.New("некорректный порт Shadowsocks")
		}
		method, password, host = m, p, h
		if u.Fragment == "" {
			u.Fragment = frag
		}
	}

	if method == "" || host == "" || port == 0 {
		return ParsedOutbound{}, errors.New("некорректная ссылка Shadowsocks")
	}
	ob := map[string]any{
		"type":        "shadowsocks",
		"server":      host,
		"server_port": port,
		"method":      method,
		"password":    password,
	}
	if plugin := strings.TrimSpace(u.Query().Get("plugin")); plugin != "" {
		pName, pOpts, _ := strings.Cut(plugin, ";")
		if pName != "" {
			ob["plugin"] = pName
			if pOpts != "" {
				ob["plugin_opts"] = pOpts
			}
		}
	}
	name := decodeFragment(u.Fragment, fmt.Sprintf("SS %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "shadowsocks",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("shadowsocks", method, password),
		Outbound:   ob,
	}, nil
}

func parseHysteria2(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("hysteria2 URL: %w", err)
	}
	pass := u.User.Username()
	if p2, ok := u.User.Password(); ok && p2 != "" {
		pass = pass + ":" + p2
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if pass == "" || host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка Hysteria2")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "hysteria2",
		"server":      host,
		"server_port": port,
		"password":    pass,
	}
	if obfs := strings.TrimSpace(q.Get("obfs")); obfs != "" && obfs != "none" {
		ob["obfs"] = map[string]any{
			"type":     obfs,
			"password": q.Get("obfs-password"),
		}
	}
	if up := parseAnyInt(q.Get("upmbps"), 0); up > 0 {
		ob["up_mbps"] = up
	}
	if down := parseAnyInt(q.Get("downmbps"), 0); down > 0 {
		ob["down_mbps"] = down
	}
	tlsObj := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if isTruthy(q.Get("insecure")) || isTruthy(q.Get("allowInsecure")) {
		tlsObj["insecure"] = true
	}
	if alpn := strings.TrimSpace(q.Get("alpn")); alpn != "" {
		tlsObj["alpn"] = splitCSV(alpn)
	}
	ob["tls"] = tlsObj

	name := decodeFragment(u.Fragment, fmt.Sprintf("Hysteria2 %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "hysteria2",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("hysteria2", pass, q.Get("obfs"), q.Get("sni")),
		Outbound:   ob,
	}, nil
}

func parseTUIC(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("tuic URL: %w", err)
	}
	uuid := u.User.Username()
	pass, _ := u.User.Password()
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if uuid == "" || host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка TUIC")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "tuic",
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
		"password":    pass,
	}
	if cc := strings.TrimSpace(q.Get("congestion_control")); cc != "" {
		ob["congestion_control"] = cc
	}
	if urm := strings.TrimSpace(q.Get("udp_relay_mode")); urm != "" {
		ob["udp_relay_mode"] = urm
	}
	tlsObj := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if isTruthy(q.Get("allow_insecure")) || isTruthy(q.Get("insecure")) {
		tlsObj["insecure"] = true
	}
	if alpn := strings.TrimSpace(q.Get("alpn")); alpn != "" {
		tlsObj["alpn"] = splitCSV(alpn)
	}
	ob["tls"] = tlsObj
	name := decodeFragment(u.Fragment, fmt.Sprintf("TUIC %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "tuic",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("tuic", uuid, pass),
		Outbound:   ob,
	}, nil
}

func parseAnyTLS(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("anytls URL: %w", err)
	}
	pass := u.User.Username()
	if p2, ok := u.User.Password(); ok && p2 != "" {
		pass = pass + ":" + p2
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if pass == "" || host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка AnyTLS")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "anytls",
		"server":      host,
		"server_port": port,
		"password":    pass,
	}
	applyTLSFromQuery(ob, q, host, true)
	name := decodeFragment(u.Fragment, fmt.Sprintf("AnyTLS %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "anytls",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("anytls", pass, q.Get("sni")),
		Outbound:   ob,
	}, nil
}

func parseTrustTunnel(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("trusttunnel URL: %w", err)
	}
	user := u.User.Username()
	pass, _ := u.User.Password()
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка TrustTunnel")
	}
	q := u.Query()
	ob := map[string]any{
		"type":        "trusttunnel",
		"server":      host,
		"server_port": port,
	}
	if user != "" {
		ob["username"] = user
	}
	if pass != "" {
		ob["password"] = pass
	}
	if isTruthy(q.Get("quic")) || strings.EqualFold(q.Get("protocol"), "http3") {
		ob["quic"] = true
	}
	tlsObj := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if isTruthy(q.Get("insecure")) {
		tlsObj["insecure"] = true
	}
	ob["tls"] = tlsObj
	name := decodeFragment(u.Fragment, fmt.Sprintf("TrustTunnel %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "trusttunnel",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("trusttunnel", user, pass),
		Outbound:   ob,
	}, nil
}

func parseSocks(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("socks URL: %w", err)
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 1080)
	if host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка SOCKS5")
	}
	ob := map[string]any{
		"type":        "socks",
		"server":      host,
		"server_port": port,
		"version":     "5",
	}
	if u.User != nil {
		if usr := u.User.Username(); usr != "" {
			ob["username"] = usr
		}
		if pwd, ok := u.User.Password(); ok && pwd != "" {
			ob["password"] = pwd
		}
	}
	name := decodeFragment(u.Fragment, fmt.Sprintf("SOCKS5 %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "socks",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("socks", u.User.String()),
		Outbound:   ob,
	}, nil
}

func parseHTTPProxy(raw string) (ParsedOutbound, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("http proxy URL: %w", err)
	}
	host := u.Hostname()
	defPort := 8080
	if strings.EqualFold(u.Scheme, "https") {
		defPort = 443
	}
	port, err := parsePort(u.Port(), defPort)
	if host == "" || err != nil {
		return ParsedOutbound{}, errors.New("некорректная ссылка HTTP-прокси")
	}
	ob := map[string]any{
		"type":        "http",
		"server":      host,
		"server_port": port,
	}
	if u.User != nil {
		if usr := u.User.Username(); usr != "" {
			ob["username"] = usr
		}
		if pwd, ok := u.User.Password(); ok && pwd != "" {
			ob["password"] = pwd
		}
	}
	if strings.EqualFold(u.Scheme, "https") {
		ob["tls"] = map[string]any{"enabled": true, "server_name": host}
	}
	name := decodeFragment(u.Fragment, fmt.Sprintf("HTTP %s", host))
	return ParsedOutbound{
		Name:       name,
		Kind:       "link",
		Protocol:   "http",
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings("http", u.Scheme, u.User.String()),
		Outbound:   ob,
	}, nil
}

func parseWireGuardConf(raw string) (ParsedOutbound, error) {
	section := ""
	iface := map[string]string{}
	peer := map[string]string{}

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch section {
		case "interface":
			iface[k] = v
		case "peer":
			peer[k] = v
		}
	}

	privKey := iface["privatekey"]
	pubKey := peer["publickey"]
	endpoint := peer["endpoint"]
	if privKey == "" || pubKey == "" || endpoint == "" {
		return ParsedOutbound{}, errors.New("в конфиге WireGuard/AWG не хватает PrivateKey, PublicKey или Endpoint")
	}
	host, portStr, err := net.SplitHostPort(endpoint)
	if err != nil {
		return ParsedOutbound{}, fmt.Errorf("некорректный Endpoint WireGuard: %w", err)
	}
	port, err := parsePort(portStr, 51820)
	if err != nil {
		return ParsedOutbound{}, err
	}

	addrs := splitCSV(iface["address"])
	if len(addrs) == 0 {
		return ParsedOutbound{}, errors.New("в конфиге WireGuard/AWG не указан Address")
	}
	for i, a := range addrs {
		if !strings.Contains(a, "/") {
			if strings.Contains(a, ":") {
				addrs[i] = a + "/128"
			} else {
				addrs[i] = a + "/32"
			}
		}
	}

	peerObj := map[string]any{
		"address":     host,
		"port":        port,
		"public_key":  pubKey,
		"allowed_ips": []string{"0.0.0.0/0", "::/0"},
	}
	if psk := peer["presharedkey"]; psk != "" {
		peerObj["pre_shared_key"] = psk
	}
	if ka := parseAnyInt(peer["persistentkeepalive"], 0); ka > 0 {
		peerObj["persistent_keepalive_interval"] = ka
	}

	ob := map[string]any{
		"type":        "wireguard",
		"address":     addrs,
		"private_key": privKey,
		"peers":       []any{peerObj},
	}
	if mtu := parseAnyInt(iface["mtu"], 0); mtu >= 576 && mtu <= 9000 {
		ob["mtu"] = mtu
	} else {
		ob["mtu"] = 1280
	}

	// Параметры AmneziaWG 1.0 / 2.0 / 3.1 для sing-box-lx (with_awg)
	isAWG := false
	awg := map[string]any{}
	setIntAWG := func(srcKey, dstKey string, maxVal int) {
		if valStr := iface[srcKey]; valStr != "" {
			if n, err := strconv.Atoi(valStr); err == nil && n >= 0 {
				if maxVal > 0 && n > maxVal {
					n = maxVal
				}
				awg[dstKey] = n
				isAWG = true
			}
		}
	}
	// Лимит Jc <= 256 защищает слабые роутеры от OOM
	setIntAWG("jc", "jc", 256)
	setIntAWG("jmin", "jmin", 1280)
	setIntAWG("jmax", "jmax", 1280)
	setIntAWG("s1", "s1", 1280)
	setIntAWG("s2", "s2", 1280)
	setIntAWG("s3", "s3", 1280)
	setIntAWG("s4", "s4", 1280)

	for _, hk := range []string{"h1", "h2", "h3", "h4"} {
		if v := iface[hk]; v != "" {
			if n, err := strconv.ParseUint(v, 10, 32); err == nil {
				awg[hk] = n
			} else {
				// AWG 2.0 поддерживает диапазоны "min-max"
				awg[hk] = v
			}
			isAWG = true
		}
	}
	for _, ik := range []string{"i1", "i2", "i3", "i4", "i5"} {
		if v := iface[ik]; v != "" {
			awg[ik] = v
			isAWG = true
		}
	}
	if isAWG {
		ob["amnezia"] = awg
	}

	kind := "wireguard"
	proto := "wireguard"
	name := fmt.Sprintf("WireGuard %s", host)
	if isAWG {
		kind = "amneziawg"
		proto = "amneziawg"
		name = fmt.Sprintf("AmneziaWG %s", host)
	}
	return ParsedOutbound{
		Name:       name,
		Kind:       kind,
		Protocol:   proto,
		Server:     host,
		ServerPort: port,
		CredHash:   hashStrings(proto, pubKey, privKey),
		Outbound:   ob,
	}, nil
}

func parseAmneziaVPNLink(raw string) ([]ParsedOutbound, error) {
	payload := strings.TrimPrefix(strings.TrimSpace(raw), "vpn://")
	payload = strings.TrimPrefix(payload, "VPN://")
	data, err := decodeBase64Flexible(payload)
	if err != nil {
		return nil, fmt.Errorf("amnezia vpn:// base64: %w", err)
	}
	if len(data) < 6 {
		return nil, errors.New("слишком короткая ссылка Amnezia vpn://")
	}
	// Стандартный заголовок Qt qCompress: 4 байта big-endian длины + zlib stream
	expectedLen := binary.BigEndian.Uint32(data[:4])
	if expectedLen > 2<<20 {
		return nil, errors.New("слишком большой контейнер Amnezia vpn://")
	}
	zr, err := zlib.NewReader(bytes.NewReader(data[4:]))
	if err != nil {
		return nil, fmt.Errorf("amnezia vpn:// zlib: %w", err)
	}
	defer zr.Close()
	rawJSON, err := io.ReadAll(io.LimitReader(zr, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("amnezia vpn:// read: %w", err)
	}
	var root struct {
		Description string `json:"description"`
		HostName    string `json:"hostName"`
		Containers  []struct {
			Container string                     `json:"container"`
			AWG       *struct{ LastConfig string `json:"last_config"` } `json:"awg"`
			WG        *struct{ LastConfig string `json:"last_config"` } `json:"wireguard"`
			Xray      *struct{ LastConfig string `json:"last_config"` } `json:"xray"`
		} `json:"containers"`
	}
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return nil, fmt.Errorf("amnezia vpn:// json: %w", err)
	}
	var results []ParsedOutbound
	for _, c := range root.Containers {
		for _, cfgStr := range []string{
			func() string {
				if c.AWG != nil {
					return c.AWG.LastConfig
				}
				return ""
			}(),
			func() string {
				if c.WG != nil {
					return c.WG.LastConfig
				}
				return ""
			}(),
		} {
			if cfgStr == "" {
				continue
			}
			var inner struct {
				Config string `json:"config"`
			}
			if json.Unmarshal([]byte(cfgStr), &inner) == nil && inner.Config != "" {
				if p, err := parseWireGuardConf(inner.Config); err == nil {
					if root.Description != "" {
						p.Name = root.Description
					}
					results = append(results, p)
				}
			}
		}
	}
	if len(results) == 0 {
		return nil, errors.New("в контейнере Amnezia vpn:// не найдено поддерживаемых профилей WireGuard/AWG")
	}
	return results, nil
}

func parseRawJSONOutbounds(raw string) ([]ParsedOutbound, error) {
	var objs []map[string]any
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &objs); err != nil {
			return nil, fmt.Errorf("некорректный JSON-массив outbounds: %w", err)
		}
	} else {
		var single map[string]any
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil, fmt.Errorf("некорректный JSON outbound: %w", err)
		}
		if arr, ok := single["outbounds"].([]any); ok {
			for _, it := range arr {
				if m, ok := it.(map[string]any); ok {
					objs = append(objs, m)
				}
			}
		} else {
			objs = []map[string]any{single}
		}
	}

	var out []ParsedOutbound
	for _, ob := range objs {
		typ, _ := ob["type"].(string)
		if !allowedRawOutboundTypes[typ] {
			continue
		}
		sanitized := cloneMap(ob)
		delete(sanitized, "tag")
		tag, _ := ob["tag"].(string)
		server, _ := ob["server"].(string)
		port := parseAnyInt(ob["server_port"], 0)
		if server == "" {
			if peers, ok := ob["peers"].([]any); ok && len(peers) > 0 {
				if p0, ok := peers[0].(map[string]any); ok {
					server, _ = p0["address"].(string)
					port = parseAnyInt(p0["port"], 0)
				}
			}
		}
		name := strings.TrimSpace(tag)
		if name == "" {
			name = fmt.Sprintf("%s %s", strings.ToUpper(typ), server)
		}
		rawBytes, _ := json.Marshal(sanitized)
		out = append(out, ParsedOutbound{
			Name:       strings.TrimSpace(name),
			Kind:       "raw",
			Protocol:   typ,
			Server:     server,
			ServerPort: port,
			CredHash:   hashStrings(typ, string(rawBytes)),
			Outbound:   sanitized,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("в JSON не найдено допустимых VPN-подключений")
	}
	return out, nil
}

func applyTLSFromQuery(ob map[string]any, q url.Values, host string, defaultTLS bool) {
	sec := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if sec == "" && defaultTLS {
		sec = "tls"
	}
	if sec != "tls" && sec != "reality" {
		return
	}
	tlsObj := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), q.Get("peer"), host),
	}
	if isTruthy(q.Get("allowInsecure")) || isTruthy(q.Get("insecure")) {
		tlsObj["insecure"] = true
	}
	if alpn := strings.TrimSpace(q.Get("alpn")); alpn != "" {
		tlsObj["alpn"] = splitCSV(alpn)
	}
	fp := strings.TrimSpace(q.Get("fp"))
	if fp == "" && sec == "reality" {
		fp = "chrome"
	}
	if fp != "" {
		tlsObj["utls"] = map[string]any{
			"enabled":     true,
			"fingerprint": fp,
		}
	}
	if sec == "reality" {
		reality := map[string]any{
			"enabled":    true,
			"public_key": strings.TrimSpace(q.Get("pbk")),
		}
		if sid := strings.TrimSpace(q.Get("sid")); sid != "" {
			reality["short_id"] = sid
		}
		if ks := strings.TrimSpace(q.Get("key_share")); ks != "" {
			reality["key_share"] = ks
		}
		tlsObj["reality"] = reality
	}
	ob["tls"] = tlsObj
}

func applyTransportFromQuery(ob map[string]any, q url.Values, host string) {
	t := strings.ToLower(strings.TrimSpace(q.Get("type")))
	switch t {
	case "ws":
		tr := map[string]any{"type": "ws", "path": firstNonEmpty(q.Get("path"), "/")}
		if h := strings.TrimSpace(q.Get("host")); h != "" {
			tr["headers"] = map[string]any{"Host": h}
		}
		ob["transport"] = tr
	case "grpc":
		ob["transport"] = map[string]any{
			"type":         "grpc",
			"service_name": firstNonEmpty(q.Get("serviceName"), q.Get("path")),
		}
	case "http", "h2":
		tr := map[string]any{"type": "http", "path": firstNonEmpty(q.Get("path"), "/")}
		if h := strings.TrimSpace(q.Get("host")); h != "" {
			tr["host"] = splitCSV(h)
		}
		ob["transport"] = tr
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade", "path": firstNonEmpty(q.Get("path"), "/")}
		if h := strings.TrimSpace(q.Get("host")); h != "" {
			tr["host"] = h
		}
		ob["transport"] = tr
	case "xhttp", "splithttp":
		tr := map[string]any{
			"type": "xhttp",
			"path": firstNonEmpty(q.Get("path"), "/"),
		}
		if h := firstNonEmpty(q.Get("host"), host); h != "" {
			tr["host"] = h
		}
		if mode := strings.TrimSpace(q.Get("mode")); mode != "" {
			tr["mode"] = mode
		}
		ob["transport"] = tr
	}
}

func decodeBase64Flexible(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(s)
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("некорректная строка base64")
}

func decodeFragment(frag, fallback string) string {
	frag = strings.TrimSpace(frag)
	if frag == "" {
		return fallback
	}
	if unesc, err := url.QueryUnescape(frag); err == nil && strings.TrimSpace(unesc) != "" {
		return strings.TrimSpace(unesc)
	}
	return frag
}

func parsePort(raw string, def int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if def > 0 {
			return def, nil
		}
		return 0, errors.New("порт не указан")
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("некорректный порт: %q", raw)
	}
	return p, nil
}

func parseAnyInt(v any, def int) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n
		}
	}
	return def
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func hashStrings(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
