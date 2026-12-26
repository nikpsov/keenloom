package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/qwdtt"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/runtime"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

// ifaceDescription возвращает описание OpkgTun-интерфейса инстанса (kl-tc — клиент, kl-ts — сервер).
func ifaceDescription(inst engines.Instance) string {
	if inst.Role == engines.RoleServer {
		return ndms.Desc(ndms.DescTunServer, inst.Name)
	}
	return ndms.Desc(ndms.DescTunClient, inst.Name)
}

// ensureOwnedIface защищает чужие интерфейсы: если сохранённый OpkgTunN занят сторонним пакетом
// (например, после восстановления из бэкапа), инстанс переезжает на новый свободный слот.
func (m *Manager) ensureOwnedIface(ctx context.Context, inst *engines.Instance, ringLog interface{ Append(string) }) {
	if inst.NDMSIface == "" || m.opkgTun == nil {
		return
	}
	foreign, err := m.opkgTun.IsForeignInterface(ctx, inst.NDMSIface)
	if err != nil || !foreign {
		return
	}
	newName, err := m.opkgTun.AllocateFree(ctx, m.cores.Arch(), m.store.ReservedIfaces())
	if err != nil {
		msg := fmt.Sprintf("[keenloom] %s занят сторонним пакетом, свободный слот не найден: %v", inst.NDMSIface, err)
		log.Print(msg)
		ringLog.Append(msg)
		return
	}
	msg := fmt.Sprintf("[keenloom] %s занят сторонним пакетом — инстанс %s переведён на %s", inst.NDMSIface, inst.ID, newName)
	log.Print(msg)
	ringLog.Append(msg)
	inst.NDMSIface = newName
	inst.KernelIface = ndms.OpkgTunKernelName(newName)
	if saved, serr := m.store.Save(*inst); serr == nil {
		*inst = saved
	}
}

func (m *Manager) Start(ctx context.Context, id string) error {
	return m.startInternal(ctx, id, nil, false)
}

func (m *Manager) startInternal(ctx context.Context, id string, existingBackoff *runtime.Backoff, autoManaged bool) error {
	unlock := m.lockOperation(id)
	defer unlock()
	return m.startLocked(ctx, id, existingBackoff, autoManaged)
}

