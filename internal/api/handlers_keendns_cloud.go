package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/keendnscloud"
	"github.com/nikpsov/keenloom/internal/ndms"
)

type keenDNSCloudResponse struct {
	Mode        string                   `json:"mode"`
	Enabled     bool                     `json:"enabled"`
	Target      string                   `json:"target"`
	Supported   bool                     `json:"supported"`
	Prereqs     keendnscloud.Prereqs     `json:"prereqs"`
	Status      keendnscloud.Status      `json:"status"`
	Connections []updateConnectionOption `json:"connections"`
}

func (h *SystemHandlers) GetKeenDNSCloud(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.keenDNSCloudData(r.Context()))
}

func (h *SystemHandlers) PutKeenDNSCloud(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode    string `json:"mode"`
		Enabled bool   `json:"enabled"`
		Target  string `json:"target"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON запроса", "BAD_REQUEST")
		return
	}
	req.Target = strings.TrimSpace(req.Target)
	mode := keendnscloud.Config{Mode: req.Mode, Enabled: req.Enabled}.EffectiveMode()
	if mode != keendnscloud.ModeOff && req.Target == "" {
		writeError(w, http.StatusBadRequest, keendnscloud.ErrNoTarget.Error(), "NO_TARGET")
		return
	}

	updated, err := h.settings.Update(func(s *config.Settings) {
		s.KeenDNSCloudMode = mode
		s.KeenDNSCloudEnabled = mode != keendnscloud.ModeOff
		s.KeenDNSCloudTarget = req.Target
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "VALIDATION_ERROR")
		return
	}

	var applyErr error
	if h.keenDNSCloud != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		applyErr = h.keenDNSCloud.Apply(ctx, keendnscloud.Config{
			Mode:    updated.EffectiveKeenDNSCloudMode(),
			Enabled: updated.KeenDNSCloudEnabled,
			Target:  updated.KeenDNSCloudTarget,
		})
		cancel()
	}

	h.sse.Publish("settings.updated", updated)
	h.sse.Publish("keendns-cloud.updated", h.keenDNSCloudData(r.Context()))

	if applyErr != nil {
		writeError(w, http.StatusInternalServerError, applyErr.Error(), "APPLY_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, h.keenDNSCloudData(r.Context()))
}

func (h *SystemHandlers) keenDNSCloudData(ctx context.Context) keenDNSCloudResponse {
	st := h.settings.Get()
	mode := st.EffectiveKeenDNSCloudMode()
	var status keendnscloud.Status
	if h.keenDNSCloud != nil {
		status = h.keenDNSCloud.Status()
	}
	supported := runtime.GOOS == "linux"
	if supported && h.ndmsClient != nil {
		sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		supported = h.ndmsClient.SupportsKeenDNS(sctx)
		cancel()
	}
	return keenDNSCloudResponse{
		Mode:        mode,
		Enabled:     mode != keendnscloud.ModeOff,
		Target:      st.KeenDNSCloudTarget,
		Supported:   supported,
		Prereqs:     keendnscloud.CheckPrereqs(),
		Status:      status,
		Connections: h.listKeenDNSCloudConnections(ctx),
	}
}

func (h *SystemHandlers) listKeenDNSCloudConnections(ctx context.Context) []updateConnectionOption {
	options := make([]updateConnectionOption, 0)
	if runtime.GOOS != "linux" {
		return options
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return options
	}
	up := make(map[string]bool, len(ifaces))
	for _, iface := range ifaces {
		up[iface.Name] = iface.Flags&net.FlagUp != 0
	}

	managed := make(map[string]bool)
	if h.exits != nil {
		exits := h.exits.List()
		sort.SliceStable(exits, func(i, j int) bool { return exits[i].Name < exits[j].Name })
		for _, exit := range exits {
			managed[exit.KernelIface] = true
			options = append(options, updateConnectionOption{
				Group:     "Keenloom",
				ID:        "exit:" + exit.InstanceID,
				Label:     clientConnectionLabel(exit.Name, exit.KernelIface),
				Available: exit.State == "up" && up[exit.KernelIface],
			})
		}
	}

	var labels map[string]string
	if h.opkgTun != nil {
		tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		labels = h.opkgTun.UpdateConnectionLabels(tctx)
	}
	var others []updateConnectionOption
	sortUpdateInterfaces(ifaces, labels)
	for _, iface := range ifaces {
		lbl := labels[iface.Name]
		if managed[iface.Name] || !isUpdateConnection(iface, lbl) {
			continue
		}
		// Исключаем серверные интерфейсы VK TURN — через них нельзя направить исходящий трафик роутера.
		if strings.HasPrefix(lbl, ndms.DescTunServer+" // ") {
			continue
		}
		label := iface.Name
		if lbl != "" && lbl != iface.Name {
			label = lbl + " (" + iface.Name + ")"
		}
		item := updateConnectionOption{
			ID:        "iface:" + iface.Name,
			Label:     label,
			Available: true,
			Group:     "Keenloom",
		}
		if ndms.IsOwnedDescription(lbl) {
			options = append(options, item)
		} else {
			item.Group = "Другие подключения"
			others = append(others, item)
		}
	}
	return append(options, others...)
}
