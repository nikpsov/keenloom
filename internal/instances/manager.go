package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	goRuntime "runtime"
	"strings"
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
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

type runningEntry struct {
	proc      *runtime.ManagedProcess
	fdServer  *netctrl.FDPassServer
	ringLog   *runtime.RingLog
	backoff   *runtime.Backoff
	startedAt time.Time
	status    engines.RuntimeStatus
	fwRule    *netctrl.ServerFirewallRule
	stopCh    chan struct{}
}

type Manager struct {
	paths         config.Paths
	stateDir      string
	store         *Store
	registry      *engines.Registry
	cores         *cores.Manager
	opkgTun       *ndms.OpkgTunManager
	vault         *accounts.Vault
	broker        *turnbroker.Broker
	exits         *exitreg.Registry
	firewall      *netctrl.FirewallManager
	onEvent       func(event string, payload any)
	scanPortsFn   func() netctrl.UsedPorts
	listSubnetsFn func(context.Context) ([]ndms.IfaceSubnet, error)

	mu      sync.Mutex
	running map[string]*runningEntry
	logs    map[string]*runtime.RingLog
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

func (m *Manager) SetStateDir(dir string)                   { m.stateDir = dir }
func (m *Manager) SetFirewall(fw *netctrl.FirewallManager)  { m.firewall = fw }

func (m *Manager) Store() *Store                  { return m.store }
func (m *Manager) Registry() *engines.Registry    { return m.registry }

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
		st := engines.RuntimeStatus{ID: inst.ID, State: "stopped"}
		if r, ok := m.running[inst.ID]; ok {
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
		}
		out = append(out, InstanceView{Instance: inst, Runtime: st})
	}
	return out
}

func (m *Manager) getRingLog(id string) *runtime.RingLog {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rl, ok := m.logs[id]; ok {
		return rl
	}
	rl := runtime.NewRingLog(filepath.Join(m.paths.LogsDir(), id+".log"), runtime.DefaultRingLogCap, func(ts, line string) {
		if m.onEvent != nil {
			m.onEvent("log.line", map[string]string{"instanceId": id, "ts": ts, "line": line})
		}
	})
	m.logs[id] = rl
	return rl
}

func (m *Manager) Logs(id string, tail int) []string {
	if tail <= 0 {
		tail = 200
	}
	return m.getRingLog(id).Tail(tail)
}

func (m *Manager) Create(ctx context.Context, inst engines.Instance) (engines.Instance, error) {
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return engines.Instance{}, fmt.Errorf("неизвестный движок: %q", inst.Engine)
	}
	if inst.Role != engines.RoleClient && inst.Role != engines.RoleServer {
		return engines.Instance{}, fmt.Errorf("некорректная роль: %q", inst.Role)
	}
	inst.IfaceMode = "rawtun"

	// Если при создании сервера не передана подсеть — подбираем свободную автоматически.
	if inst.Role == engines.RoleServer {
		var cfgMap map[string]any
		if len(inst.Config) == 0 || json.Unmarshal(inst.Config, &cfgMap) != nil || cfgMap == nil {
			cfgMap = map[string]any{}
		}
		if sub, _ := cfgMap["subnet"].(string); strings.TrimSpace(sub) == "" {
			sug := m.Suggest(ctx, inst.Engine)
			cfgMap["subnet"] = sug.Subnet
			if raw, err := json.Marshal(cfgMap); err == nil {
				inst.Config = raw
			}
		}
	}

	if err := m.validateInstance(ctx, inst, ""); err != nil {
		return engines.Instance{}, err
	}

	// Выделяем свободный OpkgTun, если RCI доступен.
	if inst.NDMSIface == "" && m.opkgTun != nil {
		if allocated, err := m.opkgTun.AllocateFree(ctx, m.cores.Arch(), m.store.ReservedIfaces()); err == nil {
			inst.NDMSIface = allocated
			inst.KernelIface = ndms.OpkgTunKernelName(allocated)
		}
	}
	if inst.NDMSIface != "" && inst.KernelIface == "" {
		inst.KernelIface = ndms.OpkgTunKernelName(inst.NDMSIface)
	}
	// Если запрошен автозапуск, но ядро не установлено — сохраняем выключенным,
	// чтобы инстанс не оставался в состоянии enabled=true без бинарников.
	if inst.Enabled && m.cores != nil {
		for _, bin := range adapter.RequiredBinaries(inst.Role, inst.Config) {
			if !m.cores.HasBinary(inst.Engine, bin) {
				inst.Enabled = false
				break
			}
		}
	}

	saved, err := m.store.Save(inst)
	if err != nil {
		return engines.Instance{}, err
	}
	if saved.Enabled {
		if serr := m.Start(ctx, saved.ID); serr != nil {
			saved.Enabled = false
			_, _ = m.store.Save(saved)
		}
	}
	return saved, nil
}

