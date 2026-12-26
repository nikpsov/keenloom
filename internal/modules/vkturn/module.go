package vkturn

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/engines/qwdtt"
	"github.com/nikpsov/keenloom/internal/instances"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

const ModuleID = "vk-turn"

var moduleArtifacts = []string{"mrtt", "qwdtt"}

type Module struct {
	mu      sync.RWMutex
	pctx    components.PlatformContext
	vault   *accounts.Vault
	broker  *turnbroker.Broker
	instMgr *instances.Manager
	accH    *accountHandlers
	instH   *instanceHandlers
	coreH   *coreHandlers
}

func NewModule() *Module {
	return &Module{}
}

func (m *Module) Descriptor() components.Descriptor {
	return components.Descriptor{
		ID:              ModuleID,
		Name:            "VK TURN",
		Description:     "Туннелирование поверх VK Calls, VK Teams и MAX: клиенты и серверы MRTT / qWDTT, хранилище аккаунтов и независимые ядра.",
		Category:        components.CategoryTunnels,
		Status:          "stable",
		Badge:           "MRTT + qWDTT",
		RequiresOSMajor: 5,
		ArtifactIDs:     append([]string(nil), moduleArtifacts...),
		Nav: &components.NavItem{
			Group:         components.CategoryTunnels,
			Order:         10,
			Label:         "VK TURN",
			Href:          "/vk-turn",
			Icon:          "layers",
			MatchPrefixes: []string{"/vk-turn"},
		},
	}
}

func (m *Module) Init(_ context.Context, p components.PlatformContext) error {
	modDir := p.Paths.ModuleDir(ModuleID)
	accountsDir := filepath.Join(modDir, "accounts")
	vaultKey := filepath.Join(modDir, "vault.key")
	instFile := filepath.Join(modDir, "instances.json")
	stateDir := filepath.Join(modDir, "state")

	for _, d := range []string{modDir, accountsDir, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}

	vault, err := accounts.NewVault(accountsDir, vaultKey)
	if err != nil {
		return fmt.Errorf("init account vault: %w", err)
	}
	broker := turnbroker.NewBroker(vault, nil, nil)
	engineReg := engines.NewRegistry(mrtt.NewAdapter(), qwdtt.NewAdapter())

	instStore, err := instances.NewStore(instFile)
	if err != nil {
		return fmt.Errorf("init instances store: %w", err)
	}
	instMgr := instances.NewManager(p.Paths, instStore, engineReg, p.Cores, p.OpkgTun, vault, broker, p.Exits, p.PublishEvent)
	instMgr.SetStateDir(stateDir)
	instMgr.SetFirewall(p.Firewall)
	instMgr.SetWANBind(p.WANBind)

	m.mu.Lock()
	m.pctx = p
	m.vault = vault
	m.broker = broker
	m.instMgr = instMgr
	m.accH = newAccountHandlers(vault, broker, p.PublishEvent)
	m.instH = newInstanceHandlers(instMgr)
	m.coreH = newCoreHandlers(p.Cores, p.Settings, p.PublishEvent)
	m.mu.Unlock()
	return nil
}

func (m *Module) Start(ctx context.Context) error {
	m.mu.RLock()
	instMgr := m.instMgr
	m.mu.RUnlock()
	if instMgr == nil {
		return nil
	}
	instMgr.SetDownIdleClientInterfaces(ctx)
	instMgr.StartAutoFailover(ctx)
	for _, it := range instMgr.Store().List() {
		if it.Enabled && it.EffectiveActivationMode() == engines.ActivationAlways {
			if err := instMgr.Start(ctx, it.ID); err != nil {
				log.Printf("[vk-turn] autostart %s: %v", it.ID, err)
			}
		}
	}
	return nil
}

func (m *Module) Stop(ctx context.Context) error {
	m.mu.RLock()
	instMgr := m.instMgr
	m.mu.RUnlock()
	if instMgr != nil {
		instMgr.Shutdown(ctx)
	}
	return nil
}

