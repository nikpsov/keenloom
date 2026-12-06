package qwdtt

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type LinkPayload struct {
	Scheme     string   `json:"scheme"` // "qwdtt" | "wdtt"
	Name       string   `json:"name,omitempty"`
	Host       string   `json:"host"`
	DTLSPort   int      `json:"dtlsPort"`
	RawPort    int      `json:"rawPort,omitempty"`
	DirectPort int      `json:"directPort,omitempty"`
	WGPort     int      `json:"wgPort"`
	ClientPort int      `json:"clientPort"`
	Workers    int      `json:"workers,omitempty"`
	Mode       string   `json:"mode,omitempty"` // "raw" | "wg"
	Password   string   `json:"password"`
	VKHashes   []string `json:"vkHashes"`
	DiagKey    string   `json:"diagKey,omitempty"`
}

func NormalizeVKHash(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, "/call/join/"); idx >= 0 {
		s = s[idx+len("/call/join/"):]
	}
	s = strings.Trim(s, "/")
	if q := strings.IndexAny(s, "?#"); q >= 0 {
		s = s[:q]
	}
	return strings.TrimSpace(s)
}

func EncodeLink(p LinkPayload) (string, error) {
	host := strings.TrimSpace(p.Host)
	pass := strings.TrimSpace(p.Password)
	if host == "" || pass == "" {
		return "", errors.New("qwdtt link: host и password обязательны")
	}
	scheme := p.Scheme
	if scheme != "wdtt" {
		scheme = "qwdtt"
	}
	if p.DTLSPort <= 0 {
		p.DTLSPort = 56100
	}
	if p.WGPort <= 0 {
		p.WGPort = p.DTLSPort + 1
	}
	if p.ClientPort <= 0 {
		p.ClientPort = 9000
	}
	var hashes []string
	for _, h := range p.VKHashes {
		if nh := NormalizeVKHash(h); nh != "" {
			hashes = append(hashes, nh)
		}
	}

	// Канонический формат qwdtt://config?peer=...&pass=...&port=9000&workers=...&mode=raw
	if scheme == "qwdtt" {
		peer := net.JoinHostPort(host, strconv.Itoa(p.DTLSPort))
		q := url.Values{}
		q.Set("peer", peer)
		q.Set("pass", pass)
		q.Set("port", strconv.Itoa(p.ClientPort))
		workers := p.Workers
		if workers <= 0 {
			workers = 18
		}
		q.Set("workers", strconv.Itoa(workers))
		mode := strings.ToLower(strings.TrimSpace(p.Mode))
		if mode == "" {
			mode = "raw"
		}
		q.Set("mode", mode)
		if len(hashes) > 0 {
			q.Set("hashes", strings.Join(hashes, ","))
		}
		if name := strings.TrimSpace(p.Name); name != "" {
			q.Set("name", name)
		}
		if dk := strings.TrimSpace(p.DiagKey); dk != "" {
			q.Set("dk", dk)
		}
		// Явный &raw=<port> — Rawline и qWDTT Android подставляют Raw-порт прямо из ссылки вместо дефолтного 56003.
		rawPort := p.RawPort
		if rawPort <= 0 && mode == "raw" {
			rawPort = p.DTLSPort
		}
		if rawPort > 0 {
			q.Set("raw", strconv.Itoa(rawPort))
		}
		if p.DirectPort > 0 {
			q.Set("direct", strconv.Itoa(p.DirectPort))
		}
		return "qwdtt://config?" + q.Encode(), nil
	}

	// Классический wdtt:// формат (IPv6 — в base64 JSON, IPv4/домен — colon).
	if strings.Contains(host, ":") {
		raw, err := json.Marshal(map[string]any{
			"host": host, "dtls": p.DTLSPort, "wg": p.WGPort,
			"client": p.ClientPort, "password": pass,
			"vk": strings.Join(hashes, ","), "name": p.Name, "dk": p.DiagKey,
		})
		if err != nil {
			return "", err
		}
		return "wdtt://" + base64.RawURLEncoding.EncodeToString(raw), nil
	}
	out := fmt.Sprintf("wdtt://%s:%d:%d:%d:%s:%s",
		host, p.DTLSPort, p.WGPort, p.ClientPort, pass, strings.Join(hashes, ","))
	if name := strings.TrimSpace(p.Name); name != "" {
		out += "#" + url.QueryEscape(name)
	}
	return out, nil
}

