package routing

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	DefaultGeoSiteURL = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat"
	DefaultGeoIPURL   = "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geoip.dat"

	maxGeoEntryBytes    = 32 << 20 // защита от переполнения int на 32-бит MIPS
	defaultGeoTagCap    = 50_000
	lowMemGeoTagCap     = 15_000
	geoReadBufBytes     = 64 * 1024
)

type GeoTagRef struct {
	Kind string `json:"kind"` // "geosite" | "geoip"
	Tag  string `json:"tag"`  // "youtube", "category-ru", "ru", ...
}

type GeoTagInfo struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type GeoExtractedSite struct {
	Tag            string   `json:"tag"`
	Domains        []string `json:"domains,omitempty"`
	DomainSuffixes []string `json:"domainSuffixes,omitempty"`
	DomainKeywords []string `json:"domainKeywords,omitempty"`
	Truncated      bool     `json:"truncated,omitempty"`
}

type GeoExtractedIP struct {
	Tag       string   `json:"tag"`
	CIDRs     []string `json:"cidrs,omitempty"`
	Truncated bool     `json:"truncated,omitempty"`
}

// ListGeoDatTags потоково сканирует geosite.dat или geoip.dat с буфером ~64 КБ RAM
// и возвращает список доступных тегов с количеством записей.
func ListGeoDatTags(path, kind string) ([]GeoTagInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, geoReadBufBytes)
	var out []GeoTagInfo
	for {
		tagNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read %s header: %w", kind, err)
		}
		if tagNum != 1 || wireType != 2 {
			if err := skipProtoField(br, wireType); err != nil {
				return nil, err
			}
			continue
		}
		entryLen, err := readProtoLen(br)
		if err != nil {
			return nil, err
		}
		lr := io.LimitReader(br, entryLen)
		name, count, err := scanGeoEntryMeta(lr)
		if err != nil {
			return nil, err
		}
		// Дочитываем остаток записи, если не дочитали
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return nil, err
		}
		if name != "" {
			out = append(out, GeoTagInfo{Tag: strings.ToLower(name), Count: count})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tag < out[j].Tag })
	return out, nil
}

// ExtractGeoSiteTags потоково извлекает домены ТОЛЬКО для выбранных тегов из geosite.dat,
// пропуская остальные теги через io.Discard (пиковая память ~64 КБ + размер выбранных тегов).
func ExtractGeoSiteTags(path string, wanted []string, maxPerTag int) (map[string]GeoExtractedSite, error) {
	if maxPerTag <= 0 {
		maxPerTag = defaultGeoTagCap
	}
	wantMap := make(map[string]bool, len(wanted))
	for _, w := range wanted {
		w = strings.ToLower(strings.TrimSpace(w))
		if w != "" {
			wantMap[w] = true
		}
	}
	result := make(map[string]GeoExtractedSite, len(wantMap))
	if len(wantMap) == 0 {
		return result, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, geoReadBufBytes)
	for {
		tagNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read geosite: %w", err)
		}
		if tagNum != 1 || wireType != 2 {
			if err := skipProtoField(br, wireType); err != nil {
				return nil, err
			}
			continue
		}
		entryLen, err := readProtoLen(br)
		if err != nil {
			return nil, err
		}
		lr := io.LimitReader(br, entryLen)
		extracted, matched, err := extractOneGeoSite(lr, wantMap, maxPerTag)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return nil, err
		}
		if matched {
			result[extracted.Tag] = extracted
		}
	}
	return result, nil
}

// ExtractGeoIPTags потоково извлекает IPv4 CIDR ТОЛЬКО для выбранных тегов из geoip.dat.
func ExtractGeoIPTags(path string, wanted []string, maxPerTag int) (map[string]GeoExtractedIP, error) {
	if maxPerTag <= 0 {
		maxPerTag = defaultGeoTagCap
	}
	wantMap := make(map[string]bool, len(wanted))
	for _, w := range wanted {
		w = strings.ToLower(strings.TrimSpace(w))
		if w != "" {
			wantMap[w] = true
		}
	}
	result := make(map[string]GeoExtractedIP, len(wantMap))
	if len(wantMap) == 0 {
		return result, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, geoReadBufBytes)
	for {
		tagNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read geoip: %w", err)
		}
		if tagNum != 1 || wireType != 2 {
			if err := skipProtoField(br, wireType); err != nil {
				return nil, err
			}
			continue
		}
		entryLen, err := readProtoLen(br)
		if err != nil {
			return nil, err
		}
		lr := io.LimitReader(br, entryLen)
		extracted, matched, err := extractOneGeoIP(lr, wantMap, maxPerTag)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return nil, err
		}
		if matched {
			result[extracted.Tag] = extracted
		}
	}
	return result, nil
}

