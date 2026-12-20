// Package routing manages the optional routing component. Installing the core
// does not start a proxy or modify the router's DNS or firewall.
package routing

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/cores"
)

const ModuleID = "routing"
const CoreID = "sing-box-lx"

type Module struct {
	mu         sync.Mutex
	pending    *staged
	expiry     *time.Timer
	generation uint64
	path       string
	manager    atomic.Pointer[cores.Manager]
}

func NewModule() *Module { return &Module{} }

func (*Module) Descriptor() components.Descriptor {
	return components.Descriptor{
		ID: ModuleID, Name: "Маршрутизация", Category: components.CategoryRouting, Status: "experimental",
		Description: "Проверьте установку ядра и попробуйте настройку правил без изменения сети.",
		ArtifactIDs: []string{CoreID},
		Nav:         &components.NavItem{Group: components.CategoryRouting, Order: 10, Label: "Правила и VPN", Href: "/routing", Icon: "network", MatchPrefixes: []string{"/routing"}},
	}
}

func (m *Module) Init(_ context.Context, p components.PlatformContext) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.path = filepath.Join(p.Paths.DataDir, "routing-draft.json")
	m.manager.Store(p.Cores)
	return nil
}

func (*Module) Start(context.Context) error { return nil }
func (m *Module) Stop(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidateLocked()
	return nil
}
func (m *Module) invalidateLocked() {
	m.generation++
	m.pending = nil
	if m.expiry != nil {
		m.expiry.Stop()
		m.expiry = nil
	}
}
func (*Module) RunningProcesses() []components.ProcessRef { return nil }
func (*Module) Summary() components.RuntimeSummary        { return components.RuntimeSummary{Health: "idle"} }

func (m *Module) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /lists/preview", m.prepareList)
	mux.HandleFunc("POST /lists/confirm", m.confirm)
	mux.HandleFunc("POST /import/preview", m.prepare)
	mux.HandleFunc("POST /import/confirm", m.confirm)
	mux.HandleFunc("GET /draft", m.draft)
	mux.HandleFunc("PUT /draft", m.draft)
	mux.HandleFunc("POST /preview", m.preview)
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		manager := m.manager.Load()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Core        string `json:"core"`
			Installed   bool   `json:"installed"`
			PreviewOnly bool   `json:"previewOnly"`
		}{CoreID, manager != nil && manager.HasBinary(CoreID, CoreID), true})
	})
}
