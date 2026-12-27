package instances

import (
	"context"
	"hash/maphash"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/runtime"
	"github.com/nikpsov/keenloom/internal/statuscache"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

const defaultClientConnectTimeout = 90 * time.Second

type runningEntry struct {
	proc             *runtime.ManagedProcess
	fdServer         *netctrl.FDPassServer
	ringLog          *runtime.RingLog
	backoff          *runtime.Backoff
	startedAt        time.Time
	status           engines.RuntimeStatus
	fwRule           *netctrl.ServerFirewallRule
	internalUDPPorts []int
	stopCh           chan struct{}
	connectDone      chan struct{}
	connectOnce      sync.Once
	watchdogOnce     sync.Once
}

func (e *runningEntry) markConnectDone() {
	e.connectOnce.Do(func() {
		if e.connectDone != nil {
			close(e.connectDone)
		}
	})
}

type Manager struct {
	paths                config.Paths
	stateDir             string
	store                *Store
	registry             *engines.Registry
	cores                *cores.Manager
	opkgTun              *ndms.OpkgTunManager
	vault                *accounts.Vault
	broker               *turnbroker.Broker
	exits                *exitreg.Registry
	firewall             *netctrl.FirewallManager
	wanBind              *netctrl.WANBindManager
	onEvent              func(event string, payload any)
	scanPortsFn          func() netctrl.UsedPorts
	listSubnetsFn        func(context.Context) ([]ndms.IfaceSubnet, error)
	clientConnectTimeout time.Duration

	probeIfaceFn           func(ctx context.Context, iface string, targets []string) bool
	watchdogNormalInterval time.Duration
	watchdogFailInterval   time.Duration
	watchdogFailThreshold  int
	watchdogMaxRestarts    int
	watchdogCircuitPause   time.Duration

	listWANsFn               func(context.Context) ([]ndms.WANInfo, error)
	autoStartFn              func(context.Context, string) error
	autoStopFn               func(context.Context, string)
	autoIsRunningFn          func(string) bool
	autoFailoverTick         time.Duration
	autoFailoverFailCount    int
	autoFailoverRecoverDelay time.Duration
	autoFailoverOtherGWDelay time.Duration

	mu               sync.Mutex
	running          map[string]*runningEntry
	logs             map[string]*runtime.RingLog
	opMu             [64]sync.Mutex // ограниченный набор блокировок для изменений и запуска
	watchdogRestarts map[string]int
	launches         map[string]launchStatus
	autoStates       map[string]*autoFailoverState
	autoCancel       context.CancelFunc
	autoDone         chan struct{}

	presence statuscache.Cache[map[string]ServerPresence]
}

func NewManager(
	paths config.Paths,
	store *Store,
	registry *engines.Registry,
	coreMgr *cores.Manager,
	opkgTun *ndms.OpkgTunManager,
	vault *accounts.Vault,
	broker *turnbroker.Broker,
	exits *exitreg.Registry,
	onEvent func(event string, payload any),
) *Manager {
	return &Manager{
		paths:    paths,
		stateDir: filepath.Join(paths.ModuleDir("vk-turn"), "state"),
		store:    store,
		registry: registry,
		cores:    coreMgr,
		opkgTun:  opkgTun,
		vault:    vault,
		broker:   broker,
		exits:    exits,
		onEvent:  onEvent,
		running:  make(map[string]*runningEntry),
		logs:     make(map[string]*runtime.RingLog),
	}
}

var operationSeed = maphash.MakeSeed()

func (m *Manager) lockOperation(id string) func() {
	l := &m.opMu[maphash.String(operationSeed, id)%uint64(len(m.opMu))]
	l.Lock()
	return l.Unlock
}

func (m *Manager) SetStateDir(dir string)                  { m.stateDir = dir }
func (m *Manager) SetFirewall(fw *netctrl.FirewallManager) { m.firewall = fw }
func (m *Manager) SetWANBind(wb *netctrl.WANBindManager)   { m.wanBind = wb }

func (m *Manager) Store() *Store               { return m.store }
func (m *Manager) Registry() *engines.Registry { return m.registry }

type InstanceView struct {
	engines.Instance
	Runtime engines.RuntimeStatus `json:"runtime"`
}

func (m *Manager) ListViews() []InstanceView {
	list := m.store.List()
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]InstanceView, 0, len(list))
	for _, inst := range list {
		out = append(out, InstanceView{Instance: inst, Runtime: m.runtimeLocked(inst.ID)})
	}
	return out
}

