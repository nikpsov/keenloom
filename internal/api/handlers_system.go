package api

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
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
	hooksInstalled bool
	startedAt      time.Time
	memInfoFn      func() (totalMB, freeMB int)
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
		"uptimeSec":      int64(time.Since(h.startedAt).Seconds()),
		"memTotalMB":     totalMB,
		"memFreeMB":      freeMB,
		"appAllocMB":     int(m.Sys / (1024 * 1024)),
		"ndmsReady":      ndmsReady,
		"osSupported":    !ndmsReady || routerInfo.SupportsOpkgTun,
		"router":         routerInfo,
		"opkgTunMax":     ndms.MaxOpkgTunIndex(arch) + 1,
		"defaultWorkers": engines.DefaultWorkers(arch),
		"hooksInstalled": h.hooksInstalled,
		"exits":          exits,
		"listenPort":     h.settings.Get().ListenPort,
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

func (h *SystemHandlers) GetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.settings.Get())
}

func (h *SystemHandlers) PatchSettings(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		ListenPort       *int    `json:"listenPort"`
		FeedURL          *string `json:"feedUrl"`
		CoresManifestURL *string `json:"coresManifestUrl"`
		UpdateViaExit    *string `json:"updateViaExit"`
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
		if patch.UpdateViaExit != nil {
			s.UpdateViaExit = *patch.UpdateViaExit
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

func (h *SystemHandlers) CheckUpdate(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater не инициализирован", "UNAVAILABLE")
		return
	}
	info, err := h.updater.Check(r.Context(), h.settings.Get().FeedURL)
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
	info, err := h.updater.Check(r.Context(), h.settings.Get().FeedURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "UPDATE_CHECK_FAILED")
		return
	}
	if !info.UpdateAvailable {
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
		"message": "обновление запущено, панель перезапустится через несколько секунд",
	})
}
