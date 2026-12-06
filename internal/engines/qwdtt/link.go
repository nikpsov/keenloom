package qwdtt

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type LinkPayload struct {
	Scheme     string   `json:"scheme"` // "qwdtt" | "wdtt"
	Name       string   `json:"name,omitempty"`
	Host       string   `json:"host"`
	DTLSPort   int      `json:"dtlsPort"`
	WGPort     int      `json:"wgPort"`
	ClientPort int      `json:"clientPort"`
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
	if p.Host == "" || p.Password == "" {
		return "", errors.New("qwdtt link: host и password обязательны")
	}
	scheme := p.Scheme
	if scheme != "wdtt" {
		scheme = "qwdtt"
	}
	if p.DTLSPort == 0 {
		p.DTLSPort = 56100
	}
	if p.WGPort == 0 {
		p.WGPort = p.DTLSPort + 1
	}
	if p.ClientPort == 0 {
		p.ClientPort = 9000
	}
	var hashes []string
	for _, h := range p.VKHashes {
		if nh := NormalizeVKHash(h); nh != "" {
			hashes = append(hashes, nh)
		}
	}
	if strings.Contains(p.Host, ":") {
		// IPv6 — кодируем в base64 JSON.
		raw, err := json.Marshal(map[string]any{
			"host": p.Host, "dtls": p.DTLSPort, "wg": p.WGPort,
			"client": p.ClientPort, "password": p.Password,
			"vk": strings.Join(hashes, ","), "name": p.Name, "dk": p.DiagKey,
		})
		if err != nil {
			return "", err
		}
		return scheme + "://" + base64.RawURLEncoding.EncodeToString(raw), nil
	}
	return fmt.Sprintf("%s://%s:%d:%d:%d:%s:%s",
		scheme, p.Host, p.DTLSPort, p.WGPort, p.ClientPort, p.Password, strings.Join(hashes, ",")), nil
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

	// Попытка #1: base64 JSON формат.
	if !strings.Contains(body, ":") {
		if decoded, err := decodeBase64Flexible(body); err == nil && len(decoded) > 0 && decoded[0] == '{' {
			var obj struct {
				Name     string `json:"name"`
				Host     string `json:"host"`
				DTLS     int    `json:"dtls"`
				WG       int    `json:"wg"`
				Client   int    `json:"client"`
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
				return LinkPayload{
					Scheme:     scheme,
					Name:       obj.Name,
					Host:       obj.Host,
					DTLSPort:   defaultInt(obj.DTLS, 56100),
					WGPort:     defaultInt(obj.WG, 56101),
					ClientPort: defaultInt(obj.Client, 9000),
					Password:   obj.Password,
					VKHashes:   splitVKHashes(vkRaw),
					DiagKey:    obj.DK,
				}, nil
			}
		}
	}

	// Попытка #2: colon-формат host:dtls:wg:clientPort:password[:hashes]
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