func DecodeLink(raw string) (LinkPayload, error) {
	raw = strings.TrimSpace(raw)
	var scheme, body string
	switch {
	case strings.HasPrefix(raw, "qwdtt://"):
		scheme = "qwdtt"
		body = strings.TrimPrefix(raw, "qwdtt://")
	case strings.HasPrefix(raw, "wdtt://"):
		scheme = "wdtt"
		body = strings.TrimPrefix(raw, "wdtt://")
	default:
		return LinkPayload{}, errors.New("не ссылка qwdtt:// или wdtt://")
	}

	// Попытка #1: канонический query-формат qwdtt://config?peer=...&pass=...
	if strings.HasPrefix(body, "config?") || strings.HasPrefix(body, "?") {
		u, err := url.Parse(raw)
		if err != nil {
			return LinkPayload{}, fmt.Errorf("некорректный URI %s: %w", scheme, err)
		}
		q := u.Query()
		peer := strings.TrimSpace(q.Get("peer"))
		pass := strings.TrimSpace(q.Get("pass"))
		if pass == "" {
			pass = strings.TrimSpace(q.Get("password"))
		}
		if peer == "" || pass == "" {
			return LinkPayload{}, errors.New("в ссылке qwdtt:// отсутствуют peer или pass")
		}
		host, portStr, splitErr := net.SplitHostPort(peer)
		dtlsPort := 56100
		if splitErr == nil {
			if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
				dtlsPort = p
			}
		} else {
			host = peer
		}
		cliPort, _ := strconv.Atoi(strings.TrimSpace(q.Get("port")))
		rawPort, _ := strconv.Atoi(strings.TrimSpace(q.Get("raw")))
		directPort, _ := strconv.Atoi(strings.TrimSpace(q.Get("direct")))
		workers, _ := strconv.Atoi(strings.TrimSpace(q.Get("workers")))
		if workers <= 0 {
			workers, _ = strconv.Atoi(strings.TrimSpace(q.Get("n")))
		}
		hashesRaw := q.Get("hashes")
		if hashesRaw == "" {
			hashesRaw = q.Get("vk")
		}
		mode := strings.TrimSpace(q.Get("mode"))
		if mode == "" {
			mode = "raw"
		}
		return LinkPayload{
			Scheme:     scheme,
			Name:       strings.TrimSpace(q.Get("name")),
			Host:       strings.TrimSpace(host),
			DTLSPort:   dtlsPort,
			RawPort:    rawPort,
			DirectPort: directPort,
			WGPort:     dtlsPort + 1,
			ClientPort: defaultInt(cliPort, 9000),
			Workers:    workers,
			Mode:       mode,
			Password:   pass,
			VKHashes:   splitVKHashes(hashesRaw),
			DiagKey:    strings.TrimSpace(q.Get("dk")),
		}, nil
	}

	// Выделяем опциональный #fragment как имя профиля.
	fragName := ""
	if idx := strings.Index(body, "#"); idx >= 0 {
		if unesc, err := url.QueryUnescape(strings.TrimSpace(body[idx+1:])); err == nil {
			fragName = unesc
		} else {
			fragName = strings.TrimSpace(body[idx+1:])
		}
		body = body[:idx]
	}

	// Попытка #2: base64 JSON формат.
	if !strings.Contains(body, ":") {
		if decoded, err := decodeBase64Flexible(body); err == nil && len(decoded) > 0 && decoded[0] == '{' {
			var obj struct {
				Name     string `json:"name"`
				Host     string `json:"host"`
				DTLS     int    `json:"dtls"`
				WG       int    `json:"wg"`
				Client   int    `json:"client"`
				Workers  int    `json:"workers"`
				Password string `json:"password"`
				VK       string `json:"vk"`
				VKHash   string `json:"vk_hash"`
				DK       string `json:"dk"`
			}
			if err := json.Unmarshal(decoded, &obj); err == nil && obj.Host != "" && obj.Password != "" {
				vkRaw := obj.VK
				if vkRaw == "" {
					vkRaw = obj.VKHash
				}
				name := obj.Name
				if name == "" {
					name = fragName
				}
				return LinkPayload{
					Scheme:     scheme,
					Name:       name,
					Host:       obj.Host,
					DTLSPort:   defaultInt(obj.DTLS, 56100),
					WGPort:     defaultInt(obj.WG, 56101),
					ClientPort: defaultInt(obj.Client, 9000),
					Workers:    obj.Workers,
					Password:   obj.Password,
					VKHashes:   splitVKHashes(vkRaw),
					DiagKey:    obj.DK,
				}, nil
			}
		}
	}

	// Попытка #3: colon-формат host:dtls:wg:clientPort:password[:hashes]
	parts := strings.SplitN(body, ":", 6)
	if len(parts) < 5 {
		return LinkPayload{}, errors.New("некорректный формат ссылки qwdtt/wdtt")
	}
	dtlsPort, err := strconv.Atoi(parts[1])
	if err != nil || dtlsPort <= 0 {
		return LinkPayload{}, errors.New("некорректный DTLS порт в ссылке")
	}
	wgPort, _ := strconv.Atoi(parts[2])
	cliPort, _ := strconv.Atoi(parts[3])
	var hashes []string
	if len(parts) == 6 {
		hashes = splitVKHashes(parts[5])
	}
	return LinkPayload{
		Scheme:     scheme,
		Name:       fragName,
		Host:       strings.TrimSpace(parts[0]),
		DTLSPort:   dtlsPort,
		WGPort:     defaultInt(wgPort, dtlsPort+1),
		ClientPort: defaultInt(cliPort, 9000),
		Password:   strings.TrimSpace(parts[4]),
		VKHashes:   hashes,
	}, nil
}

func decodeBase64Flexible(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

func splitVKHashes(csv string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		if nh := NormalizeVKHash(p); nh != "" {
			out = append(out, nh)
		}
	}
	return out
}

func defaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}
