package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nikpsov/keenloom/internal/config"
)

type ServicePreset struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Category        string   `json:"category"` // "popular" | "social" | "ai" | "media" | "regions"
	Covers          []string `json:"covers,omitempty"`
	DomainSRSURL    string   `json:"domainSrsUrl,omitempty"`
	IPSRSURL        string   `json:"ipSrsUrl,omitempty"`
	FallbackDomains []string `json:"-"`
	FallbackCIDRs   []string `json:"-"`
}

// BuiltinPresets — каталог 1-клик пресетов сервисов для пользователей Keenloom.
// Встроенные базовые домены обеспечивают работу даже при первой настройке без доступа к GitHub;
// при обновлении списков поверх подтягиваются полные компактные бинарные .srs.
func BuiltinPresets() []ServicePreset {
	return []ServicePreset{
		{
			ID:           "youtube",
			Name:         "YouTube",
			Description:  "Видео, превью, CDN googlevideo и сервис YouTube Music",
			Category:     "media",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/youtube.srs",
			FallbackDomains: []string{
				"youtube.com", "youtu.be", "googlevideo.com", "ytimg.com",
				"ggpht.com", "yt3.ggpht.com", "youtube-nocookie.com", "youtubekids.com",
			},
		},
		{
			ID:           "instagram",
			Name:         "Instagram",
			Description:  "Лента, сторис, Reels и медиа-серверы Instagram",
			Category:     "social",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/meta.srs",
			FallbackDomains: []string{
				"instagram.com", "cdninstagram.com", "ig.me", "fbcdn.net",
			},
		},
		{
			ID:           "discord",
			Name:         "Discord",
			Description:  "Чаты, вложения и голосовые каналы Discord",
			Category:     "social",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/discord.srs",
			FallbackDomains: []string{
				"discord.com", "discord.gg", "discordapp.com", "discordapp.net",
				"discord.media", "discordcdn.com", "discordstatus.com",
			},
		},
		{
			ID:           "telegram",
			Name:         "Telegram",
			Description:  "Домены и IP-подсети Telegram для приложений и веб-версии",
			Category:     "social",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/telegram.srs",
			FallbackDomains: []string{
				"telegram.org", "t.me", "tdesktop.com", "telegra.ph", "telesco.pe",
			},
			FallbackCIDRs: []string{
				"91.108.4.0/22", "91.108.8.0/22", "91.108.12.0/22", "91.108.16.0/22",
				"91.108.20.0/22", "91.108.56.0/22", "95.161.64.0/20",
				"149.154.160.0/20", "185.76.151.0/24",
			},
		},
		{
			ID:           "ai",
			Name:         "AI-сервисы",
			Description:  "ChatGPT / OpenAI, Claude, Gemini, Copilot, Perplexity, Midjourney",
			Category:     "ai",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/google_ai.srs",
			FallbackDomains: []string{
				"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com",
				"anthropic.com", "claude.ai", "gemini.google.com", "aistudio.google.com",
				"generativelanguage.googleapis.com", "perplexity.ai", "copilot.microsoft.com",
				"midjourney.com", "cursor.sh", "cursor.com", "grok.com", "x.ai",
			},
		},
		{
			ID:           "twitter",
			Name:         "X (Twitter)",
			Description:  "Сайт x.com, twitter.com и медиа-домены twimg",
			Category:     "social",
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/twitter.srs",
			FallbackDomains: []string{
				"x.com", "twitter.com", "twimg.com", "t.co",
			},
		},
		{
			ID:           "meta",
			Name:         "Meta (Facebook, Instagram, WhatsApp)",
			Description:  "Общий список сервисов Meta",
			Category:     "social",
			Covers:       []string{"instagram"},
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/meta.srs",
			FallbackDomains: []string{
				"facebook.com", "fb.com", "fbcdn.net", "messenger.com",
				"instagram.com", "cdninstagram.com", "whatsapp.com", "whatsapp.net", "threads.net",
			},
		},
		{
			ID:           "russia_inside",
			Name:         "Популярные зарубежные (RU)",
			Description:  "Общий список популярных недоступных сервисов в РФ (объединяет соцсети, медиа и др.)",
			Category:     "popular",
			Covers:       []string{"youtube", "instagram", "discord", "twitter", "meta"},
			DomainSRSURL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/russia_inside.srs",
			FallbackDomains: []string{
				"youtube.com", "youtu.be", "googlevideo.com", "ytimg.com",
				"instagram.com", "cdninstagram.com", "facebook.com", "fbcdn.net",
				"discord.com", "discord.gg", "discordapp.com", "discordapp.net",
				"x.com", "twitter.com", "twimg.com", "ntc.party", "rutracker.org",
			},
		},
		{
			ID:           "ru_direct",
			Name:         "Российские сервисы (для исключений)",
			Description:  "Домены .ru/.рф, Госуслуги, банки, маркетплейсы — удобно для правила «Напрямую»",
			Category:     "regions",
			DomainSRSURL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ru.srs",
			IPSRSURL:     "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-ru.srs",
			FallbackDomains: []string{
				"ru", "su", "xn--p1ai", "yandex.ru", "ya.ru", "vk.com", "vk.ru",
				"mail.ru", "gosuslugi.ru", "sberbank.ru", "tbank.ru", "tinkoff.ru",
				"alfabank.ru", "vtb.ru", "ozon.ru", "wildberries.ru", "avito.ru",
				"kinopoisk.ru", "2gis.ru", "rzd.ru", "nalog.gov.ru",
			},
		},
	}
}

func PresetByID(id string) (ServicePreset, bool) {
	for _, p := range BuiltinPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return ServicePreset{}, false
}

