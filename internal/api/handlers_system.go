package api

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/version"
)

type SystemHandlers struct {
	settings  *config.SettingsStore
	sse       *SSEHub
	startedAt time.Time
	memInfoFn func() (totalMB, freeMB int)
}

func NewSystemHandlers(settings *config.SettingsStore, sse *SSEHub, memInfoFn func() (int, int)) *SystemHandlers {
	return &SystemHandlers{
		settings:  settings,
		sse:       sse,
		startedAt: time.Now(),
		memInfoFn: memInfoFn,
	}
}

func (h *SystemHandlers) Info(w http.ResponseWriter, _ *http.Request) {
	hostname, _ := os.Hostname()
	var totalMB, freeMB int
	if h.memInfoFn != nil {
		totalMB, freeMB = h.memInfoFn()
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	writeJSON(w, http.StatusOK, map[string]any{
		"version":     version.Version,
		"commit":      version.Commit,
		"buildDate":   version.BuildDate,
		"hostname":    hostname,
		"goArch":      runtime.GOARCH,
		"goOS":        runtime.GOOS,
		"uptimeSec":   int64(time.Since(h.startedAt).Seconds()),
		"memTotalMB":  totalMB,
		"memFreeMB":   freeMB,
		"appAllocMB":  int(m.Sys / (1024 * 1024)),
		"ndmsReady":   false,
		"ndmsNote":    "Интеграция NDMS RCI/OpkgTun подключается на Этапе 1",
		"listenPort":  h.settings.Get().ListenPort,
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
