package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/updater"
	"github.com/nikpsov/keenloom/internal/version"
)

type SystemHandlers struct {
	settings       *config.SettingsStore
	sse            *SSEHub
	ndmsClient     *ndms.Client
	opkgTun        *ndms.OpkgTunManager
	exits          *exitreg.Registry
	updater        *updater.Updater
	components     *components.Manager
	logsDir        string
	entwareArch    string
	hooksInstalled bool
	startedAt      time.Time
	memInfoFn      func() (totalMB, freeMB int)
}

func (h *SystemHandlers) SetDiagnostics(compMgr *components.Manager, logsDir, entwareArch string) {
	h.components = compMgr
	h.logsDir = logsDir
	h.entwareArch = entwareArch
}

func NewSystemHandlers(
	settings *config.SettingsStore,
	sse *SSEHub,
	ndmsClient *ndms.Client,
	opkgTun *ndms.OpkgTunManager,
	exits *exitreg.Registry,
	upd *updater.Updater,
	hooksInstalled bool,
	memInfoFn func() (int, int),
) *SystemHandlers {
	return &SystemHandlers{
		settings:       settings,
		sse:            sse,
		ndmsClient:     ndmsClient,
		opkgTun:        opkgTun,
		exits:          exits,
		updater:        upd,
		hooksInstalled: hooksInstalled,
		startedAt:      time.Now(),
		memInfoFn:      memInfoFn,
	}
}

func (h *SystemHandlers) Info(w http.ResponseWriter, r *http.Request) {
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

	arch := routerInfo.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}

	var exits []exitreg.ExitDescriptor
	if h.exits != nil {
		exits = h.exits.List()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":        version.Version,
		"commit":         version.Commit,
		"buildDate":      version.BuildDate,
		"hostname":       hostname,
		"goArch":         runtime.GOARCH,
		"goOS":           runtime.GOOS,
		"entwareArch":    h.entwareArch,
		"kernelRelease":  readKernelRelease(),
		"uptimeSec":      int64(time.Since(h.startedAt).Seconds()),
		"memTotalMB":     totalMB,
		"memFreeMB":      freeMB,
		"appAllocMB":     int(m.Sys / (1024 * 1024)),
		"ndmsReady":      ndmsReady,
		"osSupported":    !ndmsReady || routerInfo.SupportsOpkgTun,
		"router":         routerInfo,
		"opkgTunMax":     ndms.MaxOpkgTunIndex(arch) + 1,
		"hooksInstalled": h.hooksInstalled,
		"exits":          exits,
		"listenPort":     h.settings.Get().ListenPort,
		"updateBranch":   h.settings.Get().UpdateBranch,
	})
}

func (h *SystemHandlers) Policies(w http.ResponseWriter, r *http.Request) {
	if h.opkgTun == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"policies": []ndms.PolicyInfo{},
			"wans":     []ndms.WANInfo{},
		})
		return
	}
	policies, err := h.opkgTun.ListPolicies(r.Context())
	if err != nil {
		policies = []ndms.PolicyInfo{}
	}
	wans, err := h.opkgTun.ListWANs(r.Context())
	if err != nil {
		wans = []ndms.WANInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"policies": policies,
		"wans":     wans,
	})
}

type externalHostCandidate struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Source string `json:"source"` // "wan" | "keendns" | "public"
}

func isTunnelIfaceID(id string) bool {
	low := strings.ToLower(id)
	for _, prefix := range []string{"opkgtun", "wireguard", "openvpn", "sstp", "ipsec", "l2tp", "pptp"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func fetchPublicIP(ctx context.Context) string {
	client := &http.Client{Timeout: 3 * time.Second}
	for _, u := range []string{"https://api.ipify.org", "https://ifconfig.me/ip", "https://icanhazip.com"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "keenloom/"+version.Version)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		ip := strings.TrimSpace(string(body))
		if net.ParseIP(ip) != nil && net.ParseIP(ip).To4() != nil {
			return ip
		}
	}
	return ""
}

// ExternalHost определяет внешний IP роутера (WAN RCI + внешний fallback) и KeenDNS-домен.
func (h *SystemHandlers) ExternalHost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var wanIP, keenDNS string

	if h.opkgTun != nil {
		if wans, err := h.opkgTun.ListWANs(ctx); err == nil {
			// Сначала ищем подключённый физический WAN с белым IP (приоритет defaultgw).
			for _, pass := range []int{0, 1, 2} {
				for _, wn := range wans {
					if !wn.Connected || wn.Address == "" || isTunnelIfaceID(wn.ID) {
						continue
					}
					if pass == 0 && wn.DefaultGW && netctrl.IsPublicIPv4(wn.Address) {
						wanIP = wn.Address
						break
					}
					if pass == 1 && netctrl.IsPublicIPv4(wn.Address) {
						wanIP = wn.Address
						break
					}
					if pass == 2 && wn.DefaultGW {
						wanIP = wn.Address
						break
					}
				}
				if wanIP != "" {
					break
				}
			}
			// Если не нашли с defaultgw — берём любой подключённый физический WAN.
			if wanIP == "" {
				for _, wn := range wans {
					if wn.Connected && wn.Address != "" && !isTunnelIfaceID(wn.ID) {
						wanIP = wn.Address
						break
					}
				}
			}
		}
		keenDNS = h.opkgTun.GetKeenDNS(ctx)
	}

	publicIP := wanIP
	behindNAT := false
	if wanIP == "" || !netctrl.IsPublicIPv4(wanIP) {
		if wanIP != "" {
			behindNAT = true
		}
		if ext := fetchPublicIP(ctx); ext != "" {
			publicIP = ext
			if wanIP != "" && wanIP != ext {
				behindNAT = true
			}
		}
	}

	var candidates []externalHostCandidate
	seen := map[string]bool{}
	addCand := func(val, label, src string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[val] {
			return
		}
		seen[val] = true
		candidates = append(candidates, externalHostCandidate{Value: val, Label: label, Source: src})
	}

	if wanIP != "" && netctrl.IsPublicIPv4(wanIP) {
		addCand(wanIP, "Белый WAN IP", "wan")
	}
	if keenDNS != "" {
		addCand(keenDNS, "KeenDNS / Netcraze", "keendns")
	}
	if publicIP != "" && netctrl.IsPublicIPv4(publicIP) {
		addCand(publicIP, "Внешний IP (интернет)", "public")
	}

	recommended := ""
	if len(candidates) > 0 {
		recommended = candidates[0].Value
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"recommended": recommended,
		"wanIp":       wanIP,
		"publicIp":    publicIP,
		"keendns":     keenDNS,
		"behindNat":   behindNAT,
		"candidates":  candidates,
	})
}

