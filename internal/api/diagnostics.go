package api

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/version"
)

var (
	reAuthUser       = regexp.MustCompile(`(?im)(\[auth\][^\r\n"]*?)"(?:\\.|[^"\\\r\n])*"`)
	reHubName        = regexp.MustCompile(`(?im)(\[hub\] (?:Хаб|Узел|входящий check-in от узла) )[^\r\n]+( \([^()\r\n]*\)(?: применён| отключился|: model=|$)| приостановлен \()`)
	reSessionName    = regexp.MustCompile(`(?i)(\b(?:session[_-]?id|user(?:name)?|login)|сессия)(?:["']?[ \t]*[:=][ \t]*|[ \t]+)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^ \t\r\n,;)\]]+)`)
	reHubSession     = regexp.MustCompile(`(?i)\bkl-[^\s,()]+-(?:qwdtt|mrtt)-[cs]\d+\b`)
	reHeaderSecret   = regexp.MustCompile(`(?im)(\b(?:authorization|proxy-authorization|cookie|set-cookie)[ \t]*:[ \t]*)[^\r\n]+`)
	reCommandSecret  = regexp.MustCompile(`(?i)((?:^|\s)--?(?:pass|password|token|key|secret)[ \t]+)(?:"(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|\S+)`)
	reSensitiveValue = regexp.MustCompile(`(?i)(\b(?:private[-_]?key|preshared[-_]?key|authorization|cookie|password|pass|token|secret|access_token|vk_token|x-ndm-[a-z-]+|auth|key)"?[ \t]*(?:[:=]|[ \t])[ \t]*)(?:"(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|(?:Bearer[ \t]+|Basic[ \t]+)?[^\s,)}&\]]+)`)
	reUserInfo       = regexp.MustCompile(`(?i)(\b(?:https?|socks5h?)://)[^/\s@]+@`)
	reIPv4           = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	reProtoLink      = regexp.MustCompile(`(?i)\b(mrtt|qwdtt|wdtt|klhub)://\S+`)
)

// SanitizeLogText маскирует пароли, токены, куки и ссылки подключения в логах перед экспортом.
func SanitizeLogText(s string) string {
	if strings.Contains(s, "[auth]") {
		s = reAuthUser.ReplaceAllString(s, `$1"[user]"`)
	}
	if strings.Contains(s, "[hub]") {
		s = reHubName.ReplaceAllString(s, "$1[name]$2")
	}
	s = reSessionName.ReplaceAllString(s, "$1 [hidden]")
	s = reHubSession.ReplaceAllString(s, "[session]")
	s = reHeaderSecret.ReplaceAllString(s, "$1***")
	s = reCommandSecret.ReplaceAllString(s, "$1***")
	s = reSensitiveValue.ReplaceAllString(s, "$1***")
	s = reProtoLink.ReplaceAllString(s, "$1://***")
	s = reUserInfo.ReplaceAllString(s, "$1***@")
	return s
}