type InstancePatch struct {
	Name         *string         `json:"name,omitempty"`
	ExposeInNDMS *bool           `json:"exposeInNdms,omitempty"`
	Policies     *[]string       `json:"policies,omitempty"`
	AccountIDs   *[]string       `json:"accountIds,omitempty"`
	Provider     *string         `json:"provider,omitempty"`
	AuthMode     *string         `json:"authMode,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
}

func (m *Manager) Update(ctx context.Context, id string, patch InstancePatch) (engines.Instance, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return engines.Instance{}, ErrNotFound
	}
	prevPolicies := append([]string(nil), inst.Policies...)
	prevExpose := inst.IsExposedInNDMS()

	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		inst.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.ExposeInNDMS != nil {
		inst.ExposeInNDMS = patch.ExposeInNDMS
	}
	if patch.Policies != nil {
		inst.Policies = *patch.Policies
	}
	if patch.AccountIDs != nil {
		inst.AccountIDs = *patch.AccountIDs
	}
	if patch.Provider != nil && strings.TrimSpace(*patch.Provider) != "" {
		inst.Provider = strings.TrimSpace(*patch.Provider)
	}
	if patch.AuthMode != nil && strings.TrimSpace(*patch.AuthMode) != "" {
		inst.AuthMode = strings.TrimSpace(*patch.AuthMode)
	}
	if len(patch.Config) > 0 && string(patch.Config) != "null" {
		// Объединяем поля JSON-конфига (включая вложенный объект sa), чтобы не затирать неизменённые поля (pin/dns).
		var curMap, patchMap map[string]any
		if json.Unmarshal(inst.Config, &curMap) == nil && json.Unmarshal(patch.Config, &patchMap) == nil && curMap != nil && patchMap != nil {
			for k, v := range patchMap {
				if k == "sa" {
					if curSA, ok1 := curMap["sa"].(map[string]any); ok1 {
						if patchSA, ok2 := v.(map[string]any); ok2 {
							for sk, sv := range patchSA {
								curSA[sk] = sv
							}
							curMap["sa"] = curSA
							continue
						}
					}
				}
				curMap[k] = v
			}
			if merged, err := json.Marshal(curMap); err == nil {
				inst.Config = merged
			}
		} else {
			inst.Config = patch.Config
		}
	}
	if err := m.validateInstance(ctx, inst, id); err != nil {
		return engines.Instance{}, err
	}
	saved, err := m.store.Save(inst)
	if err != nil {
		return engines.Instance{}, err
	}

	// Снимаем интерфейс из политик Keenetic, которые были убраны при редактировании.
	if saved.NDMSIface != "" && m.opkgTun != nil && len(prevPolicies) > 0 {
		newSet := map[string]bool{}
		if saved.IsExposedInNDMS() {
			for _, p := range saved.Policies {
				newSet[p] = true
			}
		}
		var removed []string
		for _, p := range prevPolicies {
			if !newSet[p] || (prevExpose && !saved.IsExposedInNDMS()) {
				removed = append(removed, p)
			}
		}
		if len(removed) > 0 {
			m.opkgTun.RemoveFromPolicies(ctx, saved.NDMSIface, removed)
		}
	}

	if saved.Enabled {
		_ = m.Start(ctx, saved.ID)
	}
	return saved, nil
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	m.Stop(ctx, id)
	if inst.NDMSIface != "" && m.opkgTun != nil {
		_ = m.opkgTun.SafeDelete(ctx, inst.NDMSIface)
	}
	_ = os.RemoveAll(filepath.Join(m.stateDir, id))
	if err := m.store.Delete(id); err != nil {
		return err
	}
	m.syncFirewall()
	return nil
}

func (m *Manager) AddUser(ctx context.Context, id string, user engines.ServerUser) (engines.ServerUser, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return engines.ServerUser{}, ErrNotFound
	}
	if inst.Role != engines.RoleServer {
		return engines.ServerUser{}, errors.New("пользователи доступны только для серверов")
	}
	if user.ID == "" {
		user.ID = "u-" + NewRandomPassword(4)
	}
	if user.Password == "" {
		user.Password = NewRandomPassword(12)
	}
	if user.MaxWorkers <= 0 {
		var srvCfg struct {
			DefaultWorkers int `json:"defaultWorkers"`
		}
		_ = json.Unmarshal(inst.Config, &srvCfg)
		user.MaxWorkers = engines.NormalizeWorkers(srvCfg.DefaultWorkers, goRuntime.GOARCH)
	} else {
		user.MaxWorkers = engines.NormalizeWorkers(user.MaxWorkers, goRuntime.GOARCH)
	}
	user.Enabled = true
	inst.Users = append(inst.Users, user)
	if _, err := m.store.Save(inst); err != nil {
		return engines.ServerUser{}, err
	}
	if inst.Enabled {
		_ = m.Start(ctx, inst.ID)
	}
	return user, nil
}

type UserPatch struct {
	Name       *string `json:"name,omitempty"`
	MaxWorkers *int    `json:"maxWorkers,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
}

