package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/nikpsov/keenloom/internal/config"
)

func (h *SystemHandlers) GetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.settings.Get())
}

func (h *SystemHandlers) PatchSettings(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		ListenPort                  *int    `json:"listenPort"`
		FeedURL                     *string `json:"feedUrl"`
		CoresManifestURL            *string `json:"coresManifestUrl"`
		UpdateBranch                *string `json:"updateBranch"`
		UpdateMode                  *string `json:"updateMode"`
		UpdateConnection            *string `json:"updateConnection"`
		UpdateDNS                   *string `json:"updateDns"`
		UpdateFallbackOnly          *bool   `json:"updateFallbackOnly"`
		GitHubRepo                  *string `json:"githubRepo"`
		AutoSnapshotOnUpdate        *bool   `json:"autoSnapshotOnUpdate"`
		AutoSnapshotIncludeBinaries *bool   `json:"autoSnapshotIncludeBinaries"`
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
		if patch.UpdateConnection != nil {
			s.UpdateConnection = *patch.UpdateConnection
		}
		if patch.UpdateDNS != nil {
			s.UpdateDNS = *patch.UpdateDNS
		}
		if patch.UpdateMode != nil {
			s.UpdateMode = strings.ToLower(strings.TrimSpace(*patch.UpdateMode))
			s.UpdateFallbackOnly = s.UpdateMode == "auto"
		} else if patch.UpdateFallbackOnly != nil {
			s.UpdateFallbackOnly = *patch.UpdateFallbackOnly
			if strings.TrimSpace(s.UpdateConnection) == "" {
				s.UpdateMode = "off"
			} else if s.UpdateFallbackOnly {
				s.UpdateMode = "auto"
			} else {
				s.UpdateMode = "always"
			}
		} else if patch.UpdateConnection != nil {
			if strings.TrimSpace(s.UpdateConnection) == "" {
				s.UpdateMode = "off"
				s.UpdateFallbackOnly = false
			} else if s.UpdateMode == "" || s.UpdateMode == "off" {
				if s.UpdateFallbackOnly {
					s.UpdateMode = "auto"
				} else {
					s.UpdateMode = "always"
				}
			}
		}
		if patch.GitHubRepo != nil {
			s.GitHubRepo = *patch.GitHubRepo
		}
		if patch.AutoSnapshotOnUpdate != nil {
			s.AutoSnapshotOnUpdate = *patch.AutoSnapshotOnUpdate
		}
		if patch.AutoSnapshotIncludeBinaries != nil {
			s.AutoSnapshotIncludeBinaries = *patch.AutoSnapshotIncludeBinaries
		}
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "VALIDATION_ERROR")
		return
	}

	if updated.EffectiveUpdateMode() != prev.EffectiveUpdateMode() ||
		updated.UpdateConnection != prev.UpdateConnection ||
		updated.UpdateDNS != prev.UpdateDNS ||
		updated.UpdateFallbackOnly != prev.UpdateFallbackOnly {
		h.updateRouteTracker.Reset()
	}

	h.sse.Publish("settings.updated", updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":        updated,
		"restartRequired": updated.ListenPort != prev.ListenPort,
	})
}
