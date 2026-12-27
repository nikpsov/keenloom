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
	lastCheckin    time.Time
	disconnectedAt time.Time
}

const nodeOnlineTimeout = 150 * time.Second

type uptimeSlot struct {
	hour   int64
	upSec  int
	obsSec int
}

type nodeUptime struct {
	lastSample time.Time
	buckets    [24]uptimeSlot
}

type peerUptimeSnap struct {
	minutesUp   []*int
	observedMin []*int
}

// Повторяющиеся ошибки проверки и маршрута не должны вытеснять журнал запуска.
type repeatedError struct {
	mu                 sync.Mutex
	last               string
	at                 time.Time
	first, lastFailure time.Time
	count              uint64
}

func (r *repeatedError) changed(msg string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg != "" {
		if r.count == 0 {
			r.first = now
		}
		r.count++
		r.lastFailure = now
	}
	if msg == r.last && now.Sub(r.at) < 5*time.Minute {
		return false
	}
	r.last, r.at = msg, now
	return true
}

type Manager struct {
	routeError, checkinError repeatedError
	routePlans               []ndms.RoutePlan
	mu                       sync.Mutex
	pctx                     components.PlatformContext
	store                    *Store
	stateDir                 string

	ctrlSrv         *controlServer
	hubUptimeCancel context.CancelFunc
	spokeCancel     context.CancelFunc
	// spokeMu serializes NDMS changes with shutdown and protects the recovery state.
	spokeMu          sync.Mutex
	spokeFirewall    *netctrl.HubFirewallRule
	spokeUpdated     chan struct{}
	spokeReady       <-chan struct{}
	exitChanged      <-chan struct{}
	waitingExit      bool
	retrySpoke       bool
	rlog             *klruntime.RingLog
	lastSpokeCheckin time.Time
	lastSpokeErr     string

	rtMu       sync.RWMutex
	nodeRT     map[string]nodeRuntimeState
	uptime     map[string]*nodeUptime
	peerUptime map[string]peerUptimeSnap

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
		uptime:   make(map[string]*nodeUptime),
	}
}

func (m *Manager) startHubUptimeLoopLocked() {
	if m.hubUptimeCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.hubUptimeCancel = cancel
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m.sampleHubUptime(now)
			}
		}
	}()
}

func (m *Manager) sampleHubUptime(now time.Time) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return
	}
	for _, n := range cfg.Hub.Nodes {
		if !n.Enabled || !n.IsManaged() {
			continue
		}
		online := isNodeMetaOnline(m.nodeWithRuntime(n))
		m.recordUptime(n.ID, online, now)
	}
}

func (m *Manager) recordUptime(id string, online bool, now time.Time) {
	m.rtMu.Lock()
	defer m.rtMu.Unlock()
	if m.uptime == nil {
		m.uptime = make(map[string]*nodeUptime)
	}
	u := m.uptime[id]
	if u == nil {
		u = &nodeUptime{lastSample: now}
		m.uptime[id] = u
		return
	}
	dt := int(now.Sub(u.lastSample).Seconds())
	if dt < 0 {
		dt = 0
	}
	if dt > 180 {
		dt = 180
	}
	u.lastSample = now
	if dt == 0 {
		return
	}
	hr := now.Unix() / 3600
	idx := int(hr % 24)
	if idx < 0 {
		idx += 24
	}
	slot := &u.buckets[idx]
	if slot.hour != hr {
		*slot = uptimeSlot{hour: hr}
	}
	slot.obsSec += dt
	if online {
		slot.upSec += dt
	}
}

func (m *Manager) uptimeSlices(id string, now time.Time) (upMins []*int, obsMins []*int) {
	m.rtMu.RLock()
	u := m.uptime[id]
	var snap [24]uptimeSlot
	if u != nil {
		snap = u.buckets
	}
	m.rtMu.RUnlock()
	if u == nil {
		return nil, nil
	}
	curHr := now.Unix() / 3600
	upMins = make([]*int, 24)
	obsMins = make([]*int, 24)
	hasAny := false
	for i := 0; i < 24; i++ {
		hr := curHr - int64(23-i)
		idx := int(hr % 24)
		if idx < 0 {
			idx += 24
		}
		slot := snap[idx]
		if slot.hour == hr && slot.obsSec > 0 {
			obs := (slot.obsSec + 30) / 60
			if obs < 1 {
				obs = 1
			}
			if obs > 60 {
				obs = 60
			}
			downSec := slot.obsSec - slot.upSec
			if downSec < 0 {
				downSec = 0
			}
			down := (downSec + 30) / 60
			if down > obs {
				down = obs
			}
			up := obs - down
			upMins[i] = &up
			obsMins[i] = &obs
			hasAny = true
		}
	}
	if !hasAny {
		return nil, nil
	}
	return upMins, obsMins
}

func (m *Manager) setNodeRuntime(id string, st nodeRuntimeState) {
	m.rtMu.Lock()
	if m.nodeRT == nil {
		m.nodeRT = make(map[string]nodeRuntimeState)
	}
	m.nodeRT[id] = st
	m.rtMu.Unlock()
}