func (m *Manager) startLocked(ctx context.Context, id string, existingBackoff *runtime.Backoff, autoManaged bool) error {
	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	if autoManaged && (!inst.Enabled || inst.EffectiveActivationMode() != engines.ActivationAuto) {
		return nil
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

	// Серверные ядра (mrtt-server / qwdtt-server) не могут работать без активных пользователей —
	// останавливаемся сразу вместо входа в бесконечный цикл перезапусков с backoff.
	if inst.Role == engines.RoleServer && !hasActiveUsers(inst) {
		m.stopUnlocked(ctx, id)
		err := errors.New("невозможно запустить сервер: нет активных пользователей")
		m.setStatus(id, engines.RuntimeStatus{ID: id, State: "stopped", LastError: err.Error()})
		return err
	}

	m.stopUnlocked(ctx, id)

	ringLog := m.getRingLog(id)
	var bindOpts turnbroker.BindOptions
	if inst.Role == engines.RoleClient && strings.TrimSpace(inst.BindWAN) != "" {
		if m.opkgTun == nil {
			err := errors.New("привязка к подключению недоступна без NDMS")
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: err.Error()})
			return err
		}
		wan, found, werr := m.opkgTun.GetWAN(ctx, inst.BindWAN)
		if werr != nil {
			err := fmt.Errorf("чтение подключения %s: %w", inst.BindWAN, werr)
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: err.Error()})
			return err
		}
		if !found {
			err := fmt.Errorf("подключение %s не найдено в Keenetic", inst.BindWAN)
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: err.Error()})
			return err
		}
		if m.wanBind != nil {
			sysName, berr := m.wanBind.Acquire(ctx, inst.ID, wan)
			if berr != nil {
				m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: berr.Error()})
				return berr
			}
			bindOpts = turnbroker.BindOptions{
				Interface:  sysName,
				DNSServers: wan.DNS,
			}
		} else if wan.SystemName != "" {
			bindOpts = turnbroker.BindOptions{
				Interface:  wan.SystemName,
				DNSServers: wan.DNS,
			}
		}
	}

	fetchTurn := func(tctx context.Context, accountID string, bypass bool) (string, string, []string, error) {
		if accountID == engines.VKTeamsAccountSentinel {
			lease, err := m.broker.AcquireVKTeamsBound(tctx, bypass, bindOpts)
			return lease.Username, lease.Password, lease.URLs, err
		}
		lease, err := m.broker.AcquireForAccountBound(tctx, accountID, bypass, bindOpts)
		return lease.Username, lease.Password, lease.URLs, err
	}

	var (
		spec             *runtime.ProcessSpec
		fdSrv            *netctrl.FDPassServer
		fwRule           *netctrl.ServerFirewallRule
		internalUDPPorts []int
		buildErr         error
	)

	m.ensureOwnedIface(ctx, &inst, ringLog)

	if inst.Role == engines.RoleClient {
		if m.exits != nil {
			m.exits.Expect(inst.NDMSIface)
		}
		// Сначала создаём OpkgTunN в NDMS (чтобы ядро создало opkgtunN от имени NDM),
		// иначе OpenTUN создаст интерфейс первым и NDMS вернёт system failed [0xcffd009f].
		if inst.NDMSIface != "" && m.opkgTun != nil {
			if err := m.opkgTun.EnsureCreated(ctx, inst.NDMSIface, ifaceDescription(inst)); err != nil {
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
		specCtx := ctx
		if bindOpts.Interface != "" {
			specCtx = engines.WithBindIface(ctx, bindOpts.Interface)
		}
		spec, buildErr = adapter.BuildClientSpec(specCtx, &inst, sockPath, m.paths.RunDir, m.cores.BinaryPath, fetchTurn)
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
			if inst.Engine == "qwdtt" && qwdtt.SupportsUnixAdmin(spec.Binary) {
				if aerr := qwdtt.AttachUnixAdmin(spec, m.paths.RunDir, inst.ID); aerr != nil {
					log.Printf("[keenloom] qwdtt unix admin (%s): %v", inst.ID, aerr)
				}
			}
			internalUDPPorts = append([]int(nil), fw.InternalUDPPorts...)
			dnsTarget := fw.DNSTarget
			if fw.DNSMode == engines.DNSModeAuto && dnsTarget == "" && m.opkgTun != nil {
				if bridgeIP := m.opkgTun.GetHomeBridgeIP(ctx); bridgeIP != "" {
					dnsTarget = bridgeIP + ":53"
				}
			}
			fwRule = &netctrl.ServerFirewallRule{
				ID:            inst.ID,
				KernelIface:   inst.KernelIface,
				Subnet:        fw.Subnet,
				NATOutIface:   fw.NATOutIface,
				UDPPort:       fw.UDPPort,
				ExtraUDPPorts: fw.ExtraUDPPorts,
				TCPPort:       fw.TCPPort,
				AccessMode:    fw.AccessMode,
				DNSIntercept:  fw.DNSIntercept,
				DNSTarget:     dnsTarget,
			}
			if inst.NDMSIface != "" && m.opkgTun != nil {
				ip, mask, cidrErr := ndms.CIDRToIPMask(fw.Subnet)
				if cidrErr == nil {
					srvMTU := fw.MTU
					if srvMTU <= 0 {
						srvMTU = 1300
					}
					_ = m.opkgTun.EnsureUp(ctx, ndms.OpkgTunSpec{
						Name:          inst.NDMSIface,
						Description:   ifaceDescription(inst),
						IP:            ip,
						Mask:          mask,
						MTU:           srvMTU,
						Public:        false,
						PermitAll:     true,
						EnableNAT:     true,
						HotspotPolicy: parseServerRoutingPolicy(inst.Config),
					})
				}
			}
		}
	}

	if buildErr != nil {
		if fdSrv != nil {
			fdSrv.Close()
		}
		if m.wanBind != nil {
			m.wanBind.Release(ctx, id)
		}
		m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: buildErr.Error()})
		return buildErr
	}

	var proc *runtime.ManagedProcess
	ready := make(chan struct{})
	spec.OnLine = func(line string, stdin io.Writer) {
		lineCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := adapter.HandleControlLine(lineCtx, &inst, line, stdin, fetchTurn, func(ip, _ string, mtu int) {
			<-ready
			if err := m.applyClientConfig(lineCtx, inst, ip, mtu); err != nil {
				log.Print(err)
				ringLog.Append(err.Error())
				// Супервизор повторит запуск с задержкой.
				if signalErr := proc.SignalTerminate(); signalErr != nil {
					log.Printf("[keenloom] terminate %s: %v", id, signalErr)
				}
			}
		}); err != nil {
			msg := fmt.Sprintf("[keenloom] control line (%s): %v", id, err)
			log.Print(msg)
			ringLog.Append(msg)
		}
	}

	spec.OnExit = func(exitErr error) {
		<-ready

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
		willRestart := exists && stored.Enabled && (stored.Role != engines.RoleServer || hasActiveUsers(stored))

		m.mu.Lock()
		cur, ok := m.running[id]
		if !ok || cur.proc != proc {
			m.mu.Unlock()
			return
		}
		cur.markConnectDone()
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
		if !willRestart && m.wanBind != nil {
			relCtx, cancelRel := context.WithTimeout(context.Background(), 5*time.Second)
			m.wanBind.Release(relCtx, id)
			cancelRel()
		}
		// При обрыве/падении клиентского туннеля переводим OpkgTun в down,
		// чтобы интерфейс с ip global не удерживал статус «в сети» и не мешал модему/WAN восстановиться.
		if inst.Role == engines.RoleClient && inst.NDMSIface != "" && m.opkgTun != nil {
			downCtx, cancelDown := context.WithTimeout(context.Background(), 10*time.Second)
			if derr := m.opkgTun.SetDown(downCtx, inst.NDMSIface); derr != nil {
				log.Printf("[keenloom] OpkgTun SetDown(%s) on exit: %v", inst.NDMSIface, derr)
			}
			cancelDown()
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
				defer m.lockOperation(id)()
				m.mu.Lock()
				stillCurrent := m.running[id] == cur
				m.mu.Unlock()
				if !stillCurrent {
					return
				}
				if s, ok := m.store.Get(id); !ok || !s.Enabled {
					return
				}
				if rerr := m.startLocked(context.Background(), id, bo, autoManaged); rerr != nil {
					log.Printf("[watchdog] restart %s failed: %v", id, rerr)
				}
			}()
		}
	}

	proc = runtime.NewManagedProcess(*spec, ringLog)
	if err := proc.Start(); err != nil {
		close(ready)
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
		proc:             proc,
		fdServer:         fdSrv,
		ringLog:          ringLog,
		backoff:          bo,
		startedAt:        time.Now(),
		status:           engines.RuntimeStatus{ID: id, State: initState, PID: proc.PID()},
		fwRule:           fwRule,
		internalUDPPorts: internalUDPPorts,
		stopCh:           make(chan struct{}),
		connectDone:      make(chan struct{}),
	}
	m.mu.Lock()
	if m.autoStates != nil {
		if as := m.autoStates[id]; as != nil {
			as.managed = autoManaged
			if !autoManaged {
				as.reason = "Запущен вручную"
			}
		}
	}
	m.running[id] = entry
	m.mu.Unlock()
	defer close(ready)

	if fwRule != nil {
		m.syncFirewall()
	}
	m.emitState(entry.status)
	if inst.Role == engines.RoleClient {
		m.watchClientConnectTimeout(id, entry)
	}
	return nil
}

