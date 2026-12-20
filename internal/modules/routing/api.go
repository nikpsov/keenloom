package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/httpx"
)

type apiHandlers struct {
	mgr *Manager
}

func newAPIHandlers(mgr *Manager) *apiHandlers {
	return &apiHandlers{mgr: mgr}
}

func (h *apiHandlers) State(w http.ResponseWriter, r *http.Request) {
	snap := h.mgr.Snapshot(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  h.mgr.Status(),
		"config":  h.mgr.Store().Get(),
		"presets": BuiltinPresets(),
		"snapshot": map[string]any{
			"devices":    snap.Devices,
			"policies":   snap.Policies,
			"segments":   snap.Segments,
			"interfaces": snap.Interfaces,
		},
	})
}

func (h *apiHandlers) Toggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req, 4096); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		c.Enabled = req.Enabled
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": h.mgr.Status(), "config": cfg})
}

func (h *apiHandlers) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CorePreference *string          `json:"corePreference"`
		Settings       *RoutingSettings `json:"settings"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON настроек", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		if req.CorePreference != nil {
			c.CorePreference = strings.TrimSpace(*req.CorePreference)
		}
		if req.Settings != nil {
			c.Settings = *req.Settings
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": h.mgr.Status(), "config": cfg})
}

func (h *apiHandlers) ParseConnection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if err := decodeJSON(w, r, &req, 512<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	items, err := ParseConnectionSource(req.Source)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "PARSE_FAILED")
		return
	}
	type preview struct {
		Name       string `json:"name"`
		Kind       string `json:"kind"`
		Protocol   string `json:"protocol"`
		Server     string `json:"server"`
		ServerPort int    `json:"serverPort"`
	}
	out := make([]preview, 0, len(items))
	for _, it := range items {
		out = append(out, preview{
			Name:       it.Name,
			Kind:       it.Kind,
			Protocol:   it.Protocol,
			Server:     it.Server,
			ServerPort: it.ServerPort,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *apiHandlers) AddConnection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Detour string `json:"detour"`
	}
	if err := decodeJSON(w, r, &req, 512<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	items, err := ParseConnectionSource(req.Source)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "PARSE_FAILED")
		return
	}
	var created []Connection
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		now := time.Now()
		for i, it := range items {
			name := it.Name
			if i == 0 && strings.TrimSpace(req.Name) != "" {
				name = strings.TrimSpace(req.Name)
			}
			conn := Connection{
				ID:         newID("conn"),
				Name:       name,
				Kind:       it.Kind,
				Protocol:   it.Protocol,
				Server:     it.Server,
				ServerPort: it.ServerPort,
				RawSource:  strings.TrimSpace(req.Source),
				Outbound:   it.Outbound,
				Detour:     strings.TrimSpace(req.Detour),
				CreatedAt:  now,
			}
			c.Connections = append(c.Connections, conn)
			created = append(created, conn)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"created": created, "config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) UpdateConnection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name   *string `json:"name"`
		Source *string `json:"source"`
		Detour *string `json:"detour"`
	}
	if err := decodeJSON(w, r, &req, 512<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		for i := range c.Connections {
			if c.Connections[i].ID != id {
				continue
			}
			if req.Source != nil && strings.TrimSpace(*req.Source) != "" {
				items, err := ParseConnectionSource(*req.Source)
				if err != nil {
					return err
				}
				it := items[0]
				c.Connections[i].Kind = it.Kind
				c.Connections[i].Protocol = it.Protocol
				c.Connections[i].Server = it.Server
				c.Connections[i].ServerPort = it.ServerPort
				c.Connections[i].Outbound = it.Outbound
				c.Connections[i].RawSource = strings.TrimSpace(*req.Source)
			}
			if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
				c.Connections[i].Name = strings.TrimSpace(*req.Name)
			}
			if req.Detour != nil {
				c.Connections[i].Detour = strings.TrimSpace(*req.Detour)
			}
			return nil
		}
		return errors.New("подключение не найдено")
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPDATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) DeleteConnection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ref := "conn:" + id
	if r.URL.Query().Get("dryRun") == "1" {
		cur := h.mgr.Store().Get()
		writeJSON(w, http.StatusOK, map[string]any{"dependencies": findTargetDeps(&cur, ref)})
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		if deps := findTargetDeps(c, ref); len(deps) > 0 && r.URL.Query().Get("force") != "1" {
			return fmt.Errorf("подключение используется в правилах/группах: %s", strings.Join(deps, ", "))
		}
		idx := -1
		for i, it := range c.Connections {
			if it.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("подключение не найдено")
		}
		c.Connections = append(c.Connections[:idx], c.Connections[idx+1:]...)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) AddSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name           string `json:"name"`
		URL            string `json:"url"`
		Mode           string `json:"mode"`
		FilterInclude  string `json:"filterInclude"`
		FilterExclude  string `json:"filterExclude"`
		HWIDEnabled    bool   `json:"hwidEnabled"`
		HWID           string `json:"hwid"`
		UserAgent      string `json:"userAgent"`
		FallbackDirect bool   `json:"fallbackDirect"`
		RefreshHours   int    `json:"refreshHours"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		writeError(w, http.StatusBadRequest, "укажите ссылку на подписку", "BAD_REQUEST")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Подписка VPN"
	}
	sub := Subscription{
		ID:             newID("sub"),
		Name:           name,
		URL:            strings.TrimSpace(req.URL),
		Mode:           req.Mode,
		FilterInclude:  strings.TrimSpace(req.FilterInclude),
		FilterExclude:  strings.TrimSpace(req.FilterExclude),
		HWIDEnabled:    req.HWIDEnabled,
		HWID:           strings.TrimSpace(req.HWID),
		UserAgent:      strings.TrimSpace(req.UserAgent),
		FallbackDirect: req.FallbackDirect,
		RefreshHours:   req.RefreshHours,
		Servers:        []SubServer{},
		CreatedAt:      time.Now(),
	}

	// Сразу скачиваем и разбираем серверы подписки
	fetched, fetchErr := FetchSubscription(r.Context(), h.mgr.outboundHTTPClient(false), sub)
	if fetchErr != nil && h.mgr.isRunning() {
		if f2, err2 := FetchSubscription(r.Context(), h.mgr.outboundHTTPClient(true), sub); err2 == nil {
			fetched, fetchErr = f2, nil
		}
	}
	if fetchErr != nil {
		writeError(w, http.StatusBadGateway, fetchErr.Error(), "SUB_FETCH_FAILED")
		return
	}
	synced, err := SyncSubscriptionServers(nil, fetched.Servers, sub.FilterInclude, sub.FilterExclude)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "SUB_FILTER_FAILED")
		return
	}
	now := time.Now()
	sub.Servers = synced
	sub.UserInfo = fetched.UserInfo
	sub.LastUpdated = &now
	if len(synced) > 0 {
		sub.ActiveServerID = synced[0].ID
	}

	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		c.Subscriptions = append(c.Subscriptions, sub)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscription": sub, "config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) UpdateSubscription(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name           *string `json:"name"`
		URL            *string `json:"url"`
		Mode           *string `json:"mode"`
		FilterInclude  *string `json:"filterInclude"`
		FilterExclude  *string `json:"filterExclude"`
		HWIDEnabled    *bool   `json:"hwidEnabled"`
		HWID           *string `json:"hwid"`
		UserAgent      *string `json:"userAgent"`
		FallbackDirect *bool   `json:"fallbackDirect"`
		RefreshHours   *int    `json:"refreshHours"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		for i := range c.Subscriptions {
			if c.Subscriptions[i].ID != id {
				continue
			}
			s := &c.Subscriptions[i]
			if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
				s.Name = strings.TrimSpace(*req.Name)
			}
			if req.URL != nil && strings.TrimSpace(*req.URL) != "" {
				s.URL = strings.TrimSpace(*req.URL)
			}
			if req.Mode != nil {
				s.Mode = *req.Mode
			}
			if req.FilterInclude != nil {
				s.FilterInclude = strings.TrimSpace(*req.FilterInclude)
			}
			if req.FilterExclude != nil {
				s.FilterExclude = strings.TrimSpace(*req.FilterExclude)
			}
			if req.HWIDEnabled != nil {
				s.HWIDEnabled = *req.HWIDEnabled
			}
			if req.HWID != nil {
				s.HWID = strings.TrimSpace(*req.HWID)
			}
			if req.UserAgent != nil {
				s.UserAgent = strings.TrimSpace(*req.UserAgent)
			}
			if req.FallbackDirect != nil {
				s.FallbackDirect = *req.FallbackDirect
			}
			if req.RefreshHours != nil {
				s.RefreshHours = *req.RefreshHours
			}
			return nil
		}
		return errors.New("подписка не найдена")
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPDATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) DeleteSubscription(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ref := "sub:" + id
	if r.URL.Query().Get("dryRun") == "1" {
		cur := h.mgr.Store().Get()
		writeJSON(w, http.StatusOK, map[string]any{"dependencies": findTargetDeps(&cur, ref)})
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		if deps := findTargetDeps(c, ref); len(deps) > 0 && r.URL.Query().Get("force") != "1" {
			return fmt.Errorf("подписка используется в правилах/группах: %s", strings.Join(deps, ", "))
		}
		idx := -1
		for i, it := range c.Subscriptions {
			if it.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("подписка не найдена")
		}
		c.Subscriptions = append(c.Subscriptions[:idx], c.Subscriptions[idx+1:]...)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) RefreshSubscription(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sub, err := h.mgr.RefreshSubscription(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "SUB_REFRESH_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscription": sub, "config": h.mgr.Store().Get(), "status": h.mgr.Status()})
}

func (h *apiHandlers) SelectSubscriptionServer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ServerID string `json:"serverId"`
	}
	if err := decodeJSON(w, r, &req, 4096); err != nil || strings.TrimSpace(req.ServerID) == "" {
		writeError(w, http.StatusBadRequest, "укажите serverId", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.SelectSubscriptionServer(r.Context(), id, strings.TrimSpace(req.ServerID))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "SELECT_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) AddGroup(w http.ResponseWriter, r *http.Request) {
	var req OutboundGroup
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	if strings.TrimSpace(req.Name) == "" || len(req.Members) == 0 {
		writeError(w, http.StatusBadRequest, "укажите название группы и хотя бы один выход", "BAD_REQUEST")
		return
	}
	req.ID = newID("grp")
	req.Name = strings.TrimSpace(req.Name)
	req.CreatedAt = time.Now()
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		c.Groups = append(c.Groups, req)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"group": req, "config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req OutboundGroup
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		for i := range c.Groups {
			if c.Groups[i].ID != id {
				continue
			}
			if strings.TrimSpace(req.Name) != "" {
				c.Groups[i].Name = strings.TrimSpace(req.Name)
			}
			if req.Mode != "" {
				c.Groups[i].Mode = req.Mode
			}
			if len(req.Members) > 0 {
				c.Groups[i].Members = req.Members
			}
			c.Groups[i].ActiveMember = req.ActiveMember
			c.Groups[i].FallbackDirect = req.FallbackDirect
			return nil
		}
		return errors.New("группа не найдена")
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPDATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ref := "group:" + id
	if r.URL.Query().Get("dryRun") == "1" {
		cur := h.mgr.Store().Get()
		writeJSON(w, http.StatusOK, map[string]any{"dependencies": findTargetDeps(&cur, ref)})
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		if deps := findTargetDeps(c, ref); len(deps) > 0 && r.URL.Query().Get("force") != "1" {
			return fmt.Errorf("группа используется в правилах: %s", strings.Join(deps, ", "))
		}
		idx := -1
		for i, g := range c.Groups {
			if g.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("группа не найдена")
		}
		c.Groups = append(c.Groups[:idx], c.Groups[idx+1:]...)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) AddRule(w http.ResponseWriter, r *http.Request) {
	var req Rule
	if err := decodeJSON(w, r, &req, 256<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос правила", "BAD_REQUEST")
		return
	}
	req.ID = newID("rule")
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "Новое правило"
	} else {
		req.Name = strings.TrimSpace(req.Name)
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		c.Rules = append(c.Rules, req)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rule": req, "config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) UpdateRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req Rule
	if err := decodeJSON(w, r, &req, 256<<10); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос правила", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		for i := range c.Rules {
			if c.Rules[i].ID != id {
				continue
			}
			req.ID = id
			if strings.TrimSpace(req.Name) == "" {
				req.Name = c.Rules[i].Name
			} else {
				req.Name = strings.TrimSpace(req.Name)
			}
			c.Rules[i] = req
			return nil
		}
		return errors.New("правило не найдено")
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "UPDATE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) DeleteRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		idx := -1
		for i, it := range c.Rules {
			if it.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return errors.New("правило не найдено")
		}
		c.Rules = append(c.Rules[:idx], c.Rules[idx+1:]...)
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DELETE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) ReorderRules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(w, r, &req, 32<<10); err != nil || len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "передайте список ids", "BAD_REQUEST")
		return
	}
	cfg, err := h.mgr.ApplyConfig(r.Context(), func(c *Config) error {
		byID := make(map[string]Rule, len(c.Rules))
		for _, it := range c.Rules {
			byID[it.ID] = it
		}
		next := make([]Rule, 0, len(c.Rules))
		seen := make(map[string]bool, len(c.Rules))
		for _, id := range req.IDs {
			if it, ok := byID[id]; ok && !seen[id] {
				seen[id] = true
				next = append(next, it)
			}
		}
		for _, it := range c.Rules {
			if !seen[it.ID] {
				next = append(next, it)
			}
		}
		c.Rules = next
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "REORDER_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "status": h.mgr.Status()})
}

func (h *apiHandlers) RefreshLists(w http.ResponseWriter, r *http.Request) {
	updated, errs := h.mgr.RefreshLists(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": updated,
		"errors":  errs,
		"status":  h.mgr.Status(),
	})
}

func (h *apiHandlers) GeoTags(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"geosite": h.mgr.GeoIndex("geosite"),
		"geoip":   h.mgr.GeoIndex("geoip"),
	})
}

func (h *apiHandlers) RefreshGeo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string   `json:"kind"` // "geosite" | "geoip" | "both"
		Tags []string `json:"tags"`
	}
	_ = decodeJSON(w, r, &req, 32<<10)
	kinds := []string{"geosite", "geoip"}
	if req.Kind == "geosite" || req.Kind == "geoip" {
		kinds = []string{req.Kind}
	}
	res := map[string]any{}
	var errs []string
	for _, k := range kinds {
		tags, sliced, err := h.mgr.RefreshGeoData(r.Context(), k, req.Tags)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", k, err))
			continue
		}
		res[k] = map[string]any{"tagCount": len(tags), "sliced": sliced}
	}
	if len(errs) == len(kinds) {
		writeError(w, http.StatusBadGateway, strings.Join(errs, "; "), "GEO_REFRESH_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result":  res,
		"errors":  errs,
		"geosite": h.mgr.GeoIndex("geosite"),
		"geoip":   h.mgr.GeoIndex("geoip"),
		"status":  h.mgr.Status(),
	})
}

func (h *apiHandlers) UploadGeo(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "geosite" && kind != "geoip" {
		writeError(w, http.StatusBadRequest, "укажите ?kind=geosite или ?kind=geoip", "BAD_REQUEST")
		return
	}
	const maxGeoUpload = 64 << 20
	filePart, err := httpx.ReadMultipartFilePart(w, r, "file", maxGeoUpload)
	if err != nil {
		writeError(w, http.StatusBadRequest, "ожидается multipart поле file (.dat)", "BAD_UPLOAD")
		return
	}
	defer filePart.Close()

	tmpDir := filepath.Dir(h.mgr.listCache.dir)
	_ = os.MkdirAll(tmpDir, 0o700)
	tmpFile, err := os.CreateTemp(tmpDir, ".upload-"+kind+"-*.dat")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "UPLOAD_IO_ERROR")
		return
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	_, copyErr := io.Copy(tmpFile, io.LimitReader(filePart, maxGeoUpload+1))
	_ = tmpFile.Close()
	if copyErr != nil {
		writeError(w, http.StatusBadRequest, copyErr.Error(), "UPLOAD_IO_ERROR")
		return
	}

	tags, sliced, err := h.mgr.ProcessGeoDatFile(r.Context(), kind, tmpPath, nil)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "GEO_PARSE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":     kind,
		"tagCount": len(tags),
		"sliced":   sliced,
		"tags":     tags,
		"status":   h.mgr.Status(),
	})
}

func (h *apiHandlers) ProbeDelay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag string `json:"tag"`
	}
	if err := decodeJSON(w, r, &req, 4096); err != nil || strings.TrimSpace(req.Tag) == "" {
		writeError(w, http.StatusBadRequest, "укажите tag", "BAD_REQUEST")
		return
	}
	delay, err := h.mgr.ProbeTargetDelay(r.Context(), strings.TrimSpace(req.Tag))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "PROBE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"delayMs": delay})
}

func (h *apiHandlers) Diagnose(w http.ResponseWriter, r *http.Request) {
	var req DiagnoseRequest
	if err := decodeJSON(w, r, &req, 8192); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный запрос диагностики", "BAD_REQUEST")
		return
	}
	res, err := h.mgr.DiagnoseHost(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "DIAGNOSE_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *apiHandlers) LiveConnections(w http.ResponseWriter, r *http.Request) {
	conns, err := h.mgr.ActiveConnections(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "LIVE_CONNS_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": conns})
}

func (h *apiHandlers) Logs(w http.ResponseWriter, r *http.Request) {
	lines := 200
	if raw := r.URL.Query().Get("lines"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 2000 {
			lines = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": h.mgr.TailLogs(lines)})
}

func (h *apiHandlers) ClearLogs(w http.ResponseWriter, _ *http.Request) {
	if err := h.mgr.ClearLogs(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "CLEAR_LOGS_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func findTargetDeps(c *Config, targetRef string) []string {
	var deps []string
	for _, r := range c.Rules {
		if r.Target == targetRef {
			deps = append(deps, "правило «"+r.Name+"»")
		}
	}
	for _, g := range c.Groups {
		for _, m := range g.Members {
			if m == targetRef {
				deps = append(deps, "группа «"+g.Name+"»")
				break
			}
		}
	}
	return deps
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return errors.New("пустое тело запроса")
	}
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg, errCode string) {
	writeJSON(w, code, map[string]any{"error": msg, "code": errCode})
}
