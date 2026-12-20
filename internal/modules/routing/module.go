package routing

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/cores"
)

var moduleArtifacts = []string{CoreFull, CoreLite}

type Module struct {
	mu   sync.RWMutex
	pctx components.PlatformContext
	mgr  *Manager
	apiH *apiHandlers
}

func NewModule() *Module {
	return &Module{}
}

func (m *Module) Descriptor() components.Descriptor {
	return components.Descriptor{
		ID:          ModuleID,
		Name:        "Маршрутизация",
		Description: "Умная маршрутизация трафика для всех устройств, отдельных устройств и политик Keenetic: пресеты сервисов, домены, IP-списки, VPN-подписки и выходы Keenloom.",
		Category:    components.CategoryRouting,
		Status:      "beta",
		Badge:       "sing-box-lx",
		ArtifactIDs: append([]string(nil), moduleArtifacts...),
		Nav: &components.NavItem{
			Group:         components.CategoryRouting,
			Order:         10,
			Label:         "Маршрутизация",
			Href:          "/routing",
			Icon:          "route",
			MatchPrefixes: []string{"/routing"},
		},
	}
}

func (m *Module) Init(_ context.Context, p components.PlatformContext) error {
	modDir := p.Paths.ModuleDir(ModuleID)
	listDir := filepath.Join(modDir, "lists")
	for _, d := range []string{modDir, listDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	store, err := NewStore(filepath.Join(modDir, "config.json"))
	if err != nil {
		return fmt.Errorf("init routing store: %w", err)
	}
	mgr := NewManager(p, store, listDir)

	m.mu.Lock()
	m.pctx = p
	m.mgr = mgr
	m.apiH = newAPIHandlers(mgr)
	m.mu.Unlock()
	return nil
}

func (m *Module) Start(ctx context.Context) error {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return nil
	}
	return mgr.Start(ctx)
}

func (m *Module) Stop(ctx context.Context) error {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return nil
	}
	return mgr.Stop(ctx)
}

func (m *Module) PurgeData(ctx context.Context) error {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr != nil {
		mgr.PurgeAll(ctx)
	}
	m.mu.Lock()
	m.mgr = nil
	m.apiH = nil
	m.mu.Unlock()
	return nil
}

func (m *Module) Summary() components.RuntimeSummary {
	m.mu.RLock()
	cm := m.pctx.Cores
	m.mu.RUnlock()
	var status []cores.CoreStatus
	if cm != nil {
		status = cm.ListStatusFor(moduleArtifacts)
	}
	return m.SummaryWithCores(status)
}

func (m *Module) SummaryWithCores(status []cores.CoreStatus) components.RuntimeSummary {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return components.RuntimeSummary{Health: "idle"}
	}
	sum := mgr.Summary()
	for _, c := range status {
		if c.UpdateAvailable {
			sum.UpdateCount++
		}
	}
	return sum
}

func (m *Module) RunningProcesses() []components.ProcessRef {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return nil
	}
	return mgr.RunningProcesses()
}

// CheckCoreRemoval не даёт удалить единственное установленное ядро sing-box, пока маршрутизация включена.
func (m *Module) CheckCoreRemoval(p components.PlatformContext, engine, _ string) error {
	if engine != CoreFull && engine != CoreLite {
		return nil
	}
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil || !mgr.Store().Get().Enabled {
		return nil
	}
	other := CoreLite
	if engine == CoreLite {
		other = CoreFull
	}
	if p.Cores != nil && p.Cores.HasBinary(other, "sing-box") {
		return nil
	}
	return fmt.Errorf("сначала отключите маршрутизацию или установите альтернативное ядро %s", other)
}

func (m *Module) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.State(w, r) })
	})
	mux.HandleFunc("POST /toggle", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Toggle(w, r) })
	})
	mux.HandleFunc("PATCH /settings", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateSettings(w, r) })
	})
	mux.HandleFunc("POST /connections/parse", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ParseConnection(w, r) })
	})
	mux.HandleFunc("POST /connections", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.AddConnection(w, r) })
	})
	mux.HandleFunc("PATCH /connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateConnection(w, r) })
	})
	mux.HandleFunc("DELETE /connections/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteConnection(w, r) })
	})
	mux.HandleFunc("POST /subscriptions", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.AddSubscription(w, r) })
	})
	mux.HandleFunc("PATCH /subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateSubscription(w, r) })
	})
	mux.HandleFunc("DELETE /subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteSubscription(w, r) })
	})
	mux.HandleFunc("POST /subscriptions/{id}/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.RefreshSubscription(w, r) })
	})
	mux.HandleFunc("POST /subscriptions/{id}/select", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.SelectSubscriptionServer(w, r) })
	})
	mux.HandleFunc("POST /groups", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.AddGroup(w, r) })
	})
	mux.HandleFunc("PATCH /groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateGroup(w, r) })
	})
	mux.HandleFunc("DELETE /groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteGroup(w, r) })
	})
	mux.HandleFunc("POST /rules", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.AddRule(w, r) })
	})
	mux.HandleFunc("PATCH /rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateRule(w, r) })
	})
	mux.HandleFunc("DELETE /rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteRule(w, r) })
	})
	mux.HandleFunc("POST /rules/reorder", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ReorderRules(w, r) })
	})
	mux.HandleFunc("POST /lists/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.RefreshLists(w, r) })
	})
	mux.HandleFunc("GET /geodata/tags", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.GeoTags(w, r) })
	})
	mux.HandleFunc("POST /geodata/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.RefreshGeo(w, r) })
	})
	mux.HandleFunc("POST /geodata/upload", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UploadGeo(w, r) })
	})
	mux.HandleFunc("POST /probe", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ProbeDelay(w, r) })
	})
	mux.HandleFunc("POST /diagnose", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Diagnose(w, r) })
	})
	mux.HandleFunc("GET /connections/live", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.LiveConnections(w, r) })
	})
	mux.HandleFunc("GET /requests", func(w http.ResponseWriter, r *http.Request) { m.withAPI(w, func(h *apiHandlers) { h.Requests(w, r) }) })
	mux.HandleFunc("GET /logs", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Logs(w, r) })
	})
	mux.HandleFunc("DELETE /logs", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ClearLogs(w, r) })
	})
}

func (m *Module) withAPI(w http.ResponseWriter, fn func(*apiHandlers)) {
	m.mu.RLock()
	h := m.apiH
	m.mu.RUnlock()
	if h == nil {
		writeError(w, http.StatusServiceUnavailable, "модуль маршрутизации не инициализирован", "MODULE_UNAVAILABLE")
		return
	}
	fn(h)
}
