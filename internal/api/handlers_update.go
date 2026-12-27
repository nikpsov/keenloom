package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/backup"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/updater"
)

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
	cacheKey := branch
	if cacheKey == "" {
		cacheKey = "main"
	}
	cacheKey = updateCacheKey(cfg, cacheKey)
	useCache := r.URL.Query().Get("cached") == "1" || r.URL.Query().Get("cached") == "true"
	if useCache {
		h.cacheMu.Lock()
		if entry, ok := h.updateCache[cacheKey]; ok && time.Since(entry.fetchedAt) < time.Hour {
			h.cacheMu.Unlock()
			writeJSON(w, http.StatusOK, entry.info)
			return
		}
		h.cacheMu.Unlock()
	}

	check := func(ctx context.Context) (updater.UpdateInfo, error) {
		return h.updater.CheckBranch(ctx, cfg.FeedURL, cfg.GitHubRepo, branch)
	}
	var info updater.UpdateInfo
	var err error
	if useCache {
		// Share only overlapping background checks. Manual requests always go upstream.
		info, err = h.checks.Get(r.Context(), cacheKey, 0, check)
	} else {
		info, err = check(r.Context())
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "UPDATE_CHECK_FAILED")
		return
	}
	h.cacheMu.Lock()
	if h.updateCache == nil {
		h.updateCache = make(map[string]cachedUpdateCheck)
	}
	if len(h.updateCache) >= 8 {
		for k, v := range h.updateCache {
			if time.Since(v.fetchedAt) >= 3*time.Minute {
				delete(h.updateCache, k)
			}
		}
		if len(h.updateCache) >= 8 {
			clear(h.updateCache)
		}
	}
	h.updateCache[cacheKey] = cachedUpdateCheck{info: info, fetchedAt: time.Now()}
	if !useCache && h.changelogCache != nil {
		delete(h.changelogCache, cacheKey)
	}
	h.cacheMu.Unlock()
	writeJSON(w, http.StatusOK, info)
}

func (h *SystemHandlers) UpdateChangelog(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeError(w, http.StatusServiceUnavailable, "updater не инициализирован", "UNAVAILABLE")
		return
	}
	cfg := h.settings.Get()
	branch := strings.TrimSpace(r.URL.Query().Get("branch"))
	if branch == "" {
		branch = strings.TrimSpace(cfg.UpdateBranch)
	}
	if branch == "" {
		branch = "main"
	}
	cacheKey := updateCacheKey(cfg, branch)
	h.cacheMu.Lock()
	if entry, ok := h.changelogCache[cacheKey]; ok && time.Since(entry.fetchedAt) < 3*time.Minute {
		h.cacheMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"branch":   branch,
			"markdown": entry.markdown,
		})
		return
	}
	h.cacheMu.Unlock()

	md, err := h.updater.FetchChangelog(r.Context(), cfg.GitHubRepo, branch)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "CHANGELOG_FETCH_FAILED")
		return
	}
	h.cacheMu.Lock()
	if h.changelogCache == nil {
		h.changelogCache = make(map[string]cachedChangelog)
	}
	if len(h.changelogCache) >= 8 {
		for k, v := range h.changelogCache {
			if time.Since(v.fetchedAt) >= 3*time.Minute {
				delete(h.changelogCache, k)
			}
		}
		if len(h.changelogCache) >= 8 {
			clear(h.changelogCache)
		}
	}
	h.changelogCache[cacheKey] = cachedChangelog{markdown: md, fetchedAt: time.Now()}
	h.cacheMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"branch":   branch,
		"markdown": md,
	})
}

func updateCacheKey(cfg config.Settings, branch string) string {
	return strings.Join([]string{cfg.EffectiveUpdateMode(), cfg.UpdateConnection, cfg.UpdateDNS, cfg.FeedURL, cfg.GitHubRepo, branch}, "\x00")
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

	var snapshotID, snapshotWarn string
	if h.backups != nil && h.settings.Get().AutoSnapshotEnabled() {
		snap, serr := h.backups.CreateAutoSnapshot(backup.KindPreUpdate, &backup.UpdateMeta{
			TargetVersion: info.LatestVersion,
			TargetBranch:  info.Branch,
			Source:        info.Source,
		}, h.settings.Get().AutoSnapshotBinariesEnabled())
		if serr != nil {
			log.Printf("[updater] pre-update snapshot warning: %v", serr)
			snapshotWarn = serr.Error()
		} else {
			snapshotID = snap.ID
		}
	}

	downloadCtx, route := netctrl.CaptureUpdateRoute(r.Context())
	attempt, err := h.updater.DownloadAndApply(downloadCtx, info)
	if err != nil {
		if errors.Is(err, updater.ErrBusy) {
			writeError(w, http.StatusConflict, err.Error(), "UPDATE_BUSY")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "UPDATE_APPLY_FAILED")
		return
	}
	resp := map[string]any{
		"updated": true,
		"attempt": attempt,
		"started": h.startedAt.UTC().Format(time.RFC3339Nano),
		"commit":  info.LatestCommit,
		"route":   *route,
		"version": info.LatestVersion,
		"branch":  info.Branch,
		"message": "обновление запущено, панель перезапустится через несколько секунд",
	}
	if snapshotID != "" {
		resp["snapshotId"] = snapshotID
	}
	if snapshotWarn != "" {
		resp["snapshotWarning"] = snapshotWarn
	}
	writeJSON(w, http.StatusOK, resp)
}