func (m *Manager) watchClientConnectTimeout(id string, entry *runningEntry) {
	timeout := m.clientConnectTimeout
	if timeout <= 0 {
		timeout = defaultClientConnectTimeout
	}
	go func() {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-entry.stopCh:
			return
		case <-entry.connectDone:
			return
		case <-timer.C:
		}
		m.mu.Lock()
		stillConnecting := m.running[id] == entry && entry.status.State == "connecting"
		m.mu.Unlock()
		if !stillConnecting {
			return
		}
		msg := fmt.Sprintf("[keenloom] %s: не получена конфигурация туннеля за %s — перезапуск", id, timeout)
		log.Print(msg)
		if entry.ringLog != nil {
			entry.ringLog.Append(msg)
		}
		if err := entry.proc.SignalTerminate(); err != nil {
			log.Printf("[keenloom] terminate %s on connect timeout: %v", id, err)
		}
	}()
}

var ErrPersistEnabled = errors.New("Не удалось сохранить состояние подключения")

// SetEnabled сериализует действие и запись с другими изменениями этого подключения.
func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) error {
	unlock := m.lockOperation(id)
	defer unlock()

	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	if enabled {
		if err := m.startLocked(ctx, id, nil, false); err != nil {
			return err
		}
		inst, ok = m.store.Get(id)
		if !ok {
			return ErrNotFound
		}
	} else {
		m.stopUnlocked(ctx, id)
	}
	if inst.Enabled == enabled {
		return nil
	}
	inst.Enabled = enabled
	if _, err := m.store.Save(inst); err != nil {
		if enabled {
			return fmt.Errorf("%w. Подключение запущено, но после перезагрузки останется выключенным. Проверьте накопитель и повторите включение.", ErrPersistEnabled)
		}
		return fmt.Errorf("%w. Подключение остановлено, но может включиться снова. Проверьте накопитель и повторите отключение.", ErrPersistEnabled)
	}
	return nil
}

