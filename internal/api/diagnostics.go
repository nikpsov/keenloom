package api

import (
	"fmt"
	"io"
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
	reQuerySecret = regexp.MustCompile(`(?i)(\b(?:pass|password|token|secret|key|auth|cookie|vk_token|access_token)=)([^&\s"'\]]+)`)
	reKVSecret    = regexp.MustCompile(`(?i)("?(?:password|pass|token|secret|vk_token|cookie|authorization|x-ndm-[a-z-]+)"?\s*[:=]\s*"?)([^"\s,}\]&]+)`)
	reFlagSecret  = regexp.MustCompile(`(?i)((?:^|\s)--?(?:pass|password|token|secret|key)\s+)(\S+)`)
	reProtoLink   = regexp.MustCompile(`(?i)\b(mrtt|qwdtt|wdtt|klhub)://\S+`)
)

// SanitizeLogText маскирует пароли, токены, куки и ссылки подключения в логах перед экспортом.
func SanitizeLogText(s string) string {
	s = reProtoLink.ReplaceAllString(s, "$1://***")
	s = reQuerySecret.ReplaceAllString(s, "$1***")
	s = reKVSecret.ReplaceAllString(s, "$1***")
	s = reFlagSecret.ReplaceAllString(s, "$1***")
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
		if idx := strings.IndexByte(string(raw), '\n'); idx >= 0 && idx+1 < len(raw) {
			raw = raw[idx+1:]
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

	hostname, _ := os.Hostname()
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
		model = hostname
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

	if h.components != nil {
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
		daemonLines := readTailLines(filepath.Join(h.logsDir, "keenloom.log"), 400)
		b.WriteString("\n=== Service Log (keenloom.log) ===\n")
		if len(daemonLines) == 0 {
			b.WriteString("(empty)\n")
		} else {
			b.WriteString(SanitizeLogText(strings.Join(daemonLines, "\n")) + "\n")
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
					b.WriteString(SanitizeLogText(strings.Join(lines, "\n")) + "\n")
				}
			}
		}
	}

	filename := fmt.Sprintf("keenloom-diagnostics-%s.txt", now.Format("20060102-1504"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
