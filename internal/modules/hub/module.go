package hub

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/nikpsov/keenloom/internal/components"
)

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
		ID:              ModuleID,
		Name:            "Хаб",
		Description:     "Объединение подсетей нескольких роутеров Keenetic и удалённое администрирование поверх нативного WireGuard KeeneticOS (напрямую или через туннель VK TURN).",
		Category:        components.CategoryRouting,
		Status:          "beta",
		Badge:           "WireGuard",
		RequiresOSMajor: 5,
		Nav: &components.NavItem{
			Group:         components.CategoryRouting,
			Order:         20,
			Label:         "Хаб",
			Href:          "/hub",
			Icon:          "network",
			MatchPrefixes: []string{"/hub"},
		},
	}
}

func (m *Module) Init(_ context.Context, p components.PlatformContext) error {
	modDir := p.Paths.ModuleDir(ModuleID)
	stateDir := filepath.Join(modDir, "state")
	for _, d := range []string{modDir, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	store, err := NewStore(filepath.Join(modDir, "config.json"))
	if err != nil {
		return fmt.Errorf("init hub store: %w", err)
	}
	mgr := NewManager(p, store, stateDir)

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
		if err := mgr.PurgeAll(ctx); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.mgr = nil
	m.apiH = nil
	m.mu.Unlock()
	return nil
}

func (m *Module) Summary() components.RuntimeSummary {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return components.RuntimeSummary{Health: "idle"}
	}
	return mgr.Summary()
}

func (m *Module) RunningProcesses() []components.ProcessRef {
	// Хаб работает поверх нативного ядерного WireGuard KeeneticOS и не запускает сторонних бинарников.
	return nil
}

func (m *Module) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Status(w, r) })
	})
	mux.HandleFunc("GET /logs", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Logs(w, r) })
	})
	mux.HandleFunc("GET /suggest", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Suggest(w, r) })
	})
	mux.HandleFunc("GET /exits", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Exits(w, r) })
	})
	mux.HandleFunc("POST /hub", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.CreateHub(w, r) })
	})
	mux.HandleFunc("PATCH /hub", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateHub(w, r) })
	})
	mux.HandleFunc("DELETE /hub", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteHub(w, r) })
	})
	mux.HandleFunc("POST /hub/transport/apply", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ApplyPendingTransport(w, r) })
	})
	mux.HandleFunc("POST /hub/transport/cancel", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.CancelPendingTransport(w, r) })
	})
	mux.HandleFunc("POST /hub/nodes", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.AddNode(w, r) })
	})
	mux.HandleFunc("PATCH /hub/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateNode(w, r) })
	})
	mux.HandleFunc("POST /hub/nodes/{id}/approve-subnets", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ApproveNodeSubnets(w, r) })
	})
	mux.HandleFunc("DELETE /hub/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DeleteNode(w, r) })
	})
	mux.HandleFunc("GET /hub/nodes/{id}/invite", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.NodeInvite(w, r) })
	})
	mux.HandleFunc("GET /hub/nodes/{id}/wg-config", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.NodeWGConfig(w, r) })
	})
	mux.HandleFunc("POST /hub/nodes/{id}/rotate-key", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.RotateNodeKey(w, r) })
	})
	mux.HandleFunc("/nodes/{id}/proxy/{target}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ProxyNode(w, r) })
	})
	mux.HandleFunc("/nodes/{id}/proxy/{target}/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ProxyNode(w, r) })
	})
	mux.HandleFunc("POST /invite/decode", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DecodeInvite(w, r) })
	})
	mux.HandleFunc("POST /spoke/connect", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ConnectSpoke(w, r) })
	})
	mux.HandleFunc("PATCH /spoke", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.UpdateSpoke(w, r) })
	})
	mux.HandleFunc("POST /spoke/toggle", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.ToggleSpoke(w, r) })
	})
	mux.HandleFunc("DELETE /spoke", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.DisconnectSpoke(w, r) })
	})
	mux.HandleFunc("POST /spoke/checkin", func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.TriggerSpokeCheckin(w, r) })
	})
}

func (m *Module) MountPublicAPI(mux *http.ServeMux, isAdmin func(*http.Request) bool) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		m.withAPI(w, func(h *apiHandlers) { h.Portal(w, r, isAdmin) })
	}
	mux.HandleFunc("GET /data", handler)
	mux.HandleFunc("GET /", handler)
}

func (m *Module) withAPI(w http.ResponseWriter, fn func(*apiHandlers)) {
	m.mu.RLock()
	h := m.apiH
	m.mu.RUnlock()
	if h == nil {
		writeError(w, http.StatusServiceUnavailable, "модуль hub не инициализирован", "MODULE_UNAVAILABLE")
		return
	}
	fn(h)
}