func (h *SystemHandlers) GetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.settings.Get())
}

func (h *SystemHandlers) PatchSettings(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		ListenPort       *int    `json:"listenPort"`
		FeedURL          *string `json:"feedUrl"`
		CoresManifestURL *string `json:"coresManifestUrl"`
		UpdateBranch     *string `json:"updateBranch"`
		GitHubRepo       *string `json:"githubRepo"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON настроек", "BAD_REQUEST")
		return
	}

	prev := h.settings.Get()
	updated, err := h.settings.Update(func(s *config.Settings) {
		if patch.ListenPort != nil {
			s.ListenPort = *patch.ListenPort
		}
		if patch.FeedURL != nil {
			s.FeedURL = *patch.FeedURL
		}
		if patch.CoresManifestURL != nil {
			s.CoresManifestURL = *patch.CoresManifestURL
		}
		if patch.UpdateBranch != nil {
			s.UpdateBranch = *patch.UpdateBranch
		}
		if patch.GitHubRepo != nil {
			s.GitHubRepo = *patch.GitHubRepo
		}
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "VALIDATION_ERROR")
		return
	}

	h.sse.Publish("settings.updated", updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":        updated,
		"restartRequired": updated.ListenPort != prev.ListenPort,
	})
}

func (h *SystemHandlers) ListUpdateBranches(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater не инициализирован", "UNAVAILABLE")
		return
	}
	cfg := h.settings.Get()
	branches, err := h.updater.ListBranches(r.Context(), cfg.GitHubRepo)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "BRANCHES_FETCH_FAILED")
		return
	}
	activeBranch := strings.TrimSpace(cfg.UpdateBranch)
	if activeBranch == "" {
		activeBranch = "main"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo":         cfg.GitHubRepo,
		"activeBranch": activeBranch,
		"branches":     branches,
	})
}

func (h *SystemHandlers) CheckUpdate(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater не инициализирован", "UNAVAILABLE")
		return
	}
	cfg := h.settings.Get()
	branch := strings.TrimSpace(r.URL.Query().Get("branch"))
	if branch == "" {
		branch = cfg.UpdateBranch
	}
	info, err := h.updater.CheckBranch(r.Context(), cfg.FeedURL, cfg.GitHubRepo, branch)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "UPDATE_CHECK_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *SystemHandlers) ApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater не инициализирован", "UNAVAILABLE")
		return
	}
	var req struct {
		Branch     string `json:"branch"`
		Force      bool   `json:"force"`
		SaveBranch *bool  `json:"saveBranch"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	}

	cfg := h.settings.Get()
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = cfg.UpdateBranch
	}

	info, err := h.updater.CheckBranch(r.Context(), cfg.FeedURL, cfg.GitHubRepo, branch)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "UPDATE_CHECK_FAILED")
		return
	}

	wantSave := req.SaveBranch == nil || *req.SaveBranch
	if wantSave && req.Branch != "" {
		norm := branch
		if norm == "main" {
			norm = ""
		}
		if norm != cfg.UpdateBranch {
			if updated, uerr := h.settings.Update(func(s *config.Settings) {
				s.UpdateBranch = norm
			}); uerr == nil {
				h.sse.Publish("settings.updated", updated)
			}
		}
	}

	if !info.UpdateAvailable && !req.Force {
		writeJSON(w, http.StatusOK, map[string]any{"updated": false, "message": "установлена актуальная версия"})
		return
	}
	if err := h.updater.DownloadAndApply(r.Context(), info); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "UPDATE_APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": true,
		"version": info.LatestVersion,
		"branch":  info.Branch,
		"message": "обновление запущено, панель перезапустится через несколько секунд",
	})
}

func (h *SystemHandlers) RestartService(w http.ResponseWriter, _ *http.Request) {
	const initScript = "/opt/etc/init.d/S99keenloom"
	if _, err := os.Stat(initScript); err != nil {
		writeError(w, http.StatusNotImplemented, "init-скрипт S99keenloom не найден (режим разработки)", "NOT_AVAILABLE")
		return
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 1; "+initScript+" restart </dev/null >/dev/null 2>&1 &")
	if err := cmd.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "RESTART_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"restarting": true,
		"message":    "перезапуск службы keenloom запущен",
	})
}