func (m *Module) PurgeData(ctx context.Context) error {
	m.mu.RLock()
	instMgr := m.instMgr
	m.mu.RUnlock()
	if instMgr != nil {
		if err := instMgr.PurgeAll(ctx); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.vault = nil
	m.broker = nil
	m.instMgr = nil
	m.accH = nil
	m.instH = nil
	m.coreH = nil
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
	instMgr := m.instMgr
	vault := m.vault
	coresMgr := m.pctx.Cores
	m.mu.RUnlock()

	var clients, servers, active, errCount, accCount, coreUpdates int
	if instMgr != nil {
		for _, v := range instMgr.ListRuntime() {
			if v.Role == engines.RoleServer {
				servers++
			} else {
				clients++
			}
			switch v.Runtime.State {
			case "up":
				active++
			case "error":
				errCount++
			}
		}
	}
	if vault != nil {
		accCount = len(vault.List())
	}
	for _, c := range status {
		if c.UpdateAvailable {
			coreUpdates++
		}
	}

	total := clients + servers
	health := "idle"
	if errCount > 0 {
		health = "error"
	} else if active > 0 {
		health = "ok"
	}

	badge := ""
	if total > 0 {
		badge = strconv.Itoa(total)
	}

	arch := ""
	if coresMgr != nil {
		arch = coresMgr.Arch()
	}

	return components.RuntimeSummary{
		BadgeText:   badge,
		UpdateCount: coreUpdates,
		ActiveCount: active,
		TotalCount:  total,
		Health:      health,
		Counts: map[string]int{
			"clients":        clients,
			"servers":        servers,
			"accounts":       accCount,
			"coreUpdates":    coreUpdates,
			"defaultWorkers": engines.DefaultWorkers(arch),
		},
	}
}

// RunningProcesses возвращает список запущенных клиентских и серверных процессов модуля VK TURN.
func (m *Module) RunningProcesses() []components.ProcessRef {
	m.mu.RLock()
	instMgr := m.instMgr
	m.mu.RUnlock()
	if instMgr == nil {
		return nil
	}
	views := instMgr.ListRuntime()
	out := make([]components.ProcessRef, 0, len(views))
	for _, v := range views {
		if v.Runtime.PID <= 0 {
			continue
		}
		roleLabel := "клиент"
		if v.Role == engines.RoleServer {
			roleLabel = "сервер"
		}
		out = append(out, components.ProcessRef{
			PID:       v.Runtime.PID,
			Component: ModuleID,
			Role:      v.Role,
			Name:      fmt.Sprintf("%s (%s %s)", v.Name, roleLabel, strings.ToUpper(v.Engine)),
		})
	}
	return out
}

func (m *Module) MountAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /accounts", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.List(w, r) })
	})
	mux.HandleFunc("POST /accounts/import", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.Import(w, r) })
	})
	mux.HandleFunc("POST /accounts/vk-qr/start", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.VKQRStart(w, r) })
	})
	mux.HandleFunc("GET /accounts/vk-qr/{sid}", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.VKQRPoll(w, r) })
	})
	mux.HandleFunc("POST /accounts/vk-qr/{sid}/validate", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.VKQRValidate(w, r) })
	})
	mux.HandleFunc("POST /accounts/vkteams/test", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.TestVKTeams(w, r) })
	})
	mux.HandleFunc("POST /accounts/{id}/check", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.Check(w, r) })
	})
	mux.HandleFunc("PATCH /accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.Patch(w, r) })
	})
	mux.HandleFunc("DELETE /accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.Delete(w, r) })
	})
	mux.HandleFunc("GET /extension/download", func(w http.ResponseWriter, r *http.Request) {
		m.withAcc(w, r, func(h *accountHandlers) { h.DownloadExtension(w, r) })
	})

	mux.HandleFunc("GET /cores", func(w http.ResponseWriter, r *http.Request) {
		m.withCores(w, r, func(h *coreHandlers) { h.List(w, r) })
	})
	mux.HandleFunc("POST /cores/refresh", func(w http.ResponseWriter, r *http.Request) {
		m.withCores(w, r, func(h *coreHandlers) { h.Refresh(w, r) })
	})
	mux.HandleFunc("POST /cores/{engine}/install", func(w http.ResponseWriter, r *http.Request) {
		m.withCores(w, r, func(h *coreHandlers) { h.Install(w, r) })
	})
	mux.HandleFunc("POST /cores/{engine}/upload", func(w http.ResponseWriter, r *http.Request) {
		m.withCores(w, r, func(h *coreHandlers) { h.Upload(w, r) })
	})
	mux.HandleFunc("DELETE /cores/{engine}", func(w http.ResponseWriter, r *http.Request) {
		m.withCores(w, r, func(h *coreHandlers) { h.Delete(w, r) })
	})

	mux.HandleFunc("POST /links/decode", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.DecodeLink(w, r) })
	})
	mux.HandleFunc("GET /instances", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.List(w, r) })
	})
	mux.HandleFunc("GET /servers/presence", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.ServersPresence(w, r) })
	})
	mux.HandleFunc("GET /instances/suggest", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Suggest(w, r) })
	})
	mux.HandleFunc("POST /instances", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Create(w, r) })
	})
	mux.HandleFunc("PATCH /instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Update(w, r) })
	})
	mux.HandleFunc("DELETE /instances/{id}", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Delete(w, r) })
	})
	mux.HandleFunc("POST /instances/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Start(w, r) })
	})
	mux.HandleFunc("POST /instances/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Stop(w, r) })
	})
	mux.HandleFunc("POST /instances/{id}/restart", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Restart(w, r) })
	})
	mux.HandleFunc("DELETE /instances/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.ClearLogs(w, r) })
	})
	mux.HandleFunc("GET /instances/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.Logs(w, r) })
	})
	mux.HandleFunc("POST /instances/{id}/users", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.AddUser(w, r) })
	})
	mux.HandleFunc("PATCH /instances/{id}/users/{uid}", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.UpdateUser(w, r) })
	})
	mux.HandleFunc("POST /instances/{id}/users/{uid}/rotate-key", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.RotateUserKey(w, r) })
	})
	mux.HandleFunc("DELETE /instances/{id}/users/{uid}", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.DeleteUser(w, r) })
	})
	mux.HandleFunc("GET /instances/{id}/users/{uid}/link", func(w http.ResponseWriter, r *http.Request) {
		m.withInst(w, r, func(h *instanceHandlers) { h.UserLink(w, r) })
	})
}