func (m *Manager) UpdateUser(ctx context.Context, id, uid string, patch UserPatch) (engines.ServerUser, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return engines.ServerUser{}, ErrNotFound
	}
	if inst.Role != engines.RoleServer {
		return engines.ServerUser{}, errors.New("пользователи доступны только для серверов")
	}
	idx := -1
	for i := range inst.Users {
		if inst.Users[i].ID == uid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return engines.ServerUser{}, errors.New("пользователь не найден")
	}
	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		inst.Users[idx].Name = strings.TrimSpace(*patch.Name)
	}
	if patch.MaxWorkers != nil && *patch.MaxWorkers > 0 {
		inst.Users[idx].MaxWorkers = engines.NormalizeWorkers(*patch.MaxWorkers, goRuntime.GOARCH)
	}
	if patch.Enabled != nil {
		inst.Users[idx].Enabled = *patch.Enabled
	}
	if _, err := m.store.Save(inst); err != nil {
		return engines.ServerUser{}, err
	}
	if inst.Enabled {
		_ = m.Start(ctx, inst.ID)
	}
	return inst.Users[idx], nil
}

func (m *Manager) RotateUserKey(ctx context.Context, id, uid string) (engines.ServerUser, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return engines.ServerUser{}, ErrNotFound
	}
	if inst.Role != engines.RoleServer {
		return engines.ServerUser{}, errors.New("пользователи доступны только для серверов")
	}
	idx := -1
	for i := range inst.Users {
		if inst.Users[i].ID == uid {
			idx = i
			break
		}
	}
	if idx < 0 {
		return engines.ServerUser{}, errors.New("пользователь не найден")
	}
	inst.Users[idx].Password = NewRandomPassword(12)
	if _, err := m.store.Save(inst); err != nil {
		return engines.ServerUser{}, err
	}
	if inst.Enabled {
		_ = m.Start(ctx, inst.ID)
	}
	return inst.Users[idx], nil
}

