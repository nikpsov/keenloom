package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/nikpsov/keenloom/internal/config"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Не передаём неизвестные условия в DNS и не расширяем их до безусловного совпадения.
func decodeList(data []byte) (ParsedEntries, error) {
	var doc struct{ Rules []map[string]json.RawMessage }
	var out ParsedEntries
	if err := json.Unmarshal(data, &doc); err != nil {
		return out, err
	}
	for _, rule := range doc.Rules {
		for field, value := range rule {
			var values []string
			if err := json.Unmarshal(value, &values); err != nil {
				var single string
				if err := json.Unmarshal(value, &single); err != nil {
					return out, err
				}
				values = []string{single}
			}
			switch field {
			case "domain":
				out.Domains = append(out.Domains, values...)
			case "domain_keyword":
				out.DomainKeywords = append(out.DomainKeywords, values...)
			case "domain_suffix":
				out.DomainSuffixes = append(out.DomainSuffixes, values...)
			case "ip_cidr":
				for _, item := range values {
					p, err := netip.ParsePrefix(item)
					if err != nil {
						a, e := netip.ParseAddr(item)
						if e != nil {
							return out, err
						}
						p = netip.PrefixFrom(a, a.BitLen())
					}
					if p.Addr().Is4() {
						out.CIDRs = append(out.CIDRs, p.Masked().String())
					}
				}
			default:
				return out, fmt.Errorf("список содержит неподдерживаемое условие %s", field)
			}
		}
	}
	if !out.HasDomains() && !out.HasCIDRs() {
		return out, fmt.Errorf("список не содержит доменов или IPv4")
	}
	return out, nil
}

func (m *Manager) importList(ctx context.Context, rawURL, dst string) (bool, error) {
	_, bin, _, err := m.resolveInstalledCore(m.store.Get().CorePreference)
	if err != nil {
		return false, err
	}
	if err = os.MkdirAll(m.runDir, 0700); err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp(m.runDir, "list-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "input.srs")
	_, err = m.listCache.DownloadToCache(ctx, m.outboundHTTPClient(false), rawURL, src)
	if err != nil && m.isRunning() {
		_, err = m.listCache.DownloadToCache(ctx, m.outboundHTTPClient(true), rawURL, src)
	}
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	data = nil
	old, _ := os.ReadFile(dst + ".sha256")
	if bytes.Equal(old, sum[:]) && m.listCache.HasFile(dst+".index") {
		return false, nil
	}
	output := filepath.Join(dir, "list.json")
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err = exec.CommandContext(ctx, bin, "rule-set", "decompile", "-o", output, src).Run(); err != nil {
		return false, fmt.Errorf("не удалось прочитать .srs: %w", err)
	}
	info, err := os.Stat(output)
	if err != nil {
		return false, err
	}
	if info.Size() > 8<<20 {
		return false, fmt.Errorf("распакованный список больше 8 МиБ")
	}
	data, err = os.ReadFile(output)
	if err != nil {
		return false, err
	}
	parsed, err := decodeList(data)
	if err != nil {
		return false, err
	}
	data, err = json.Marshal(parsed)
	if err != nil {
		return false, err
	}
	if err = config.WriteFileAtomicIfChanged(dst+".index", data, 0600); err != nil {
		return false, err
	}
	return true, config.WriteFileAtomicIfChanged(dst+".sha256", sum[:], 0600)
}

func (lc *ListCache) loadList(p string) ParsedEntries {
	var entries ParsedEntries
	if data, err := os.ReadFile(p + ".index"); err == nil {
		if json.Unmarshal(data, &entries) != nil {
			return ParsedEntries{}
		}
	}
	return entries
}

// Компилятор и диагностика получают один и тот же снимок списков.
func collectEntries(r Rule, lc *ListCache) ParsedEntries {
	result := SplitEntries(r.Match.Entries)
	merge := func(p ParsedEntries) {
		result.Domains = append(result.Domains, p.Domains...)
		result.DomainSuffixes = append(result.DomainSuffixes, p.DomainSuffixes...)
		result.DomainKeywords = append(result.DomainKeywords, p.DomainKeywords...)
		result.CIDRs = append(result.CIDRs, p.CIDRs...)
	}
	for _, id := range r.Match.Presets {
		p, ok := PresetByID(id)
		if !ok {
			continue
		}
		var cached ParsedEntries
		if lc != nil {
			cached = lc.loadList(lc.PresetDomainSRSPath(id))
			merge(cached)
			if p.IPSRSURL != "" {
				merge(lc.loadList(lc.PresetIPSRSPath(id)))
			}
		}
		if !cached.HasDomains() {
			merge(SplitEntries(p.FallbackDomains))
		}
		result.CIDRs = append(result.CIDRs, p.FallbackCIDRs...)
	}
	if lc != nil {
		for _, rl := range r.Match.RemoteLists {
			merge(lc.loadList(lc.RemoteListPath(rl.URL)))
		}
	}
	return result
}

// Только большие статические наборы. Файлы scope должны оставаться доступными для горячей замены.
func compileLargeLists(ctx context.Context, bin string, p CompiledPlan) error {
	sets, _ := p.SingBoxConfig["route"].(map[string]any)["rule_set"].([]any)
	for _, raw := range sets {
		set := raw.(map[string]any)
		path := set["path"].(string)
		if strings.HasPrefix(filepath.Base(path), "scope-") || len(p.RuleSetFiles[filepath.Base(path)]) < 4096 {
			continue
		}
		dst := path + ".srs"
		cmd := exec.CommandContext(ctx, bin, "rule-set", "compile", "-o", dst+".new", path)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("сборка списка %s: %w", set["tag"], err)
		}
		if err := os.Rename(dst+".new", dst); err != nil {
			return err
		}
		set["format"] = "binary"
		set["path"] = dst
	}
	return nil
}
