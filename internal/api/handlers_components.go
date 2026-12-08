package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nikpsov/keenloom/internal/components"
)

type ComponentHandlers struct {
	mgr *components.Manager
}

func NewComponentHandlers(mgr *components.Manager) *ComponentHandlers {
	return &ComponentHandlers{mgr: mgr}
}

func (h *ComponentHandlers) List(w http.ResponseWriter, _ *http.Request) {
	if h.mgr == nil {
		writeJSON(w, http.StatusOK, []components.ComponentView{})
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.List())
}

func (h *ComponentHandlers) Refresh(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeJSON(w, http.StatusOK, []components.ComponentView{})
		return
	}
	list, err := h.mgr.RefreshManifest(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "MANIFEST_ERROR")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *ComponentHandlers) Install(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	var req struct {
		Artifacts []string `json:"artifacts"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	}
	view, err := h.mgr.InstallWithArtifacts(r.Context(), id, req.Artifacts)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "COMPONENT_INSTALL_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *ComponentHandlers) InstallArtifact(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	engine := r.PathValue("engine")
	meta, err := h.mgr.InstallArtifact(r.Context(), id, engine)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "ARTIFACT_INSTALL_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (h *ComponentHandlers) UploadArtifact(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	engine := r.PathValue("engine")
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

	meta, err := h.mgr.UploadArtifact(r.Context(), id, engine, f)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "ARTIFACT_UPLOAD_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (h *ComponentHandlers) DeleteArtifact(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	engine := r.PathValue("engine")
	if err := h.mgr.DeleteArtifact(r.Context(), id, engine); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "ARTIFACT_DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *ComponentHandlers) Uninstall(w http.ResponseWriter, r *http.Request) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	var req struct {
		PurgeData bool `json:"purgeData"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	}
	view, err := h.mgr.Uninstall(r.Context(), id, req.PurgeData)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "COMPONENT_UNINSTALL_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *ComponentHandlers) Enable(w http.ResponseWriter, r *http.Request) {
	h.setEnabled(w, r, true)
}

func (h *ComponentHandlers) Disable(w http.ResponseWriter, r *http.Request) {
	h.setEnabled(w, r, false)
}

func (h *ComponentHandlers) setEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	if h.mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "менеджер компонентов не инициализирован", "UNAVAILABLE")
		return
	}
	id := r.PathValue("id")
	view, err := h.mgr.SetEnabled(r.Context(), id, enabled)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, components.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "COMPONENT_TOGGLE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func requireComponentActive(mgr *components.Manager, modID string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mgr == nil || !mgr.IsActive(modID) {
			writeError(w, http.StatusConflict, "компонент "+modID+" не установлен или отключён", "COMPONENT_INACTIVE")
			return
		}
		next.ServeHTTP(w, r)
	})
}