func (m *Manager) DeleteUser(ctx context.Context, id, uid string) error {
	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	next := inst.Users[:0]
	for _, u := range inst.Users {
		if u.ID != uid {
			next = append(next, u)
		}
	}
	inst.Users = next
	if _, err := m.store.Save(inst); err != nil {
		return err
	}
	if inst.Enabled {
		_ = m.Start(ctx, inst.ID)
	}
	return nil
}

func (m *Manager) UserLink(id, uid string) (string, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return "", ErrNotFound
	}
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return "", fmt.Errorf("движок %q не найден", inst.Engine)
	}
	var target *engines.ServerUser
	for i := range inst.Users {
		if inst.Users[i].ID == uid {
			target = &inst.Users[i]
			break
		}
	}
	if target == nil {
		return "", errors.New("пользователь не найден")
	}
	stateDir := filepath.Join(m.stateDir, inst.ID)
	return adapter.EncodeUserLink(&inst, target, stateDir)
}

func (m *Manager) Start(ctx context.Context, id string) error {
	return m.startWithBackoff(ctx, id, nil)
}

func (m *Manager) startWithBackoff(ctx context.Context, id string, existingBackoff *runtime.Backoff) error {
	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return fmt.Errorf("движок %q не зарегистрирован", inst.Engine)
	}

	// Проверяем наличие требуемых бинарников ядра.
	for _, bin := range adapter.RequiredBinaries(inst.Role, inst.Config) {
		if !m.cores.HasBinary(inst.Engine, bin) {
			err := fmt.Errorf("не установлено ядро %s (отсутствует %s) — установите в «Настройки → Компоненты»", inst.Engine, bin)
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: err.Error()})
			return err
		}
	}

	m.Stop(ctx, id)

	ringLog := m.getRingLog(id)
	fetchTurn := func(tctx context.Context, accountID string, bypass bool) (string, string, []string, error) {
		if accountID == engines.VKTeamsAccountSentinel {
			lease, err := m.broker.AcquireVKTeams(tctx, bypass)
			return lease.Username, lease.Password, lease.URLs, err
		}
		lease, err := m.broker.AcquireForAccount(tctx, accountID, bypass)
		return lease.Username, lease.Password, lease.URLs, err
	}

	var (
		spec     *runtime.ProcessSpec
		fdSrv    *netctrl.FDPassServer
		fwRule   *netctrl.ServerFirewallRule
		buildErr error
	)

	if inst.Role == engines.RoleClient {
		// Сначала создаём OpkgTunN в NDMS (чтобы ядро создало opkgtunN от имени NDM),
		// иначе OpenTUN создаст интерфейс первым и NDMS вернёт system failed [0xcffd009f].
		if inst.NDMSIface != "" && m.opkgTun != nil {
			if err := m.opkgTun.EnsureCreated(ctx, inst.NDMSIface); err != nil {
				msg := fmt.Sprintf("[keenloom] OpkgTun EnsureCreated(%s): %v", inst.NDMSIface, err)
				log.Print(msg)
				ringLog.Append(msg)
			}
		}
		sockPath := filepath.Join(m.paths.SocketsDir(), "tun-"+inst.ID+".sock")
		if inst.KernelIface != "" {
			tunFile, err := netctrl.OpenTUN(inst.KernelIface)
			if err != nil {
				msg := fmt.Sprintf("[keenloom] OpenTUN(%s): %v", inst.KernelIface, err)
				log.Print(msg)
				ringLog.Append(msg)
			} else if srv, ferr := netctrl.StartFDPassServer(sockPath, tunFile); ferr != nil {
				_ = tunFile.Close()
				msg := fmt.Sprintf("[keenloom] StartFDPassServer(%s): %v", sockPath, ferr)
				log.Print(msg)
				ringLog.Append(msg)
			} else {
				fdSrv = srv
			}
		}
		spec, buildErr = adapter.BuildClientSpec(ctx, &inst, sockPath, m.paths.RunDir, m.cores.BinaryPath, fetchTurn)
	} else {
		stateDir := filepath.Join(m.stateDir, inst.ID)
		var accs []engines.AccountWithSecret
		for _, aid := range inst.AccountIDs {
			meta, ok := m.vault.GetMeta(aid)
			if !ok {
				continue
			}
			sec, err := m.vault.GetSecret(aid)
			if err != nil {
				continue
			}
			accs = append(accs, engines.AccountWithSecret{Meta: meta, Secret: sec})
		}
		var fw engines.ServerFirewallPorts
		spec, fw, buildErr = adapter.BuildServerSpec(ctx, &inst, stateDir, m.cores.BinaryPath, accs)
		if buildErr == nil {
			fwRule = &netctrl.ServerFirewallRule{
				ID:            inst.ID,
				KernelIface:   inst.KernelIface,
				Subnet:        fw.Subnet,
				NATOutIface:   fw.NATOutIface,
				UDPPort:       fw.UDPPort,
				ExtraUDPPorts: fw.ExtraUDPPorts,
				TCPPort:       fw.TCPPort,
				AccessMode:    fw.AccessMode,
			}
			if inst.NDMSIface != "" && m.opkgTun != nil {
				ip, mask, cidrErr := ndms.CIDRToIPMask(fw.Subnet)
				if cidrErr == nil {
					_ = m.opkgTun.EnsureUp(ctx, ndms.OpkgTunSpec{
						Name:        inst.NDMSIface,
						Description: "kl // " + inst.Name,
						IP:          ip,
						Mask:        mask,
						MTU:         1300,
						Public:      false,
						PermitAll:   true,
						EnableNAT:   true,
					})
				}
			}
		}
	}

	if buildErr != nil {
		if fdSrv != nil {
			fdSrv.Close()
		}
		m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: buildErr.Error()})
		return buildErr
	}

	spec.OnLine = func(line string, stdin io.Writer) {
		_ = adapter.HandleControlLine(context.Background(), &inst, line, stdin, fetchTurn, func(ip, _ string, mtu int) {
			if inst.NDMSIface != "" && m.opkgTun != nil {
				expose := inst.IsExposedInNDMS()
				var policies []string
				if expose {
					policies = inst.Policies
				}
				if err := m.opkgTun.EnsureUp(context.Background(), ndms.OpkgTunSpec{
					Name:        inst.NDMSIface,
					Description: "kl // " + inst.Name,
					IP:          ip,
					Mask:        "255.255.255.255",
					MTU:         mtu,
					Public:      expose,
					IPGlobal:    expose,
					PermitAll:   true,
					Policies:    policies,
				}); err != nil {
					msg := fmt.Sprintf("[keenloom] OpkgTun EnsureUp(%s): %v", inst.NDMSIface, err)
					log.Print(msg)
					ringLog.Append(msg)
				}
			}
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "up", IP: ip + "/32", MTU: mtu})
			if m.exits != nil {
				m.exits.Upsert(exitreg.ExitDescriptor{
					InstanceID:  inst.ID,
					Name:        inst.Name,
					Engine:      inst.Engine,
					Kind:        "tun",
					KernelIface: inst.KernelIface,
					NDMSIface:   inst.NDMSIface,
					LocalAddr:   ip + "/32",
					MTU:         mtu,
					State:       "up",
				})
			}
		})
	}

	var proc *runtime.ManagedProcess
	spec.OnExit = func(exitErr error) {
		m.mu.Lock()
		cur, ok := m.running[id]
		if !ok || cur.proc != proc {
			m.mu.Unlock()
			return
		}
		errMsg := "процесс завершился"
		if exitErr != nil {
			errMsg = fmt.Sprintf("процесс завершился (%v)", exitErr)
		}
		if tail := ringLog.Tail(3); len(tail) > 0 {
			for i := len(tail) - 1; i >= 0; i-- {
				if line := strings.TrimSpace(tail[i]); line != "" {
					errMsg = line
					break
				}
			}
		}

		stored, exists := m.store.Get(id)
		willRestart := exists && stored.Enabled
		var (
			delay  time.Duration
			stopCh chan struct{}
			bo     *runtime.Backoff
		)
		if willRestart {
			bo = cur.backoff
			delay = bo.Next()
			stopCh = cur.stopCh
			cur.status = engines.RuntimeStatus{
				ID:        id,
				State:     "degraded",
				PID:       0,
				LastError: fmt.Sprintf("%s (перезапуск через %s)", errMsg, delay),
			}
		} else {
			cur.status = engines.RuntimeStatus{
				ID:        id,
				State:     "error",
				PID:       0,
				LastError: errMsg,
			}
		}
		stCopy := cur.status
		m.mu.Unlock()

		if m.exits != nil {
			m.exits.Remove(id)
		}
		m.emitState(stCopy)

		if willRestart {
			msg := fmt.Sprintf("[watchdog] %s: %s — перезапуск через %s", id, errMsg, delay)
			log.Print(msg)
			ringLog.Append(msg)
			go func() {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-stopCh:
					return
				case <-timer.C:
				}
				m.mu.Lock()
				stillCurrent := m.running[id] == cur
				m.mu.Unlock()
				if !stillCurrent {
					return
				}
				if s, ok := m.store.Get(id); !ok || !s.Enabled {
					return
				}
				if rerr := m.startWithBackoff(context.Background(), id, bo); rerr != nil {
					log.Printf("[watchdog] restart %s failed: %v", id, rerr)
				}
			}()
		}
	}

	proc = runtime.NewManagedProcess(*spec, ringLog)
	if err := proc.Start(); err != nil {
		if fdSrv != nil {
			fdSrv.Close()
		}
		m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: err.Error()})
		return err
	}

	bo := existingBackoff
	if bo == nil {
		bo = runtime.NewBackoff()
	}
	bo.MarkStarted()

	initState := "connecting"
	if inst.Role == engines.RoleServer {
		initState = "up"
	}
	entry := &runningEntry{
		proc:      proc,
		fdServer:  fdSrv,
		ringLog:   ringLog,
		backoff:   bo,
		startedAt: time.Now(),
		status:    engines.RuntimeStatus{ID: id, State: initState, PID: proc.PID()},
		fwRule:    fwRule,
		stopCh:    make(chan struct{}),
	}
	m.mu.Lock()
	m.running[id] = entry
	m.mu.Unlock()

	if fwRule != nil {
		m.syncFirewall()
	}
	m.emitState(entry.status)
	return nil
}

func (m *Manager) Stop(ctx context.Context, id string) {
	m.mu.Lock()
	entry, ok := m.running[id]
	if ok {
		delete(m.running, id)
		close(entry.stopCh)
	}
	m.mu.Unlock()

	if ok {
		entry.proc.Stop(ctx)
		if entry.fdServer != nil {
			entry.fdServer.Close()
		}
		if entry.ringLog != nil {
			entry.ringLog.Close()
		}
		if entry.fwRule != nil {
			m.syncFirewall()
		}
	}
	if m.exits != nil {
		m.exits.Remove(id)
	}
	m.emitState(engines.RuntimeStatus{ID: id, State: "stopped"})
}

func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.running))
	for id := range m.running {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Stop(ctx, id)
	}
}

// PurgeAll останавливает все инстансы и освобождает их OpkgTun-интерфейсы при удалении компонента с данными.
func (m *Manager) PurgeAll(ctx context.Context) {
	m.Shutdown(ctx)
	for _, inst := range m.store.List() {
		if inst.NDMSIface != "" && m.opkgTun != nil {
			_ = m.opkgTun.SafeDelete(ctx, inst.NDMSIface)
		}
	}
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
