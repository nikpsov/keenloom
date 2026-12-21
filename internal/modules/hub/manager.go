package hub

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	klruntime "github.com/nikpsov/keenloom/internal/runtime"
	"github.com/nikpsov/keenloom/internal/statuscache"
)

var (
	ErrNotConfigured = errors.New("компонент «Хаб» ещё не настроен")
	ErrNodeNotFound  = errors.New("узел не найден")
)

// nodeRuntimeState хранит часто обновляемые временные метки узлов в памяти,
// чтобы check-in раз в 60 с не изнашивал flash роутера.
type nodeRuntimeState struct {
	history         *availability
	routerUptimeSec int64
	lastCheckin     time.Time
	disconnectedAt  time.Time
}

const nodeOnlineTimeout = 150 * time.Second

type Manager struct {
	mu       sync.Mutex
	pctx     components.PlatformContext
	store    *Store
	stateDir string

	ctrlSrv     *controlServer
	spokeCancel context.CancelFunc
	// spokeMu serializes NDMS changes with shutdown and protects the recovery state.
	spokeMu          sync.Mutex
	spokeFirewall    *netctrl.HubFirewallRule
	spokeUpdated     chan struct{}
	exitChanged      <-chan struct{}
	waitingExit      bool
	retrySpoke       bool
	rlog             *klruntime.RingLog
	lastSpokeCheckin time.Time
	lastSpokeErr     string

	rtMu   sync.RWMutex
	nodeRT map[string]nodeRuntimeState

	peerStatus       statuscache.Cache[[]ndms.WireGuardPeerStats]
	cachedLANSubnets []ndms.IfaceSubnet
	cachedLANAt      time.Time
	cachedHTTPPort   int
	cachedHTTPPortAt time.Time
}

func NewManager(pctx components.PlatformContext, store *Store, stateDir string) *Manager {
	var rlog *klruntime.RingLog
	if pctx.Paths.RunDir != "" {
		rlog = klruntime.NewRingLog(filepath.Join(pctx.Paths.LogsDir(), "hub.log"), 256*1024, nil)
	}
	return &Manager{
		pctx:     pctx,
		store:    store,
		stateDir: stateDir,
		rlog:     rlog,
		nodeRT:   make(map[string]nodeRuntimeState),
	}
}

func (m *Manager) setNodeRuntime(id string, st nodeRuntimeState) {
	m.rtMu.Lock()
	if m.nodeRT == nil {
		m.nodeRT = make(map[string]nodeRuntimeState)
	}
	prev := m.nodeRT[id]
	st.history = prev.history
	if !st.lastCheckin.IsZero() {
		if st.history == nil {
			st.history = &availability{}
		}
		stamp := st.history.timestamp(st.lastCheckin)
		st.history.advance(stamp)
		st.history.deadline = stamp + int64(nodeOnlineTimeout/time.Second)
	} else if st.history != nil {
		st.history.advance(st.history.timestamp(st.disconnectedAt))
		st.history.deadline = 0
		st.routerUptimeSec = prev.routerUptimeSec
	}
	m.nodeRT[id] = st
	m.rtMu.Unlock()
}

func (m *Manager) nodeWithRuntime(n HubNode) HubNode {
	m.rtMu.RLock()
	rt, ok := m.nodeRT[n.ID]
	m.rtMu.RUnlock()
	if !ok {
		return n
	}
	metaCopy := NodeMeta{}
	if n.Meta != nil {
		metaCopy = *n.Meta
	}
	metaCopy.RouterUptimeSec = rt.routerUptimeSec
	metaCopy.LastCheckin = rt.lastCheckin
	metaCopy.DisconnectedAt = rt.disconnectedAt
	n.Meta = &metaCopy
	return n
}