func scanGeoEntryMeta(r io.Reader) (string, int, error) {
	br := bufio.NewReaderSize(r, 4096)
	var name string
	count := 0
	for {
		fieldNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			return name, count, nil
		}
		if err != nil {
			return "", 0, err
		}
		switch {
		case fieldNum == 1 && wireType == 2:
			n, err := readProtoLen(br)
			if err != nil {
				return "", 0, err
			}
			if n > 256 {
				return "", 0, errors.New("слишком длинное имя тега в .dat")
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return "", 0, err
			}
			name = strings.TrimSpace(string(buf))
		case fieldNum == 2 && wireType == 2:
			count++
			if err := skipProtoField(br, wireType); err != nil {
				return "", 0, err
			}
		default:
			if err := skipProtoField(br, wireType); err != nil {
				return "", 0, err
			}
		}
	}
}

func extractOneGeoSite(r io.Reader, want map[string]bool, maxItems int) (GeoExtractedSite, bool, error) {
	br := bufio.NewReaderSize(r, 8192)
	var res GeoExtractedSite
	matched := false
	total := 0

	for {
		fieldNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			if matched {
				res.Domains = uniqueSorted(res.Domains)
				res.DomainSuffixes = uniqueSorted(res.DomainSuffixes)
				res.DomainKeywords = uniqueSorted(res.DomainKeywords)
			}
			return res, matched, nil
		}
		if err != nil {
			return res, false, err
		}
		switch {
		case fieldNum == 1 && wireType == 2:
			n, err := readProtoLen(br)
			if err != nil {
				return res, false, err
			}
			if n > 256 {
				return res, false, errors.New("слишком длинное имя тега geosite")
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return res, false, err
			}
			tag := strings.ToLower(strings.TrimSpace(string(buf)))
			if !want[tag] {
				return res, false, nil
			}
			res.Tag = tag
			matched = true
		case fieldNum == 2 && wireType == 2:
			if !matched {
				if err := skipProtoField(br, wireType); err != nil {
					return res, false, err
				}
				continue
			}
			n, err := readProtoLen(br)
			if err != nil {
				return res, false, err
			}
			if total >= maxItems {
				res.Truncated = true
				if _, err := io.CopyN(io.Discard, br, n); err != nil {
					return res, false, err
				}
				continue
			}
			if n > 4096 {
				if _, err := io.CopyN(io.Discard, br, n); err != nil {
					return res, false, err
				}
				continue
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return res, false, err
			}
			dType, val := parseGeoDomainMsg(buf)
			val = strings.ToLower(strings.TrimSpace(val))
			if val == "" {
				continue
			}
			switch dType {
			case 0: // Plain -> keyword
				res.DomainKeywords = append(res.DomainKeywords, val)
				total++
			case 1: // Regex -> пропускаем на роутере (защита CPU/RAM)
				continue
			case 2: // RootDomain -> domain_suffix
				res.DomainSuffixes = append(res.DomainSuffixes, cleanDomain(val))
				total++
			case 3: // Full -> domain
				res.Domains = append(res.Domains, cleanDomain(val))
				total++
			}
		default:
			if err := skipProtoField(br, wireType); err != nil {
				return res, false, err
			}
		}
	}
}

func extractOneGeoIP(r io.Reader, want map[string]bool, maxItems int) (GeoExtractedIP, bool, error) {
	br := bufio.NewReaderSize(r, 8192)
	var res GeoExtractedIP
	matched := false

	for {
		fieldNum, wireType, err := readProtoKey(br)
		if errors.Is(err, io.EOF) {
			if matched {
				res.CIDRs = uniqueSorted(res.CIDRs)
			}
			return res, matched, nil
		}
		if err != nil {
			return res, false, err
		}
		switch {
		case fieldNum == 1 && wireType == 2:
			n, err := readProtoLen(br)
			if err != nil {
				return res, false, err
			}
			if n > 256 {
				return res, false, errors.New("слишком длинное имя тега geoip")
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return res, false, err
			}
			tag := strings.ToLower(strings.TrimSpace(string(buf)))
			if !want[tag] {
				return res, false, nil
			}
			res.Tag = tag
			matched = true
		case fieldNum == 2 && wireType == 2:
			if !matched {
				if err := skipProtoField(br, wireType); err != nil {
					return res, false, err
				}
				continue
			}
			n, err := readProtoLen(br)
			if err != nil {
				return res, false, err
			}
			if len(res.CIDRs) >= maxItems {
				res.Truncated = true
				if _, err := io.CopyN(io.Discard, br, n); err != nil {
					return res, false, err
				}
				continue
			}
			if n > 64 {
				if _, err := io.CopyN(io.Discard, br, n); err != nil {
					return res, false, err
				}
				continue
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return res, false, err
			}
			if cidr, ok := parseGeoCIDRMsg(buf); ok {
				res.CIDRs = append(res.CIDRs, cidr)
			}
		default:
			if err := skipProtoField(br, wireType); err != nil {
				return res, false, err
			}
		}
	}
}

