package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/instances"
)

type InstanceHandlers struct {
	mgr *instances.Manager
}

func NewInstanceHandlers(mgr *instances.Manager) *InstanceHandlers {
	return &InstanceHandlers{mgr: mgr}
}

func (h *InstanceHandlers) DecodeLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Link string `json:"link"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON", "BAD_REQUEST")
		return
	}
	dec, err := h.mgr.Registry().DecodeAny(req.Link)
	if err != nil {
		writeError(w, http.StatusBadRequest, "не удалось распознать ссылку: "+err.Error(), "BAD_LINK")
		return
	}
	writeJSON(w, http.StatusOK, dec)
}

func (h *InstanceHandlers) List(w http.ResponseWriter, _ *http.Request) {
	if h.mgr == nil {
		writeJSON(w, http.StatusOK, []instances.InstanceView{})
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.ListViews())
}

func (h *InstanceHandlers) Suggest(w http.ResponseWriter, r *http.Request) {
	engine := r.URL.Query().Get("engine")
	writeJSON(w, http.StatusOK, h.mgr.Suggest(r.Context(), engine))
}

func (h *InstanceHandlers) Create(w http.ResponseWriter, r *http.Request) {
	var inst engines.Instance
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&inst); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON инстанса", "BAD_REQUEST")
		return
	}
	created, err := h.mgr.Create(r.Context(), inst)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "CREATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (h *InstanceHandlers) Update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var patch instances.InstancePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON обновления", "BAD_REQUEST")
		return
	}
	updated, err := h.mgr.Update(r.Context(), id, patch)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "UPDATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *InstanceHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.Delete(r.Context(), id); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, instances.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *InstanceHandlers) Start(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if inst, ok := h.mgr.Store().Get(id); ok {
		inst.Enabled = true
		_, _ = h.mgr.Store().Save(inst)
	}
	if err := h.mgr.Start(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "START_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *InstanceHandlers) Stop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if inst, ok := h.mgr.Store().Get(id); ok {
		inst.Enabled = false
		_, _ = h.mgr.Store().Save(inst)
	}
	h.mgr.Stop(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *InstanceHandlers) Restart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.Start(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "RESTART_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *InstanceHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": h.mgr.Logs(id, tail),
	})
}

func (h *InstanceHandlers) AddUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var user engines.ServerUser
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&user); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON пользователя", "BAD_REQUEST")
		return
	}
	created, err := h.mgr.AddUser(r.Context(), id, user)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "ADD_USER_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, created)
}

func (h *InstanceHandlers) UpdateUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	var patch instances.UserPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON обновления пользователя", "BAD_REQUEST")
		return
	}
	updated, err := h.mgr.UpdateUser(r.Context(), id, uid, patch)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "UPDATE_USER_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *InstanceHandlers) RotateUserKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	updated, err := h.mgr.RotateUserKey(r.Context(), id, uid)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, instances.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "ROTATE_KEY_FAILED")
		return
	}
	resp := map[string]any{"user": updated}
	if link, lerr := h.mgr.UserLink(id, uid); lerr == nil {
		resp["link"] = link
		if png, qErr := qrcode.Encode(link, qrcode.Medium, 256); qErr == nil {
			resp["qrDataUrl"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *InstanceHandlers) DeleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	if err := h.mgr.DeleteUser(r.Context(), id, uid); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DEL_USER_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *InstanceHandlers) UserLink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	link, err := h.mgr.UserLink(id, uid)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "LINK_FAILED")
		return
	}
	resp := map[string]any{"link": link}
	if png, qErr := qrcode.Encode(link, qrcode.Medium, 256); qErr == nil {
		resp["qrDataUrl"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	writeJSON(w, http.StatusOK, resp)
}