func (m *Manager) markNodeDisconnected(id string, now time.Time) {
	m.rtMu.Lock()
	if m.nodeRT == nil {
		m.nodeRT = make(map[string]nodeRuntimeState)
	}
	st := m.nodeRT[id]
	st.disconnectedAt = now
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
	if !rt.lastCheckin.IsZero() {
		metaCopy.LastCheckin = rt.lastCheckin
	}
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
	report := func(err error) {
		if err != nil {
			log.Printf("[hub] cleanup: %v", err)
		}
	}
	hcfg := hstore.Get()
	if hcfg.Hub != nil && hcfg.Hub.WG != nil && hcfg.Hub.WG.NDMSIface != "" {
		report(opkgMgr.SyncRoutes(ctx, hcfg.Hub.WG.NDMSIface, nil, hcfg.Hub.AppliedRoutes[hcfg.Hub.WG.NDMSIface]))
		report(opkgMgr.SafeDeleteWireGuard(ctx, hcfg.Hub.WG.NDMSIface))
	}
	if hcfg.Spoke != nil {
		if hcfg.Spoke.ViaExitIface != "" && hcfg.Spoke.ViaEndpointRoute != "" {
			report(opkgMgr.RemoveRoute(ctx, hcfg.Spoke.ViaEndpointRoute, hcfg.Spoke.ViaExitIface))
		}
		if hcfg.Spoke.NDMSIface != "" {
			report(opkgMgr.SyncRoutes(ctx, hcfg.Spoke.NDMSIface, nil, hcfg.Spoke.AppliedRoutes))
			report(opkgMgr.SafeDeleteWireGuard(ctx, hcfg.Spoke.NDMSIface))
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
	if m.hubUptimeCancel != nil {
		m.hubUptimeCancel()
		m.hubUptimeCancel = nil
	}
	if m.spokeCancel != nil {
		m.spokeCancel()
		m.spokeCancel = nil
	}
	m.routePlans = nil
	srv := m.ctrlSrv
	m.ctrlSrv = nil
	m.mu.Unlock()
	if srv != nil {
		srv.Close()
	}

	var cleanup error
	if m.pctx.OpkgTun != nil {
		if cfg.Role == RoleHub && cfg.Hub != nil && cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" {
			cleanup = errors.Join(cleanup, m.pctx.OpkgTun.SyncRoutes(ctx, cfg.Hub.WG.NDMSIface, nil, cfg.Hub.AppliedRoutes[cfg.Hub.WG.NDMSIface]))
			cleanup = errors.Join(cleanup, m.pctx.OpkgTun.SetWireGuardDown(ctx, cfg.Hub.WG.NDMSIface))
		}
		if cfg.Role == RoleSpoke && cfg.Spoke != nil {
			if cfg.Spoke.ViaExitIface != "" && cfg.Spoke.ViaEndpointRoute != "" {
				cleanup = errors.Join(cleanup, m.pctx.OpkgTun.RemoveRoute(ctx, cfg.Spoke.ViaEndpointRoute, cfg.Spoke.ViaExitIface))
			}
			if cfg.Spoke.NDMSIface != "" {
				cleanup = errors.Join(cleanup, m.pctx.OpkgTun.SyncRoutes(ctx, cfg.Spoke.NDMSIface, nil, cfg.Spoke.AppliedRoutes))
				cleanup = errors.Join(cleanup, m.pctx.OpkgTun.SetWireGuardDown(ctx, cfg.Spoke.NDMSIface))
			}
		}
	}

	if m.pctx.Firewall != nil {
		cleanup = errors.Join(cleanup, m.pctx.Firewall.ClearOwner(ModuleID))
	}
	if cleanup != nil {
		m.logf("Ошибка очистки сети: %v", cleanup)
	}
	return cleanup
}

func (m *Manager) PurgeAll(ctx context.Context) error {
	cfg := m.store.Get()
	if err := m.Stop(ctx); err != nil {
		return err
	}
	if m.pctx.OpkgTun != nil {
		if cfg.Hub != nil && cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" {
			if err := m.pctx.OpkgTun.SafeDeleteWireGuard(ctx, cfg.Hub.WG.NDMSIface); err != nil {
				return err
			}
		}
		if cfg.Hub != nil && cfg.Hub.AppliedPortalHost != "" {
			if err := m.pctx.OpkgTun.RemoveStaticHost(ctx, cfg.Hub.AppliedPortalHost); err != nil {
				return err
			}
		}
		if cfg.Spoke != nil && cfg.Spoke.NDMSIface != "" {
			if err := m.pctx.OpkgTun.SafeDeleteWireGuard(ctx, cfg.Spoke.NDMSIface); err != nil {
				return err
			}
		}
	}
	m.rtMu.Lock()
	clear(m.nodeRT)
	clear(m.uptime)
	clear(m.peerUptime)
	m.rtMu.Unlock()
	if err := m.store.Reset(); err != nil {
		return err
	}
	return nil
}

func (m *Manager) publish(event string, payload any) {
	if m.pctx.PublishEvent != nil {
		m.pctx.PublishEvent(event, payload)
	}
}