func callIfReady[T any](m *Module, w http.ResponseWriter, get func() *T, fn func(*T)) {
	m.mu.RLock()
	h := get()
	m.mu.RUnlock()
	if h == nil {
		writeError(w, http.StatusServiceUnavailable, "модуль vk-turn не инициализирован", "MODULE_UNAVAILABLE")
		return
	}
	fn(h)
}

func (m *Module) withAcc(w http.ResponseWriter, _ *http.Request, fn func(*accountHandlers)) {
	callIfReady(m, w, func() *accountHandlers { return m.accH }, fn)
}

func (m *Module) withInst(w http.ResponseWriter, _ *http.Request, fn func(*instanceHandlers)) {
	callIfReady(m, w, func() *instanceHandlers { return m.instH }, fn)
}

func (m *Module) withCores(w http.ResponseWriter, _ *http.Request, fn func(*coreHandlers)) {
	callIfReady(m, w, func() *coreHandlers { return m.coreH }, fn)
}

func (m *Module) CheckCoreRemoval(p components.PlatformContext, engine, role string) error {
	store, err := instances.NewStore(filepath.Join(p.Paths.ModuleDir(ModuleID), "instances.json"))
	if err != nil {
		return err
	}
	for _, it := range store.List() {
		if it.Engine == engine && it.Role == role {
			return fmt.Errorf("Ядро используется в настройках «%s». Сначала измените или удалите эту конфигурацию", it.Name)
		}
	}
	return nil
}