// SplitEntries разбирает смешанный пользовательский список (домены, *.домены, IP, CIDR)
// на чистую доменную и чистую IP/CIDR части, чтобы исключить падение sing-box 1.14+ на смешанных DNS-списках.
type ParsedEntries struct {
	Domains        []string
	DomainSuffixes []string
	DomainKeywords []string
	CIDRs          []string
}

func SplitEntries(lines []string) ParsedEntries {
	seenDom := map[string]bool{}
	seenSuf := map[string]bool{}
	seenKw := map[string]bool{}
	seenCIDR := map[string]bool{}
	var res ParsedEntries

	for _, raw := range lines {
		// Поддерживаем вставку как построчно, так и через запятую/пробел
		for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ',' || r == ';'
		}) {
			s := strings.TrimSpace(tok)
			if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
				continue
			}
			// Срезаем встроенные комментарии
			if idx := strings.Index(s, " #"); idx >= 0 {
				s = strings.TrimSpace(s[:idx])
			}
			if s == "" {
				continue
			}

			// Проверяем IP / CIDR (IPv4)
			if _, ipNet, err := net.ParseCIDR(s); err == nil {
				if ipNet.IP.To4() != nil {
					c := ipNet.String()
					if !seenCIDR[c] {
						seenCIDR[c] = true
						res.CIDRs = append(res.CIDRs, c)
					}
				}
				continue
			}
			if ip := net.ParseIP(s); ip != nil {
				if v4 := ip.To4(); v4 != nil {
					c := v4.String() + "/32"
					if !seenCIDR[c] {
						seenCIDR[c] = true
						res.CIDRs = append(res.CIDRs, c)
					}
				}
				continue
			}

			// Префиксы формата geosite / v2ray
			lower := strings.ToLower(s)
			switch {
			case strings.HasPrefix(lower, "full:"):
				d := cleanDomain(strings.TrimPrefix(lower, "full:"))
				if d != "" && !seenDom[d] {
					seenDom[d] = true
					res.Domains = append(res.Domains, d)
				}
			case strings.HasPrefix(lower, "keyword:"):
				kw := strings.TrimSpace(strings.TrimPrefix(lower, "keyword:"))
				if kw != "" && !seenKw[kw] {
					seenKw[kw] = true
					res.DomainKeywords = append(res.DomainKeywords, kw)
				}
			case strings.HasPrefix(lower, "domain:"):
				d := cleanDomain(strings.TrimPrefix(lower, "domain:"))
				if d != "" && !seenSuf[d] {
					seenSuf[d] = true
					res.DomainSuffixes = append(res.DomainSuffixes, d)
				}
			default:
				// Обычный домен или *.example.com или https://example.com/path
				d := cleanDomain(lower)
				if d != "" && !seenSuf[d] {
					seenSuf[d] = true
					res.DomainSuffixes = append(res.DomainSuffixes, d)
				}
			}
		}
	}

	sort.Strings(res.Domains)
	sort.Strings(res.DomainSuffixes)
	sort.Strings(res.DomainKeywords)
	sort.Strings(res.CIDRs)
	return res
}

func (p ParsedEntries) HasDomains() bool {
	return len(p.Domains) > 0 || len(p.DomainSuffixes) > 0 || len(p.DomainKeywords) > 0
}

func (p ParsedEntries) HasCIDRs() bool {
	return len(p.CIDRs) > 0
}

func cleanDomain(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.IndexAny(s, "/?:"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, ".")
	s = strings.TrimSuffix(s, ".")
	if s == "" || strings.ContainsAny(s, " \t@") {
		return ""
	}
	return s
}

// ListCache хранит последний скачанный снимок внешних .srs / текстовых списков в /opt/etc/keenloom/modules/routing/lists/
// с записью только при изменении содержимого (WriteFileAtomicIfChanged — защита флеш-памяти).
type ListCache struct {
	dir string
}

func NewListCache(dir string) *ListCache {
	return &ListCache{dir: dir}
}

func (lc *ListCache) PresetDomainSRSPath(presetID string) string {
	return filepath.Join(lc.dir, "preset-"+presetID+"-dom.srs")
}

func (lc *ListCache) PresetIPSRSPath(presetID string) string {
	return filepath.Join(lc.dir, "preset-"+presetID+"-ip.srs")
}

func (lc *ListCache) RemoteListPath(rawURL string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(rawURL)))
	ext := ".txt"
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	switch {
	case strings.HasSuffix(lower, ".srs"):
		ext = ".srs"
	case strings.HasSuffix(lower, ".json"):
		ext = ".json"
	}
	return filepath.Join(lc.dir, "remote-"+hex.EncodeToString(h[:8])+ext)
}

func (lc *ListCache) HasFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// DownloadToCache скачивает файл списка (до 4 МиБ) и сохраняет на флеш только при изменении содержимого.
func (lc *ListCache) DownloadToCache(ctx context.Context, client *http.Client, rawURL, dstPath string) (bool, error) {
	if strings.TrimSpace(rawURL) == "" {
		return false, nil
	}
	if client == nil {
		client = http.DefaultClient
	}
	if err := os.MkdirAll(lc.dir, 0o700); err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "keenloom/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const maxListBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	if err != nil {
		return false, err
	}
	if len(data) == 0 {
		return false, fmt.Errorf("пустой файл списка")
	}
	if len(data) > maxListBytes {
		return false, fmt.Errorf("размер списка превышает 4 МиБ")
	}
	if err := config.WriteFileAtomicIfChanged(dstPath, data, 0o600); err != nil {
		return false, err
	}
	return true, nil
}
