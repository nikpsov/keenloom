package hub

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/nikpsov/keenloom/internal/httpx"
)

type apiHandlers struct {
	mgr            *Manager
	proxyTransport *http.Transport
}

func newAPIHandlers(mgr *Manager) *apiHandlers {
	return &apiHandlers{
		mgr: mgr,
		proxyTransport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   8 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ResponseHeaderTimeout: 15 * time.Second,
			MaxIdleConns:          16,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       60 * time.Second,
		},
	}
}

func (h *apiHandlers) Status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	tail := 200
	if q := r.URL.Query().Get("tail"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n <= 2000 {
			tail = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": h.mgr.Logs(tail)})
}

func (h *apiHandlers) Suggest(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.Suggest(r.Context()))
}

func (h *apiHandlers) Exits(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.AvailableExits(r.Context()))
}

func (h *apiHandlers) CreateHub(w http.ResponseWriter, r *http.Request) {
	var req CreateHubRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	if err := h.mgr.CreateHub(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "CREATE_HUB_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) UpdateHub(w http.ResponseWriter, r *http.Request) {
	var req UpdateHubRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	if err := h.mgr.UpdateHub(r.Context(), req); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNotConfigured) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "UPDATE_HUB_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) DeleteHub(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.DeleteHub(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "DELETE_HUB_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *apiHandlers) ApplyPendingTransport(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.ApplyPendingTransport(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_TRANSPORT_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) CancelPendingTransport(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.CancelPendingTransport(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "CANCEL_TRANSPORT_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) AddNode(w http.ResponseWriter, r *http.Request) {
	var req AddNodeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	node, invite, err := h.mgr.AddNode(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "ADD_NODE_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"node": NodeRuntimeView{
			Services:          node.Services,
			ID:                node.ID,
			Name:              node.Name,
			Kind:              node.EffectiveKind(),
			ClientScope:       node.ClientScope,
			ClientDNS:         node.ClientDNS,
			HasPrivateKey:     node.WGPrivateKey != "",
			Enabled:           node.Enabled,
			Transport:         node.Transport,
			TunnelIP:          node.TunnelIP,
			Profile:           node.Profile,
			AllowSpokeToSpoke: node.AllowSpokeToSpoke,
			ApprovedSubnets:   node.ApprovedSubnets,
		},
		"invite": invite,
	})
}

func (h *apiHandlers) UpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req UpdateNodeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	node, err := h.mgr.UpdateNode(r.Context(), id, req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) || errors.Is(err, ErrNotConfigured) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "UPDATE_NODE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                node.ID,
		"name":              node.Name,
		"enabled":           node.Enabled,
		"profile":           node.Profile,
		"allowSpokeToSpoke": node.AllowSpokeToSpoke,
		"approvedSubnets":   node.ApprovedSubnets,
		"pendingSubnets":    node.PendingSubnets,
		"virtualSubnet":     node.VirtualSubnet,
		"services":          node.Services,
	})
}

func (h *apiHandlers) ApproveNodeSubnets(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Approve bool `json:"approve"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	node, err := h.mgr.ApproveNodeSubnets(r.Context(), id, req.Approve)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "APPROVE_SUBNETS_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approvedSubnets": node.ApprovedSubnets,
		"pendingSubnets":  node.PendingSubnets,
	})
}

func (h *apiHandlers) DeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.mgr.DeleteNode(r.Context(), id); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "DELETE_NODE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *apiHandlers) NodeInvite(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	invite, err := h.mgr.NodeInvite(id)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "NODE_INVITE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invite": invite})
}

func (h *apiHandlers) NodeWGConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := h.mgr.BuildNodeWGConfig(id)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) || errors.Is(err, ErrNotConfigured) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "NODE_WG_CONFIG_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *apiHandlers) RotateNodeKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	node, err := h.mgr.RotateNodeKey(r.Context(), id)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNodeNotFound) || errors.Is(err, ErrNotConfigured) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "ROTATE_NODE_KEY_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":            node.ID,
		"hasPrivateKey": node.WGPrivateKey != "",
	})
}

func (h *apiHandlers) DecodeInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Invite string `json:"invite"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	res, err := h.mgr.DecodeInviteWithCheck(r.Context(), req.Invite)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "INVALID_INVITE")
		return
	}
	// Не возвращаем секретные поля (nodeToken / wgPrivateKey) лишний раз в предпросмотр, кроме базовых метаданных.
	safe := *res.Invite
	safe.NodeToken = ""
	safe.WGPrivateKey = ""
	res.Invite = &safe
	writeJSON(w, http.StatusOK, res)
}

func (h *apiHandlers) ConnectSpoke(w http.ResponseWriter, r *http.Request) {
	var req ConnectSpokeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	if err := h.mgr.ConnectSpoke(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "CONNECT_SPOKE_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) UpdateSpoke(w http.ResponseWriter, r *http.Request) {
	var req UpdateSpokeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	if err := h.mgr.UpdateSpoke(r.Context(), req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPDATE_SPOKE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) ToggleSpoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_REQUEST")
		return
	}
	if err := h.mgr.ToggleSpoke(r.Context(), req.Enabled); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "TOGGLE_SPOKE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func (h *apiHandlers) DisconnectSpoke(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.DisconnectSpoke(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "DISCONNECT_SPOKE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *apiHandlers) TriggerSpokeCheckin(w http.ResponseWriter, r *http.Request) {
	if err := h.mgr.TriggerSpokeCheckin(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "CHECKIN_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.mgr.GetStatus(r.Context()))
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return errors.New("некорректный JSON в теле запроса")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	httpx.WriteJSON(w, status, v)
}

func writeError(w http.ResponseWriter, status int, msg, code string) {
	httpx.WriteError(w, status, msg, code)
}