func readKernelRelease() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func readTailLines(path string, maxLines int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil
	}
	const maxWindow = int64(128 * 1024)
	if maxLines > 0 && info.Size() > maxWindow {
		_, _ = f.Seek(info.Size()-maxWindow, io.SeekStart)
	}
	raw, err := io.ReadAll(f)
	if err != nil || len(raw) == 0 {
		return nil
	}
	if maxLines > 0 && info.Size() > maxWindow {
		if idx := bytes.IndexByte(raw, '\n'); idx >= 0 {
			raw = raw[idx+1:]
		} else {
			return nil
		}
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\r\n"), "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

// ServiceLogs возвращает последние строки лога самого демона keenloom (/var/run/keenloom/logs/keenloom.log).
func (h *SystemHandlers) ServiceLogs(w http.ResponseWriter, r *http.Request) {
	tail := 200
	if q := strings.TrimSpace(r.URL.Query().Get("tail")); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n <= 1000 {
			tail = n
		}
	}
	var lines []string
	if h.logsDir != "" {
		lines = readTailLines(filepath.Join(h.logsDir, "keenloom.log"), tail)
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

// DownloadDiagnostics формирует единый текстовый диагностический файл для прикрепления к GitHub Issue
// (сводка окружения + санитизированные логи демона и инстансов).
func (h *SystemHandlers) DownloadDiagnostics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	now := time.Now()

	var totalMB, freeMB int
	if h.memInfoFn != nil {
		totalMB, freeMB = h.memInfoFn()
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	var routerInfo ndms.RouterInfo
	ndmsReady := false
	if h.ndmsClient != nil {
		if cached, ok := h.ndmsClient.CachedInfo(); ok {
			routerInfo = cached
		} else {
			routerInfo = h.ndmsClient.DetectRouter(r.Context())
		}
		ndmsReady = routerInfo.TransportMode != "" && routerInfo.TransportMode != "unavailable"
	}

	b.WriteString("=== keenloom Diagnostics ===\n")
	b.WriteString("Generated: " + now.Format(time.RFC3339) + "\n")
	b.WriteString(fmt.Sprintf("keenloom:  %s (commit %s, built %s, branch %s)\n",
		version.Version, version.Commit, version.BuildDate, h.settings.Get().UpdateBranch))
	model := routerInfo.Model
	if model == "" {
		model = "unknown"
	}
	b.WriteString(fmt.Sprintf("Router:    %s\n", model))
	if routerInfo.Release != "" {
		b.WriteString(fmt.Sprintf("KeeneticOS: %s\n", routerInfo.Release))
	}
	if kr := readKernelRelease(); kr != "" {
		b.WriteString(fmt.Sprintf("Kernel:    %s\n", kr))
	}
	b.WriteString(fmt.Sprintf("Arch:      entware=%s go=%s/%s\n", h.entwareArch, runtime.GOOS, runtime.GOARCH))
	b.WriteString(fmt.Sprintf("Memory:    free=%d MB / total=%d MB (keenloom=%d MB)\n", freeMB, totalMB, int(m.Sys/(1024*1024))))
	b.WriteString(fmt.Sprintf("NDMS:      ready=%v transport=%s hooks=%v\n", ndmsReady, routerInfo.TransportMode, h.hooksInstalled))
	b.WriteString(fmt.Sprintf("Uptime:    %ds\n", int64(time.Since(h.startedAt).Seconds())))

	b.WriteString("\n=== Network Diagnostics ===\n")
	if ifaces, err := net.Interfaces(); err == nil {
		up := 0
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp != 0 {
				up++
			}
		}
		fmt.Fprintf(&b, "interfaces total=%d up=%d\n", len(ifaces), up)
	} else {
		b.WriteString("interfaces unavailable\n")
	}
	if h.components != nil {
		for _, line := range h.components.NetworkDiagnostics() {
			b.WriteString(line + "\n")
		}
		comps := h.components.List()
		if len(comps) > 0 {
			b.WriteString("\n=== Components & Cores ===\n")
			for _, c := range comps {
				b.WriteString(fmt.Sprintf("- %s (%s): state=%s installed=%v enabled=%v\n",
					c.Name, c.ID, c.State, c.Installed, c.Enabled))
				for _, line := range h.components.Diagnostics(c.ID) {
					b.WriteString("    - " + SanitizeLogText(line) + "\n")
				}
				for _, core := range c.Cores {
					ver := core.Version
					if ver == "" {
						ver = "not-installed"
					}
					b.WriteString(fmt.Sprintf("    * %s: installed=%v version=%s arch=%s\n",
						core.Engine, core.Installed, ver, core.Arch))
				}
			}
		}
	}

	if h.logsDir != "" {
		// Псевдонимы согласованы между журналами одного отчёта. Память ограничена.
		aliases := map[string]string{}
		redact := func(lines []string) string {
			return reIPv4.ReplaceAllStringFunc(SanitizeLogText(strings.Join(lines, "\n")), func(ip string) string {
				if name, ok := aliases[ip]; ok {
					return name
				}
				if len(aliases) >= 256 {
					return "[ip]"
				}
				name := fmt.Sprintf("[ip-%d]", len(aliases)+1)
				aliases[strings.Clone(ip)] = name
				return name
			})
		}
		daemonLines := readTailLines(filepath.Join(h.logsDir, "keenloom.log"), 400)
		b.WriteString("\n=== Service Log (keenloom.log) ===\n")
		if len(daemonLines) == 0 {
			b.WriteString("(empty)\n")
		} else {
			b.WriteString(redact(daemonLines) + "\n")
		}

		entries, err := os.ReadDir(h.logsDir)
		if err == nil {
			var names []string
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				if strings.HasSuffix(name, ".log") && name != "keenloom.log" {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				lines := readTailLines(filepath.Join(h.logsDir, name), 200)
				b.WriteString(fmt.Sprintf("\n=== Instance Log (%s) ===\n", name))
				if len(lines) == 0 {
					b.WriteString("(empty)\n")
				} else {
					b.WriteString(redact(lines) + "\n")
				}
			}
		}
	}

	filename := fmt.Sprintf("keenloom-diagnostics-%s.txt", now.Format("20060102-1504"))

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, b.String())
}