// Cleanup удаляет интерфейсы WireGuard и статические маршруты модуля «Хаб» при деинсталляции пакета (-cleanup).
func Cleanup(ctx context.Context, moduleDir string, opkgMgr *ndms.OpkgTunManager) {
	if opkgMgr == nil {
		return
	}
	hstore, err := NewStore(filepath.Join(moduleDir, "config.json"))
	if err != nil {
		return
	}
	hcfg := hstore.Get()
	if hcfg.Hub != nil && hcfg.Hub.WG != nil && hcfg.Hub.WG.NDMSIface != "" {
		_ = opkgMgr.SyncRoutes(ctx, hcfg.Hub.WG.NDMSIface, nil, hcfg.Hub.AppliedRoutes[hcfg.Hub.WG.NDMSIface])
		_ = opkgMgr.SafeDeleteWireGuard(ctx, hcfg.Hub.WG.NDMSIface)
	}
	if hcfg.Spoke != nil {
		if hcfg.Spoke.ViaExitIface != "" && hcfg.Spoke.ViaEndpointRoute != "" {
			_ = opkgMgr.RemoveRoute(ctx, hcfg.Spoke.ViaEndpointRoute, hcfg.Spoke.ViaExitIface)
		}
		if hcfg.Spoke.NDMSIface != "" {
			_ = opkgMgr.SyncRoutes(ctx, hcfg.Spoke.NDMSIface, nil, hcfg.Spoke.AppliedRoutes)
			_ = opkgMgr.SafeDeleteWireGuard(ctx, hcfg.Spoke.NDMSIface)
		}
	}
}

func (m *Manager) logf(format string, args ...any) {
	msg := fmt.Sprintf("[hub] "+format, args...)
	log.Print(msg)
	if m.rlog != nil {
		m.rlog.Append(msg)
	}
}

func (m *Manager) Logs(tail int) []string {
	if m.rlog == nil {
		return nil
	}
	return m.rlog.Tail(tail)
}

func (m *Manager) Start(ctx context.Context) error {
	cfg := m.store.Get()
	switch cfg.Role {
	case RoleHub:
		if cfg.Hub != nil {
			return m.applyHubRuntime(ctx)
		}
	case RoleSpoke:
		if cfg.Spoke != nil {
			return m.applySpokeRuntime(ctx)
		}
	}
	return nil
}

func (m *Manager) Stop(ctx context.Context) error {
	m.spokeMu.Lock()
	defer m.spokeMu.Unlock()
	m.spokeFirewall = nil
	cfg := m.store.Get()
	if cfg.Role == RoleSpoke && cfg.Spoke != nil && cfg.Spoke.IsEnabled() {
		m.sendSpokeGoodbyeBestEffort(ctx, cfg.Spoke)
	}

	m.mu.Lock()
	if m.spokeCancel != nil {
		m.spokeCancel()
		m.spokeCancel = nil
	}
	srv := m.ctrlSrv
	m.ctrlSrv = nil
	m.mu.Unlock()
	if srv != nil {
		srv.Close()
	}

	if m.pctx.OpkgTun != nil {
		if cfg.Role == RoleHub && cfg.Hub != nil && cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" {
			_ = m.pctx.OpkgTun.SyncRoutes(ctx, cfg.Hub.WG.NDMSIface, nil, cfg.Hub.AppliedRoutes[cfg.Hub.WG.NDMSIface])
			_ = m.pctx.OpkgTun.SetWireGuardDown(ctx, cfg.Hub.WG.NDMSIface)
		}
		if cfg.Role == RoleSpoke && cfg.Spoke != nil {
			if cfg.Spoke.ViaExitIface != "" && cfg.Spoke.ViaEndpointRoute != "" {
				_ = m.pctx.OpkgTun.RemoveRoute(ctx, cfg.Spoke.ViaEndpointRoute, cfg.Spoke.ViaExitIface)
			}
			if cfg.Spoke.NDMSIface != "" {
				_ = m.pctx.OpkgTun.SyncRoutes(ctx, cfg.Spoke.NDMSIface, nil, cfg.Spoke.AppliedRoutes)
				_ = m.pctx.OpkgTun.SetWireGuardDown(ctx, cfg.Spoke.NDMSIface)
			}
		}
	}

	m.rtMu.Lock()
	clear(m.nodeRT)
	m.rtMu.Unlock()
	if m.pctx.Firewall != nil {
		_ = m.pctx.Firewall.ClearOwner(ModuleID)
	}
	return nil
}

func (m *Manager) PurgeAll(ctx context.Context) {
	cfg := m.store.Get()
	_ = m.Stop(ctx)
	if m.pctx.OpkgTun != nil {
		if cfg.Hub != nil && cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" {
			_ = m.pctx.OpkgTun.SafeDeleteWireGuard(ctx, cfg.Hub.WG.NDMSIface)
		}
		if cfg.Spoke != nil && cfg.Spoke.NDMSIface != "" {
			_ = m.pctx.OpkgTun.SafeDeleteWireGuard(ctx, cfg.Spoke.NDMSIface)
		}
	}
	_ = m.store.Reset()
}

func (m *Manager) publish(event string, payload any) {
	if m.pctx.PublishEvent != nil {
		m.pctx.PublishEvent(event, payload)
	}
}