func (m *Manager) Stop(ctx context.Context, id string) {

	unlock := m.lockOperation(id)
	defer unlock()

	m.stopUnlocked(ctx, id)
}

func (m *Manager) stopUnlocked(ctx context.Context, id string) {
	m.mu.Lock()
	entry, ok := m.running[id]
	if ok {
		delete(m.running, id)
		close(entry.stopCh)
	}
	if m.autoStates != nil {
		if as := m.autoStates[id]; as != nil {
			as.managed = false
			as.okSince = time.Time{}
			as.otherGWSince = time.Time{}
		}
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
	if m.wanBind != nil {
		m.wanBind.Release(ctx, id)
	}
	// Переводим OpkgTun остановленного туннеля в down, чтобы не удерживал статус «в сети»
	// и не оставлял активный серверный интерфейс при остановленном процессе.
	if inst, exists := m.store.Get(id); exists && inst.NDMSIface != "" && m.opkgTun != nil {
		if derr := m.opkgTun.SetDown(ctx, inst.NDMSIface); derr != nil {
			log.Printf("[keenloom] OpkgTun SetDown(%s) on stop: %v", inst.NDMSIface, derr)
		}
	}
	sockPath, tokPath := qwdtt.AdminSocketPaths(m.paths.RunDir, id)
	_ = os.Remove(sockPath)
	_ = os.Remove(tokPath)
	m.invalidatePresenceCache()
	m.emitState(engines.RuntimeStatus{ID: id, State: "stopped"})
}

// SetDownIdleClientInterfaces переводит в down клиентские OpkgTun для выключенных инстансов при старте демона.
func (m *Manager) SetDownIdleClientInterfaces(ctx context.Context) {
	if m.opkgTun == nil {
		return
	}
	for _, inst := range m.store.List() {
		if inst.Role == engines.RoleClient && !inst.Enabled && inst.NDMSIface != "" {
			if err := m.opkgTun.SetDown(ctx, inst.NDMSIface); err != nil {
				log.Printf("[keenloom] SetDown idle %s: %v", inst.NDMSIface, err)
			}
		}
	}
}

func (m *Manager) Shutdown(ctx context.Context) {
	m.stopAutoFailoverLoop()
	m.mu.Lock()
	probes := m.autoStates
	m.autoStates = nil
	m.mu.Unlock()
	if m.wanBind != nil {
		for id, st := range probes {
			if st.probeHeld {
				m.wanBind.Release(ctx, "probe:"+id)
			}
		}
	}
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
func (m *Manager) PurgeAll(ctx context.Context) error {
	m.Shutdown(ctx)
	for _, inst := range m.store.List() {
		if inst.NDMSIface != "" && m.opkgTun != nil {
			if err := m.opkgTun.SafeDelete(ctx, inst.NDMSIface); err != nil {
				return err
			}
		}
	}
	return nil
}

// deriveTunnelGateway вычисляет IP шлюза сервера VK TURN (первый адрес .1 в /24 подсети клиента).
func deriveTunnelGateway(ipStr string) string {
	raw := strings.Split(strings.TrimSpace(ipStr), "/")[0]
	v4 := net.ParseIP(raw).To4()
	if v4 == nil {
		return ""
	}
	gw := make(net.IP, 4)
	copy(gw, v4)
	gw[3] = 1
	return gw.String()
}

// parseClientRemoteHost извлекает поле host из JSON-конфига клиентского инстанса.
func parseClientRemoteHost(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var cfg struct {
		Host string `json:"host"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Host)
}

func (m *Manager) applyClientConfig(ctx context.Context, inst engines.Instance, ip string, mtu int) error {
	id := inst.ID
	if inst.NDMSIface != "" && m.opkgTun != nil {
		expose := inst.IsExposedInNDMS()
		var policies []string
		if expose {
			policies = inst.Policies
		}
		if err := m.opkgTun.EnsureUp(ctx, ndms.OpkgTunSpec{
			Name:        inst.NDMSIface,
			Description: ifaceDescription(inst),
			IP:          ip,
			Mask:        "255.255.255.255",
			MTU:         mtu,
			Public:      expose,
			IPGlobal:    expose,
			PermitAll:   true,
			Policies:    policies,
		}); err != nil {
			msg := fmt.Sprintf("[keenloom] OpkgTun EnsureUp(%s): %v", inst.NDMSIface, err)
			if m.exits != nil {
				m.exits.Remove(id)
			}
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "error", LastError: msg})
			return errors.New(msg)
		}
	}
	m.setStatus(id, engines.RuntimeStatus{ID: id, State: "up", IP: ip + "/32", MTU: mtu})
	var curEntry *runningEntry
	m.mu.Lock()
	if cur, ok := m.running[id]; ok {
		cur.markConnectDone()
		curEntry = cur
	}
	m.mu.Unlock()
	if inst.HealthCheck && curEntry != nil && inst.KernelIface != "" {
		m.startClientWatchdog(id, curEntry, inst.KernelIface)
	}
	if m.exits != nil {
		m.exits.Upsert(exitreg.ExitDescriptor{
			InstanceID:  inst.ID,
			Name:        inst.Name,
			Engine:      inst.Engine,
			Kind:        "tun",
			KernelIface: inst.KernelIface,
			NDMSIface:   inst.NDMSIface,
			LocalAddr:   ip + "/32",
			GatewayIP:   deriveTunnelGateway(ip),
			RemoteHost:  parseClientRemoteHost(inst.Config),
			MTU:         mtu,
			State:       "up",
		})
	}
	return nil
}
