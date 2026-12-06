package ndms

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

// RouterInfo описывает аппаратную и программную платформу Keenetic / Netcraze.
type RouterInfo struct {
	Release          string   `json:"release"`
	Major            int      `json:"major"`
	Minor            int      `json:"minor"`
	Model            string   `json:"model"`
	NormalizedModel  string   `json:"normalizedModel"`
	Arch             string   `json:"arch"`
	Components       []string `json:"components,omitempty"`
	SupportsOpkgTun  bool     `json:"supportsOpkgTun"`
	SupportsRCIToken bool     `json:"supportsRCIToken"`
	TransportMode    string   `json:"transportMode"` // "http" | "scgi" | "token" | "unavailable"
}

var (
	ansiCSIRegex  = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	modelNumRegex = regexp.MustCompile(`(?i)\b(?:KN|NC)-(\d+)\b`)
	releaseRegex  = regexp.MustCompile(`^(\d+)\.(\d+)`)
)

// NormalizeModel приводит Netcraze NC-xxxx и Keenetic KN-xxxx к единому виду.
func NormalizeModel(raw string) string {
	raw = strings.TrimSpace(raw)
	if m := modelNumRegex.FindStringSubmatch(raw); len(m) == 2 {
		return "KN-" + m[1]
	}
	return raw
}

func fillVersionFlags(info *RouterInfo) {
	if m := releaseRegex.FindStringSubmatch(strings.TrimSpace(info.Release)); len(m) == 3 {
		info.Major, _ = strconv.Atoi(m[1])
		info.Minor, _ = strconv.Atoi(m[2])
	}
	info.NormalizedModel = NormalizeModel(info.Model)
	info.SupportsOpkgTun = info.Major >= 5
	info.SupportsRCIToken = info.Major > 5 || (info.Major == 5 && info.Minor >= 2)
}

// ParseNDMCVersion разбирает вывод `/bin/ndmc -c "show version"`
// (с учётом ANSI-кодов, переноса длинных строк и правила first-wins).
func ParseNDMCVersion(raw string) RouterInfo {
	clean := ansiCSIRegex.ReplaceAllString(raw, "")
	lines := strings.Split(clean, "\n")

	// Склеиваем перенесённые длинные строки без ':'.
	var merged []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.Contains(trimmed, ":") && len(merged) > 0 {
			merged[len(merged)-1] += trimmed
			continue
		}
		merged = append(merged, trimmed)
	}

	var info RouterInfo
	seen := make(map[string]bool)
	for _, line := range merged {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if v == "" || seen[k] {
			continue
		}
		seen[k] = true
		switch k {
		case "release":
			info.Release = v
		case "hw_id", "model":
			if info.Model == "" {
				info.Model = v
			}
		case "arch":
			info.Arch = v
		case "components":
			for _, c := range strings.Split(v, ",") {
				if c = strings.TrimSpace(c); c != "" {
					info.Components = append(info.Components, c)
				}
			}
		}
	}
	fillVersionFlags(&info)
	return info
}

// ParseComponentsXML разбирает /etc/components.xml (офлайн fallback).
func ParseComponentsXML(data []byte) (RouterInfo, error) {
	var doc struct {
		Model      string `xml:"model,attr"`
		Version    string `xml:"version,attr"`
		Components []struct {
			Name string `xml:"name"`
		} `xml:"component"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return RouterInfo{}, err
	}
	info := RouterInfo{
		Release: strings.TrimSpace(doc.Version),
		Model:   strings.TrimSpace(doc.Model),
	}
	for _, c := range doc.Components {
		if name := strings.TrimSpace(c.Name); name != "" {
			info.Components = append(info.Components, name)
		}
	}
	fillVersionFlags(&info)
	return info, nil
}