// RuntimeView excludes configuration, accounts and users from frequent status reads.
type RuntimeView struct {
	ID, Name, Role, Engine string
	Runtime                engines.RuntimeStatus
}

func (m *Manager) ListRuntime() []RuntimeView {
	m.store.mu.RLock()
	out := make([]RuntimeView, 0, len(m.store.items))
	for _, inst := range m.store.items {
		out = append(out, RuntimeView{ID: inst.ID, Name: inst.Name, Role: inst.Role, Engine: inst.Engine})
	}
	m.store.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range out {
		out[i].Runtime = m.runtimeLocked(out[i].ID)
	}
	return out
}

func (m *Manager) runtimeLocked(id string) engines.RuntimeStatus {
	st := engines.RuntimeStatus{ID: id, State: "stopped"}
	if r, ok := m.running[id]; ok {
		st = r.status
		st.PID = r.proc.PID()
		if r.proc.Running() && !r.startedAt.IsZero() {
			st.UptimeSec = int64(time.Since(r.startedAt).Seconds())
		} else if !r.proc.Running() && (st.State == "up" || st.State == "connecting") {
			st.State = "error"
			st.PID = 0
			if st.LastError == "" {
				st.LastError = "процесс завершился — проверьте логи"
			}
		}
		if as := m.autoStates[id]; as != nil && as.reason != "" {
			st.AutoReason = as.reason
		}
		return st
	}
	if launch := m.launches[id]; launch.retry != nil {
		st.State = "degraded"
		st.LastError = "Не удалось запустить подключение. Keenloom повторит попытку автоматически."
		return st
	}
	if m.store != nil {
		if inst, ok := m.store.Get(id); ok && inst.Enabled && inst.EffectiveActivationMode() == engines.ActivationAuto {
			st.State = "standby"
			if as := m.autoStates[id]; as != nil && as.reason != "" {
				st.AutoReason = as.reason
			} else {
				st.AutoReason = "Ожидание: прямой доступ работает"
			}
		}
	}
	return st
}

func (m *Manager) getRingLog(id string) *runtime.RingLog {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rl, ok := m.logs[id]; ok {
		return rl
	}
	if m.logs == nil {
		m.logs = make(map[string]*runtime.RingLog)
	}
	rl := runtime.NewRingLog(filepath.Join(m.paths.LogsDir(), id+".log"), runtime.DefaultRingLogCap, func(ts, line string) {
		if m.onEvent != nil {
			m.onEvent("log.line", map[string]string{"instanceId": id, "ts": ts, "line": line})
		}
	})
	m.logs[id] = rl
	return rl
}

func (m *Manager) ClearLogs(id string) error {
	if _, ok := m.store.Get(id); !ok {
		return os.ErrNotExist
	}
	return m.getRingLog(id).Clear()
}

func (m *Manager) Logs(id string, tail int) []string {
	if tail <= 0 {
		tail = 200
	}
	return m.getRingLog(id).Tail(tail)
}

func (m *Manager) setStatus(id string, st engines.RuntimeStatus) {
	m.mu.Lock()
	if r, ok := m.running[id]; ok {
		st.PID = r.proc.PID()
		r.status = st
	}
	m.mu.Unlock()
	m.emitState(st)
}

func (m *Manager) emitState(st engines.RuntimeStatus) {
	if m.onEvent != nil {
		m.onEvent("instance.state", st)
	}
}

func (m *Manager) syncFirewall() {
	m.mu.Lock()
	var rules []netctrl.ServerFirewallRule
	for _, r := range m.running {
		if r.fwRule != nil {
			rules = append(rules, *r.fwRule)
		}
	}
	m.mu.Unlock()
	if m.firewall != nil {
		if err := m.firewall.SetRules("vk-turn", rules); err != nil {
			log.Printf("[keenloom] syncFirewall: %v", err)
		}
		return
	}
	if err := netctrl.ApplyNetfilterHook(netctrl.DefaultNetfilterHook, filepath.Join(m.paths.RunDir, "netfilter.lock"), rules); err != nil {
		log.Printf("[keenloom] syncFirewall: %v", err)
	}
}
