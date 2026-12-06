package api

import (
	"net/http"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
)

type CoreHandlers struct {
	mgr      *cores.Manager
	settings *config.SettingsStore
	sse      *SSEHub
}

func NewCoreHandlers(mgr *cores.Manager, settings *config.SettingsStore, sse *SSEHub) *CoreHandlers {
	return &CoreHandlers{mgr: mgr, settings: settings, sse: sse}
}

func (h *CoreHandlers) List(w http.ResponseWriter, _ *http.Request) {
	if h.mgr == nil {
		writeJSON(w, http.StatusOK, []cores.CoreStatus{})
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.ListStatus())
}

func (h *CoreHandlers) Refresh(w http.ResponseWriter, r *http.Request) {
	url := h.settings.Get().CoresManifestURL
	if _, err := h.mgr.RefreshManifest(r.Context(), url); err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "MANIFEST_ERROR")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.ListStatus())
}

func (h *CoreHandlers) Install(w http.ResponseWriter, r *http.Request) {
	eng := r.PathValue("engine")
	meta, err := h.mgr.InstallFromManifest(r.Context(), eng, func(pct int) {
		h.sse.Publish("core.progress", map[string]any{"engine": eng, "percent": pct})
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "INSTALL_ERROR")
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (h *CoreHandlers) Upload(w http.ResponseWriter, r *http.Request) {
	eng := r.PathValue("engine")
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "ожидается multipart файл .tar.gz", "BAD_UPLOAD")
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "поле file обязательно", "BAD_UPLOAD")
		return
	}
	defer f.Close()

	meta, err := h.mgr.InstallFromTarGz(eng, "manual-upload", "", "", f)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPLOAD_ERROR")
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (h *CoreHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	eng := r.PathValue("engine")
	if err := h.mgr.Delete(eng); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DELETE_ERROR")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
