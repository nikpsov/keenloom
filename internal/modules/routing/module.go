// Package routing manages the optional routing component. Installing the core
// does not start a proxy or modify the router's DNS or firewall.
package routing

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/cores"
)

const ModuleID = "routing"
const CoreID = "sing-box-lx"
const bundledCore = "/opt/lib/keenloom/bundled/sing-box-lx"

func hasBundle() bool {
	info, err := os.Stat(bundledCore)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

type Module struct {
	router
	mu         sync.Mutex
	pending    *staged
	expiry     *time.Timer
	generation uint64
	path       string
	manager    atomic.Pointer[cores.Manager]
}

func NewModule() *Module { return &Module{} }

func (*Module) Descriptor() components.Descriptor {
	artifacts := []string{CoreID}
	if hasBundle() {
		artifacts = nil
	}
	return components.Descriptor{
		ID: ModuleID, Name: "Маршрутизация", Category: components.CategoryRouting, Status: "experimental",
		Description: "Направляйте сайты через VPN на выбранном устройстве домашней сети.",
		ArtifactIDs: artifacts,
		Nav:         &components.NavItem{Group: components.CategoryRouting, Order: 10, Label: "Правила и VPN", Href: "/routing", Icon: "network", MatchPrefixes: []string{"/routing"}},
	}
}

func (m *Module) Init(_ context.Context, p components.PlatformContext) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.path = filepath.Join(p.Paths.DataDir, "routing-draft.json")
	m.dir = filepath.Join(p.Paths.RunDir, "routing")
	m.manager.Store(p.Cores)
	return nil
}

func (m *Module) Stop(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidateLocked()
	m.enabled = false
	return m.shutdown()
}
func (m *Module) invalidateLocked() {
	m.generation++
	m.pending = nil
	if m.expiry != nil {
		m.expiry.Stop()
		m.expiry = nil
	}
}
func (m *Module) RunningProcesses() []components.ProcessRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active.running() {
		return nil
	}
	return []components.ProcessRef{{PID: m.active.cmd.Process.Pid, Component: ModuleID, Name: CoreID, Role: "client"}}
}
func (m *Module) Summary() components.RuntimeSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active.running() {
		return components.RuntimeSummary{Health: "ok", ActiveCount: 1, TotalCount: 1}
	}
	if m.warning != "" {
		return components.RuntimeSummary{Health: "error"}
	}
	return components.RuntimeSummary{Health: "idle"}
}

func (m *Module) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /lists/preview", m.prepareList)
	mux.HandleFunc("POST /lists/confirm", m.confirm)
	mux.HandleFunc("POST /import/preview", m.prepare)
	mux.HandleFunc("POST /import/confirm", m.confirm)
	mux.HandleFunc("GET /draft", m.draft)
	mux.HandleFunc("PUT /draft", m.draft)
	mux.HandleFunc("POST /preview", m.preview)
	mux.HandleFunc("GET /runtime", m.runtime)
	mux.HandleFunc("POST /runtime", m.runtime)
}
