package vkturn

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

type instanceHandlers struct {
	mgr *instances.Manager
}

func newInstanceHandlers(mgr *instances.Manager) *instanceHandlers {
	return &instanceHandlers{mgr: mgr}
}

func (h *instanceHandlers) ServersPresence(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.ServersPresence(r.Context()))
}

func (h *instanceHandlers) DecodeLink(w http.ResponseWriter, r *http.Request) {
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

func (h *instanceHandlers) List(w http.ResponseWriter, _ *http.Request) {
	if h.mgr == nil {
		writeJSON(w, http.StatusOK, []instances.InstanceView{})
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.ListViews())
}

func (h *instanceHandlers) Suggest(w http.ResponseWriter, r *http.Request) {
	engine := r.URL.Query().Get("engine")
	writeJSON(w, http.StatusOK, h.mgr.Suggest(r.Context(), engine))
}

func (h *instanceHandlers) Create(w http.ResponseWriter, r *http.Request) {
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

func (h *instanceHandlers) Update(w http.ResponseWriter, r *http.Request) {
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

func (h *instanceHandlers) Delete(w http.ResponseWriter, r *http.Request) {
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

func instanceErrorStatus(err error) int {
	if errors.Is(err, instances.ErrPersistEnabled) {
		return http.StatusInternalServerError
	}
	if errors.Is(err, instances.ErrNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}

func (h *instanceHandlers) appendUserLinkQR(resp map[string]any, id, uid, link string) {
	resp["link"] = link
	if png, qErr := qrcode.Encode(link, qrcode.Medium, 256); qErr == nil {
		resp["qrDataUrl"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	if iosLink, iosLabel, ok := h.mgr.UserAltLink(id, uid); ok {
		resp["iosLink"] = iosLink
		resp["iosLinkLabel"] = iosLabel
		if png, qErr := qrcode.Encode(iosLink, qrcode.Medium, 256); qErr == nil {
			resp["iosQrDataUrl"] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}
}

func (h *instanceHandlers) Start(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.SetEnabled(r.Context(), r.PathValue("id"), true); err != nil {
		writeError(w, instanceErrorStatus(err), err.Error(), "START_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *instanceHandlers) Stop(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.SetEnabled(r.Context(), r.PathValue("id"), false); err != nil {
		writeError(w, instanceErrorStatus(err), err.Error(), "STOP_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *instanceHandlers) Restart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.Restart(r.Context(), id); err != nil {
		writeError(w, instanceErrorStatus(err), err.Error(), "RESTART_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *instanceHandlers) ClearLogs(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.ClearLogs(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось очистить журнал", "CLEAR_LOGS_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (h *instanceHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": h.mgr.Logs(id, tail),
	})
}

func (h *instanceHandlers) AddUser(w http.ResponseWriter, r *http.Request) {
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

func (h *instanceHandlers) UpdateUser(w http.ResponseWriter, r *http.Request) {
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

func (h *instanceHandlers) RotateUserKey(w http.ResponseWriter, r *http.Request) {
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
		h.appendUserLinkQR(resp, id, uid, link)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *instanceHandlers) DeleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	if err := h.mgr.DeleteUser(r.Context(), id, uid); err != nil {
		writeError(w, instanceErrorStatus(err), err.Error(), "DEL_USER_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *instanceHandlers) UserLink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	uid := r.PathValue("uid")
	link, err := h.mgr.UserLink(id, uid)
	if err != nil {
		writeError(w, instanceErrorStatus(err), err.Error(), "LINK_FAILED")
		return
	}
	resp := map[string]any{}
	h.appendUserLinkQR(resp, id, uid, link)
	writeJSON(w, http.StatusOK, resp)
}