func parseGeoDomainMsg(b []byte) (int, string) {
	var dType int
	var val string
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			break
		}
		b = b[n:]
		fieldNum := key >> 3
		wireType := key & 7
		switch wireType {
		case 0:
			v, m := binary.Uvarint(b)
			if m <= 0 {
				return dType, val
			}
			b = b[m:]
			if fieldNum == 1 {
				dType = int(v)
			}
		case 2:
			l, m := binary.Uvarint(b)
			if m <= 0 || l > uint64(len(b[m:])) {
				return dType, val
			}
			b = b[m:]
			if fieldNum == 2 {
				val = string(b[:l])
			}
			b = b[l:]
		case 1:
			if len(b) < 8 {
				return dType, val
			}
			b = b[8:]
		case 5:
			if len(b) < 4 {
				return dType, val
			}
			b = b[4:]
		default:
			return dType, val
		}
	}
	return dType, val
}

func parseGeoCIDRMsg(b []byte) (string, bool) {
	var ipBytes []byte
	var prefix uint32
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			break
		}
		b = b[n:]
		fieldNum := key >> 3
		wireType := key & 7
		switch wireType {
		case 0:
			v, m := binary.Uvarint(b)
			if m <= 0 {
				return "", false
			}
			b = b[m:]
			if fieldNum == 2 {
				prefix = uint32(v)
			}
		case 2:
			l, m := binary.Uvarint(b)
			if m <= 0 || l > uint64(len(b[m:])) {
				return "", false
			}
			b = b[m:]
			if fieldNum == 1 {
				ipBytes = b[:l]
			}
			b = b[l:]
		default:
			return "", false
		}
	}
	if len(ipBytes) != 4 || prefix > 32 {
		return "", false
	}
	ip := net.IPv4(ipBytes[0], ipBytes[1], ipBytes[2], ipBytes[3]).To4()
	mask := net.CIDRMask(int(prefix), 32)
	return (&net.IPNet{IP: ip.Mask(mask), Mask: mask}).String(), true
}

func readProtoKey(r *bufio.Reader) (uint64, uint64, error) {
	key, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, 0, err
	}
	return key >> 3, key & 7, nil
}

func readProtoLen(r *bufio.Reader) (int64, error) {
	l, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, err
	}
	if l > maxGeoEntryBytes {
		return 0, fmt.Errorf("некорректная длина поля protobuf (%d)", l)
	}
	return int64(l), nil
}

func skipProtoField(r *bufio.Reader, wireType uint64) error {
	switch wireType {
	case 0:
		_, err := binary.ReadUvarint(r)
		return err
	case 1:
		_, err := io.CopyN(io.Discard, r, 8)
		return err
	case 2:
		l, err := readProtoLen(r)
		if err != nil {
			return err
		}
		_, err = io.CopyN(io.Discard, r, l)
		return err
	case 5:
		_, err := io.CopyN(io.Discard, r, 4)
		return err
	default:
		return fmt.Errorf("неподдерживаемый protobuf wire type %d", wireType)
	}
}

// Хелперы кэширования нарезанных тегов и индекса тегов в ListCache (компактно, без хранения 60 МБ .dat).
func (lc *ListCache) GeoIndexPath(kind string) string {
	return filepath.Join(lc.dir, "geo-"+kind+"-index.json")
}

func (lc *ListCache) GeoTagPath(kind, tag string) string {
	return filepath.Join(lc.dir, "geo-"+kind+"-"+sanitizeTag(strings.ToLower(tag))+".json")
}

func (lc *ListCache) SaveGeoIndex(kind string, tags []GeoTagInfo) error {
	if err := os.MkdirAll(lc.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	return config.WriteFileAtomicIfChanged(lc.GeoIndexPath(kind), raw, 0o600)
}

func (lc *ListCache) LoadGeoIndex(kind string) []GeoTagInfo {
	raw, err := os.ReadFile(lc.GeoIndexPath(kind))
	if err != nil {
		return nil
	}
	var out []GeoTagInfo
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func (lc *ListCache) SaveGeoSiteTag(ext GeoExtractedSite) error {
	if err := os.MkdirAll(lc.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(ext)
	if err != nil {
		return err
	}
	return config.WriteFileAtomicIfChanged(lc.GeoTagPath("geosite", ext.Tag), raw, 0o600)
}

func (lc *ListCache) LoadGeoSiteTag(tag string) (GeoExtractedSite, bool) {
	raw, err := os.ReadFile(lc.GeoTagPath("geosite", tag))
	if err != nil {
		return GeoExtractedSite{}, false
	}
	var out GeoExtractedSite
	if json.Unmarshal(raw, &out) != nil {
		return GeoExtractedSite{}, false
	}
	return out, true
}

func (lc *ListCache) SaveGeoIPTag(ext GeoExtractedIP) error {
	if err := os.MkdirAll(lc.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(ext)
	if err != nil {
		return err
	}
	return config.WriteFileAtomicIfChanged(lc.GeoTagPath("geoip", ext.Tag), raw, 0o600)
}

func (lc *ListCache) LoadGeoIPTag(tag string) (GeoExtractedIP, bool) {
	raw, err := os.ReadFile(lc.GeoTagPath("geoip", tag))
	if err != nil {
		return GeoExtractedIP{}, false
	}
	var out GeoExtractedIP
	if json.Unmarshal(raw, &out) != nil {
		return GeoExtractedIP{}, false
	}
	return out, true
}
