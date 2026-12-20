package routing

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/netctrl"
	klruntime "github.com/nikpsov/keenloom/internal/runtime"
)

type Manager struct {
	pctx      components.PlatformContext
	store     *Store
	ndms      *NDMSReader
	listCache *ListCache
	clash     *ClashClient
	ringLog   *klruntime.RingLog

	runDir  string
	cfgPath string
	rsDir   string

	listMu  sync.Mutex
	opMu    sync.Mutex // сериализует Apply / Start / Stop
	stateMu sync.RWMutex

	cmd            *exec.Cmd
	pid            int
	state          string // "stopped" | "starting" | "running" | "error" | "no_core"
	captureMode    string
	activeCore     string
	activeCoreVer  string
	lastError      string
	warnings       []string
	conflicts      []string
	startedAt      *time.Time
	lastSnap       RouterSnapshot
	targets        map[string]string
	updateTag      string
	lastFWHash     string
	runtimeHash    [32]byte
	dnsActive      bool
	firewallActive bool
	bgCancel       context.CancelFunc
}

func NewManager(p components.PlatformContext, store *Store, listDir string) *Manager {
	runDir := filepath.Join(p.Paths.RunDir, "routing")
	logPath := filepath.Join(p.Paths.LogsDir(), "routing-sing-box.log")
	return &Manager{
		pctx:      p,
		store:     store,
		ndms:      NewNDMSReader(p.NDMS, p.OpkgTun, p.Exits),
		listCache: NewListCache(listDir),
		clash:     NewClashClient(DefaultClashPort),
		ringLog:   klruntime.NewRingLog(logPath, klruntime.DefaultRingLogCap, nil),
		runDir:    runDir,
		cfgPath:   filepath.Join(runDir, "config.json"),
		rsDir:     filepath.Join(runDir, "rulesets"),
		state:     "stopped",
	}
}

func (m *Manager) Store() *Store { return m.store }

func (m *Manager) Start(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	bgCtx, cancel := context.WithCancel(context.Background())
	m.stateMu.Lock()
	if m.bgCancel != nil {
		m.bgCancel()
	}
	m.bgCancel = cancel
	m.stateMu.Unlock()

	go m.hotSyncLoop(bgCtx)
	go m.refreshLoop(bgCtx)

	cfg := m.store.Get()
	if !cfg.Enabled {
		m.setStateLocked("stopped", "", nil)
		return nil
	}
	return m.applyLocked(ctx, cfg)
}

func (m *Manager) Stop(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.stateMu.Lock()
	if m.bgCancel != nil {
		m.bgCancel()
		m.bgCancel = nil
	}
	m.stateMu.Unlock()

	m.stopProcessLocked()
	if m.pctx.Firewall != nil {
		_ = m.pctx.Firewall.SetRoutingPlan(nil)
	}
	m.setStateLocked("stopped", "", nil)
	return nil
}

func (m *Manager) PurgeAll(ctx context.Context) {
	_ = m.Stop(ctx)
	_ = os.RemoveAll(m.runDir)
}

// ApplyConfig сохраняет новое состояние конфига и немедленно применяет его с проверкой `sing-box check`
// и автоматическим откатом на предыдущую рабочую конфигурацию при ошибке.
func (m *Manager) ApplyConfig(ctx context.Context, mutate func(*Config) error) (Config, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	prev, next, err := m.store.Update(mutate)
	if err != nil {
		return Config{}, err
	}
	if err := m.applyLocked(ctx, next); err != nil {
		// Автоматический откат конфига и рабочего процесса при ошибке применения
		_, saveErr := m.store.Replace(prev)
		return Config{}, errors.Join(err, saveErr, m.applyLocked(context.WithoutCancel(ctx), prev))
	}
	m.publishUpdate()
	return next, nil
}

func (m *Manager) applyLocked(ctx context.Context, cfg Config) error {
	if !cfg.Enabled {
		if m.pctx.Firewall != nil {
			if err := m.pctx.Firewall.SetRoutingPlan(nil); err != nil {
				return err
			}
		}
		m.stopProcessLocked()
		m.setStateLocked("stopped", "", nil)
		return nil
	}

	coreID, binPath, coreVer, err := m.resolveInstalledCore(cfg.CorePreference)
	if err != nil {
		m.stopProcessLocked()
		if m.pctx.Firewall != nil {
			_ = m.pctx.Firewall.SetRoutingPlan(nil)
		}
		m.stateMu.Lock()
		m.state = "no_core"
		m.lastError = err.Error()
		m.stateMu.Unlock()
		return err
	}

	snap := m.ndms.Snapshot(ctx)
	conflicts := netctrl.DetectForeignRoutingChains()

	plan, err := Compile(CompileInput{
		Config:     cfg,
		Snapshot:   snap,
		ActiveCore: coreID,
		RunDir:     m.runDir,
		ListCache:  m.listCache,
		DNSPort:    DefaultDNSPort,
		TProxyPort: DefaultTProxyPort,
		RedirBase:  DefaultRedirBase,
		RedirCount: DefaultRedirCount,
		ClashPort:  DefaultClashPort,
		MixedPort:  DefaultMixedPort,
	})
	if err != nil {
		return fmt.Errorf("ошибка компиляции правил: %w", err)
	}

	// Записываем rule-sets и временный конфиг в tmpfs (/var/run/keenloom/routing/)
	if err := os.MkdirAll(m.rsDir, 0o700); err != nil {
		return fmt.Errorf("mkdir rulesets: %w", err)
	}
	for name, data := range plan.RuleSetFiles {
		if err := config.WriteFileAtomicIfChanged(filepath.Join(m.rsDir, name), data, 0o600); err != nil {
			return fmt.Errorf("write ruleset %s: %w", name, err)
		}
	}

	if runtime.GOOS == "linux" {
		if err := compileLargeLists(ctx, binPath, plan); err != nil {
			return err
		}
	}
	cfgBytes, err := json.Marshal(plan.SingBoxConfig)
	if err != nil {
		return fmt.Errorf("marshal sing-box config: %w", err)
	}
	// Содержимое локальных наборов sing-box перечитывает без перезапуска.
	runtimeHash := sha256.Sum256(append(cfgBytes[:len(cfgBytes):len(cfgBytes)], fmt.Sprintf("/%s/%s/%d", coreID, coreVer, cfg.Settings.MemoryLimitMiB)...))
	fwHash := hashFirewallPlan(plan.Firewall)
	m.stateMu.RLock()
	hot := m.state == "running" && runtimeHash == m.runtimeHash
	sameFW := fwHash == m.lastFWHash
	m.stateMu.RUnlock()
	if hot {
		if !sameFW && m.pctx.Firewall != nil {
			if err := m.pctx.Firewall.SetRoutingPlan(&plan.Firewall); err != nil {
				return err
			}
		}
		m.stateMu.Lock()
		m.lastSnap = snap
		m.lastFWHash = fwHash
		m.warnings = plan.Warnings
		m.targets = plan.Targets
		m.updateTag = plan.UpdateTag
		m.stateMu.Unlock()
		return nil
	}
	stagingCfg := m.cfgPath + ".check.json"
	if err := os.WriteFile(stagingCfg, cfgBytes, 0o600); err != nil {
		return fmt.Errorf("write staging config: %w", err)
	}
	defer os.Remove(stagingCfg)

	// Предварительная проверка конфигурации самим ядром (`sing-box check`) до остановки текущего процесса
	if runtime.GOOS == "linux" {
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		checkCmd := exec.CommandContext(checkCtx, binPath, "check", "-c", stagingCfg)
		checkCmd.Env = append(os.Environ(), fmt.Sprintf("GOMEMLIMIT=%dMiB", computeGoMemLimitMiB(cfg.Settings.MemoryLimitMiB)), "GOGC=50")
		checkOut, checkErr := checkCmd.CombinedOutput()
		cancel()
		if checkErr != nil {
			msg := strings.TrimSpace(string(checkOut))
			if msg == "" {
				msg = checkErr.Error()
			}
			return fmt.Errorf("проверка конфигурации ядра не пройдена: %s", msg)
		}
	}

	if err := config.WriteFileAtomicIfChanged(m.cfgPath, cfgBytes, 0o600); err != nil {
		return fmt.Errorf("write sing-box config: %w", err)
	}

	dnsActive := runtime.GOOS != "linux"
	fwActive := runtime.GOOS != "linux"

	// Перезапускаем ядро и дожидаемся готовности слушателя
	m.stopProcessLocked()
	if runtime.GOOS == "linux" {
		if err := m.startProcessLocked(binPath, cfg.Settings.MemoryLimitMiB); err != nil {
			m.setStateLocked("error", err.Error(), plan.Warnings)
			return err
		}
		if err := waitCoreReady(ctx, DefaultClashPort, 6*time.Second); err != nil {
			m.stopProcessLocked()
			m.setStateLocked("error", err.Error(), plan.Warnings)
			return err
		}
		if m.pctx.Firewall != nil {
			if err := m.pctx.Firewall.SetRoutingPlan(&plan.Firewall); err != nil {
				m.stopProcessLocked()
				_ = m.pctx.Firewall.SetRoutingPlan(nil)
				m.setStateLocked("error", err.Error(), plan.Warnings)
				return fmt.Errorf("применение правил фаервола: %w", err)
			}
		}
		dnsActive, fwActive = netctrl.CheckRoutingFirewallActive()
		m.ringLog.Append(fmt.Sprintf("firewall applied (lan=%v, mode=%s, dns=%v, tcp=%v, fullAll=%v, fullIPs=%d, fullMACs=%d)",
			plan.Firewall.LANIfaces, detectCaptureMode(), dnsActive, fwActive, plan.Firewall.FullAll, len(plan.Firewall.FullSrcIPs), len(plan.Firewall.FullSrcMACs)))
		if !dnsActive || !fwActive {
			m.stopProcessLocked()
			if m.pctx.Firewall != nil {
				_ = m.pctx.Firewall.SetRoutingPlan(nil)
			}
			err := errors.New("не удалось включить перехват DNS и TCP, проверьте iptables")
			m.setStateLocked("error", err.Error(), plan.Warnings)
			return err
		}
	}

	now := time.Now()
	m.stateMu.Lock()
	m.state = "running"
	m.activeCore = coreID
	m.activeCoreVer = coreVer
	m.captureMode = detectCaptureMode()
	m.dnsActive = dnsActive
	m.firewallActive = fwActive
	m.runtimeHash = runtimeHash
	m.lastFWHash = fwHash
	m.lastError = ""
	m.warnings = plan.Warnings
	m.conflicts = conflicts
	m.startedAt = &now
	m.lastSnap = snap
	m.targets = plan.Targets
	m.updateTag = plan.UpdateTag
	m.stateMu.Unlock()
	return nil
}

func (m *Manager) startProcessLocked(binPath string, customMemMiB int) error {
	cmd := exec.Command(binPath, "run", "-c", m.cfgPath)
	memLimit := computeGoMemLimitMiB(customMemMiB)
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("GOMEMLIMIT=%dMiB", memLimit),
		"GOGC=75",
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("запуск ядра маршрутизации: %w", err)
	}

	m.stateMu.Lock()
	m.cmd = cmd
	m.pid = cmd.Process.Pid
	m.stateMu.Unlock()

	m.ringLog.Append(fmt.Sprintf("started %s (pid=%d, GOMEMLIMIT=%dMiB)", filepath.Base(binPath), cmd.Process.Pid, memLimit))

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			m.ringLog.Append(sc.Text())
		}
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			m.ringLog.Append(sc.Text())
		}
	}()
	go func(c *exec.Cmd, pid int) {
		err := c.Wait()
		m.opMu.Lock()
		defer m.opMu.Unlock()
		m.stateMu.Lock()
		isCurrent := m.pid == pid
		if isCurrent {
			m.pid = 0
			m.cmd = nil
			if m.state == "running" {
				m.state = "error"
				if err != nil {
					m.lastError = fmt.Sprintf("ядро остановилось: %v", err)
				} else {
					m.lastError = "ядро завершило работу неожиданно"
				}
			}
		}
		m.stateMu.Unlock()
		if isCurrent {
			m.ringLog.Append(fmt.Sprintf("exited pid=%d err=%v", pid, err))
			if m.pctx.Firewall != nil {
				// Запускаем 85-keenloom.sh, который по /proc/net/tcp снимет перехват (fail-open для LAN)
				_ = m.pctx.Firewall.SetRoutingPlan(nil)
			}
			m.publishUpdate()
		}
	}(cmd, cmd.Process.Pid)

	return nil
}

func (m *Manager) stopProcessLocked() {
	m.stateMu.Lock()
	cmd := m.cmd
	pid := m.pid
	m.cmd = nil
	m.pid = 0
	m.stateMu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	m.ringLog.Append(fmt.Sprintf("stopped pid=%d", pid))
}

// hotSyncLoop обновляет локальные scope-*.json в tmpfs при смене IP устройств/политик (fswatch без перезапуска ядра).
func (m *Manager) hotSyncLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.syncDevicesHot(ctx)
		}
	}
}

func (m *Manager) syncDevicesHot(ctx context.Context) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	cfg := m.store.Get()
	if !cfg.Enabled {
		return
	}
	m.stateMu.RLock()
	running := m.state == "running"
	activeCore := m.activeCore
	m.stateMu.RUnlock()
	if !running {
		return
	}

	snap := m.ndms.Snapshot(ctx)
	if reflect.DeepEqual(snap, m.lastSnap) {
		return
	}
	if !reflect.DeepEqual(snap.Interfaces, m.lastSnap.Interfaces) || !reflect.DeepEqual(snap.Segments, m.lastSnap.Segments) {
		if err := m.applyLocked(ctx, cfg); err != nil {
			m.ringLog.Append(err.Error())
		}
		return
	}
	plan, err := Compile(CompileInput{
		Config:     cfg,
		Snapshot:   snap,
		ActiveCore: activeCore,
		RunDir:     m.runDir,
		ListCache:  m.listCache,
		DNSPort:    DefaultDNSPort,
		TProxyPort: DefaultTProxyPort,
		RedirBase:  DefaultRedirBase,
		RedirCount: DefaultRedirCount,
		ClashPort:  DefaultClashPort,
		MixedPort:  DefaultMixedPort,
	})
	if err != nil {
		return
	}

	for name, data := range plan.RuleSetFiles {
		if strings.HasPrefix(name, "scope-") {
			if err := config.WriteFileAtomicIfChanged(filepath.Join(m.rsDir, name), data, 0o600); err != nil {
				m.ringLog.Append(err.Error())
				return
			}
		}
	}

	// Если изменились IP устройств/политик/WAN в плане фаервола, обновляем 85-keenloom.sh без рестарта ядра
	newFWHash := hashFirewallPlan(plan.Firewall)
	m.stateMu.RLock()
	prevFWHash := m.lastFWHash
	m.stateMu.RUnlock()

	dnsActive := runtime.GOOS != "linux"
	fwActive := runtime.GOOS != "linux"
	if runtime.GOOS == "linux" {
		if newFWHash != prevFWHash && m.pctx.Firewall != nil {
			if err := m.pctx.Firewall.SetRoutingPlan(&plan.Firewall); err == nil {
				prevFWHash = newFWHash
			} else {
				m.ringLog.Append(err.Error())
				return
			}
		}
		dnsActive, fwActive = netctrl.CheckRoutingFirewallActive()
	}

	m.stateMu.Lock()
	m.lastSnap = snap
	m.lastFWHash = prevFWHash
	m.dnsActive = dnsActive
	m.firewallActive = fwActive
	m.stateMu.Unlock()
}

// SelectSubscriptionServer мгновенно переключает активный сервер в ручной подписке через Clash API.
func (m *Manager) SelectSubscriptionServer(ctx context.Context, subID, serverID string) (Config, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	var subTag, srvTag string
	prev, next, err := m.store.Update(func(c *Config) error {
		for i := range c.Subscriptions {
			if c.Subscriptions[i].ID == subID {
				if c.Subscriptions[i].Mode != "manual" {
					return errors.New("сначала включите ручной выбор сервера")
				}
				found := false
				for _, s := range c.Subscriptions[i].Servers {
					if s.ID == serverID && !s.Excluded && s.Outbound != nil {
						typ, _ := s.Outbound["type"].(string)
						if m.activeCore == CoreLite && isQUICProtocol(typ) {
							return errors.New("этому серверу нужно полное ядро sing-box")
						}
						found = true
						break
					}
				}
				if !found {
					return errors.New("сервер не найден в подписке")
				}
				c.Subscriptions[i].ActiveServerID = serverID
				subTag = "sub-" + sanitizeTag(subID)
				srvTag = subTag + "-" + sanitizeTag(serverID)
				if c.Subscriptions[i].FallbackDirect {
					subTag += "-vpn"
				}
				return nil
			}
		}
		return errors.New("подписка не найдена")
	})
	if err != nil {
		return Config{}, err
	}

	m.stateMu.RLock()
	running := m.state == "running"
	m.stateMu.RUnlock()
	if running && runtime.GOOS == "linux" && subTag != "" && srvTag != "" {
		if err := m.clash.SelectProxy(ctx, subTag, srvTag); err != nil {
			log.Printf("[routing] clash select %s -> %s failed, falling back to apply: %v", subTag, srvTag, err)
			m.stateMu.Lock()
			m.runtimeHash = [32]byte{}
			m.stateMu.Unlock()
			if applyErr := m.applyLocked(ctx, next); applyErr != nil {
				_, saveErr := m.store.Replace(prev)
				return Config{}, errors.Join(applyErr, saveErr, m.applyLocked(context.WithoutCancel(ctx), prev))
			}
		}
	}
	m.publishUpdate()
	return next, nil
}

// RefreshSubscription обновляет серверы подписки по URL (с фоллбэком через локальный прокси ядра).
func (m *Manager) RefreshSubscription(ctx context.Context, subID string) (Subscription, error) {
	cfg := m.store.Get()
	var target *Subscription
	for i := range cfg.Subscriptions {
		if cfg.Subscriptions[i].ID == subID {
			cp := cfg.Subscriptions[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return Subscription{}, errors.New("подписка не найдена")
	}

	res, err := FetchSubscription(ctx, m.outboundHTTPClient(false), *target)
	if err != nil && m.isRunning() {
		// Повторная попытка через локальный mixed-in прокси ядра (если домен подписки заблокирован)
		if res2, err2 := FetchSubscription(ctx, m.outboundHTTPClient(true), *target); err2 == nil {
			res, err = res2, nil
		}
	}

	now := time.Now()
	if err != nil {
		_, _, _ = m.store.Update(func(c *Config) error {
			for i := range c.Subscriptions {
				if c.Subscriptions[i].ID == subID {
					c.Subscriptions[i].LastError = err.Error()
				}
			}
			return nil
		})
		return Subscription{}, err
	}

	synced, err := SyncSubscriptionServers(target.Servers, res.Servers, target.FilterInclude, target.FilterExclude)
	if err != nil {
		return Subscription{}, err
	}

	var updated Subscription
	_, err = m.ApplyConfig(ctx, func(c *Config) error {
		for i := range c.Subscriptions {
			if c.Subscriptions[i].ID == subID {
				if !reflect.DeepEqual(c.Subscriptions[i], *target) {
					return errors.New("подписка изменилась во время загрузки, повторите обновление")
				}
				c.Subscriptions[i].Servers = synced
				c.Subscriptions[i].UserInfo = res.UserInfo
				c.Subscriptions[i].LastUpdated = &now
				c.Subscriptions[i].LastError = ""
				// Если выбранный ранее сервер исчез — выбираем первый доступный
				keep := false
				for _, s := range synced {
					if s.ID == c.Subscriptions[i].ActiveServerID && !s.Excluded {
						keep = true
						break
					}
				}
				if !keep && len(synced) > 0 {
					c.Subscriptions[i].ActiveServerID = synced[0].ID
				}
				updated = c.Subscriptions[i]
				return nil
			}
		}
		return errors.New("подписка не найдена")
	})
	return updated, err
}

// RefreshLists скачивает актуальные .srs-пресеты и удалённые списки, используемые в активных правилах.
func (m *Manager) RefreshLists(ctx context.Context) (int, []string) {
	m.listMu.Lock()
	defer m.listMu.Unlock()
	cfg := m.store.Get()
	usedPresets := map[string]bool{}
	usedRemotes := map[string]bool{}
	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		for _, pid := range r.Match.Presets {
			usedPresets[pid] = true
		}
		for _, rl := range r.Match.RemoteLists {
			if strings.TrimSpace(rl.URL) != "" {
				usedRemotes[strings.TrimSpace(rl.URL)] = true
			}
		}
	}

	changed := false
	download := func(u, p string) error {
		updated, err := m.importList(ctx, u, p)
		changed = changed || updated
		return err
	}
	updatedCount := 0
	var errs []string
	for pid := range usedPresets {
		p, ok := PresetByID(pid)
		if !ok {
			continue
		}
		if p.DomainSRSURL != "" {
			if err := download(p.DomainSRSURL, m.listCache.PresetDomainSRSPath(pid)); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p.Name, err))
			} else {
				updatedCount++
			}
		}
		if p.IPSRSURL != "" {
			if err := download(p.IPSRSURL, m.listCache.PresetIPSRSPath(pid)); err != nil {
				errs = append(errs, fmt.Sprintf("%s (IP): %v", p.Name, err))
			} else {
				updatedCount++
			}
		}
	}
	for u := range usedRemotes {
		if err := download(u, m.listCache.RemoteListPath(u)); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", u, err))
		} else {
			updatedCount++
		}
	}

	if changed {
		if err := m.reapplyLatest(ctx); err != nil {
			errs = append(errs, err.Error())
		}
	}
	return updatedCount, errs
}

// RefreshGeoData скачивает geosite.dat или geoip.dat во временный файл на диске (не в RAM tmpfs!),
// потоково строит индекс тегов и нарезает ТОЛЬКО используемые в правилах теги в компактные JSON,
// после чего сразу удаляет исходный .dat.
func (m *Manager) RefreshGeoData(ctx context.Context, kind string, extraTags []string) ([]GeoTagInfo, int, error) {
	if kind != "geosite" && kind != "geoip" {
		return nil, 0, errors.New("укажите kind: geosite или geoip")
	}
	cfg := m.store.Get()
	rawURL := DefaultGeoSiteURL
	if kind == "geosite" && strings.TrimSpace(cfg.Settings.GeoSiteURL) != "" {
		rawURL = strings.TrimSpace(cfg.Settings.GeoSiteURL)
	}
	if kind == "geoip" {
		rawURL = DefaultGeoIPURL
		if strings.TrimSpace(cfg.Settings.GeoIPURL) != "" {
			rawURL = strings.TrimSpace(cfg.Settings.GeoIPURL)
		}
	}

	tmpDir := filepath.Dir(m.listCache.dir)
	_ = os.MkdirAll(tmpDir, 0o700)
	tmpFile, err := os.CreateTemp(tmpDir, ".tmp-"+kind+"-*.dat")
	if err != nil {
		return nil, 0, fmt.Errorf("create temp %s: %w", kind, err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	downloadTo := func(viaProxy bool) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "keenloom/1.0")
		resp, err := m.outboundHTTPClient(viaProxy).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if _, err := tmpFile.Seek(0, 0); err != nil {
			return err
		}
		if err := tmpFile.Truncate(0); err != nil {
			return err
		}
		const maxDatBytes = 64 << 20
		n, err := io.Copy(tmpFile, io.LimitReader(resp.Body, maxDatBytes+1))
		if err != nil {
			return err
		}
		if n > maxDatBytes {
			return errors.New("размер .dat превышает 64 МиБ")
		}
		return nil
	}

	dlErr := downloadTo(false)
	if dlErr != nil && m.isRunning() {
		if err2 := downloadTo(true); err2 == nil {
			dlErr = nil
		}
	}
	_ = tmpFile.Close()
	if dlErr != nil {
		return nil, 0, fmt.Errorf("загрузка %s.dat: %w", kind, dlErr)
	}

	return m.ProcessGeoDatFile(ctx, kind, tmpPath, extraTags)
}

// ProcessGeoDatFile потоково индексирует и нарезает выбранные теги из локального файла .dat.
func (m *Manager) ProcessGeoDatFile(ctx context.Context, kind, datPath string, extraTags []string) ([]GeoTagInfo, int, error) {
	m.listMu.Lock()
	defer m.listMu.Unlock()
	if kind != "geosite" && kind != "geoip" {
		return nil, 0, errors.New("укажите kind: geosite или geoip")
	}
	tags, err := ListGeoDatTags(datPath, kind)
	if err != nil {
		return nil, 0, err
	}
	if err := m.listCache.SaveGeoIndex(kind, tags); err != nil {
		return nil, 0, err
	}

	// Собираем теги, используемые в правилах + явно запрошенные
	cfg := m.store.Get()
	wantSet := map[string]bool{}
	for _, t := range extraTags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" {
			wantSet[t] = true
		}
	}
	for _, r := range cfg.Rules {
		for _, gt := range r.Match.GeoTags {
			if gt.Kind == kind && strings.TrimSpace(gt.Tag) != "" {
				wantSet[strings.ToLower(strings.TrimSpace(gt.Tag))] = true
			}
		}
	}
	wanted := mapKeysSorted(wantSet)
	maxCap := defaultGeoTagCap
	if readTotalMemMB() > 0 && readTotalMemMB() < 200 {
		maxCap = lowMemGeoTagCap
	}

	sliced := 0
	if len(wanted) > 0 {
		if len(wanted) > maxCap {
			return tags, 0, errors.New("слишком много категорий")
		}
		maxCap /= len(wanted)
		if kind == "geosite" {
			extracted, err := ExtractGeoSiteTags(datPath, wanted, maxCap)
			if err != nil {
				return tags, 0, err
			}
			for _, ext := range extracted {
				if ext.Truncated {
					return tags, 0, fmt.Errorf("категория %s превышает лимит памяти, уменьшите число категорий", ext.Tag)
				}
			}
			for _, ext := range extracted {
				if err := m.listCache.SaveGeoSiteTag(ext); err != nil {
					return tags, sliced, err
				}
				sliced++
			}
		} else {
			extracted, err := ExtractGeoIPTags(datPath, wanted, maxCap)
			if err != nil {
				return tags, 0, err
			}
			for _, ext := range extracted {
				if ext.Truncated {
					return tags, 0, fmt.Errorf("категория %s превышает лимит памяти, уменьшите число категорий", ext.Tag)
				}
			}
			for _, ext := range extracted {
				if err := m.listCache.SaveGeoIPTag(ext); err != nil {
					return tags, sliced, err
				}
				sliced++
			}
		}
	}

	if sliced > 0 {
		return tags, sliced, m.reapplyLatest(ctx)
	}
	return tags, sliced, nil
}

func (m *Manager) GeoIndex(kind string) []GeoTagInfo {
	return m.listCache.LoadGeoIndex(kind)
}

func (m *Manager) ProbeTargetDelay(ctx context.Context, targetTag string) (int, error) {
	if !m.isRunning() {
		return 0, errors.New("маршрутизация не запущена")
	}
	return m.clash.ProbeDelay(ctx, targetTag)
}

func (m *Manager) ActiveConnections(ctx context.Context) ([]LiveConnection, error) {
	if !m.isRunning() {
		return []LiveConnection{}, nil
	}
	return m.clash.ActiveConnections(ctx)
}

func (m *Manager) Snapshot(ctx context.Context) RouterSnapshot {
	return m.ndms.Snapshot(ctx)
}

func (m *Manager) Status() RuntimeStatus {
	cfg := m.store.Get()
	memMB := readTotalMemMB()
	recCore := RecommendedCoreForRAM(memMB)

	m.stateMu.RLock()
	st := RuntimeStatus{
		Enabled:         cfg.Enabled,
		State:           m.state,
		CaptureMode:     m.captureMode,
		ActiveCore:      m.activeCore,
		ActiveCoreVer:   m.activeCoreVer,
		RecommendedCore: recCore,
		RouterMemMB:     memMB,
		PID:             m.pid,
		DNSActive:       m.state == "running" && m.dnsActive,
		FirewallActive:  m.state == "running" && m.firewallActive,
		Conflicts:       append([]string(nil), m.conflicts...),
		Warnings:        append([]string(nil), m.warnings...),
		LastError:       m.lastError,
		StartedAt:       m.startedAt,
	}
	m.stateMu.RUnlock()

	if st.ActiveCore == "" {
		if cid, _, ver, err := m.resolveInstalledCore(cfg.CorePreference); err == nil {
			st.ActiveCore = cid
			st.ActiveCoreVer = ver
		} else if cfg.Enabled {
			st.State = "no_core"
		}
	}
	return st
}

func (m *Manager) Summary() components.RuntimeSummary {
	cfg := m.store.Get()
	st := m.Status()
	activeRules := 0
	for _, r := range cfg.Rules {
		if r.Enabled {
			activeRules++
		}
	}
	health := "idle"
	if st.State == "error" || st.State == "no_core" {
		health = "error"
	} else if st.State == "running" {
		health = "ok"
	}
	badge := ""
	if st.State == "running" {
		badge = fmt.Sprintf("%d правил", activeRules)
	}
	return components.RuntimeSummary{
		BadgeText:   badge,
		ActiveCount: activeRules,
		TotalCount:  len(cfg.Rules),
		Health:      health,
		Counts: map[string]int{
			"rules":         len(cfg.Rules),
			"activeRules":   activeRules,
			"connections":   len(cfg.Connections),
			"subscriptions": len(cfg.Subscriptions),
		},
	}
}

func (m *Manager) RunningProcesses() []components.ProcessRef {
	m.stateMu.RLock()
	pid := m.pid
	coreName := m.activeCore
	m.stateMu.RUnlock()
	if pid <= 0 {
		return nil
	}
	if coreName == "" {
		coreName = CoreFull
	}
	return []components.ProcessRef{{
		PID:       pid,
		Component: ModuleID,
		Role:      "router",
		Name:      coreName,
	}}
}

func (m *Manager) TailLogs(lines int) []string {
	if lines <= 0 {
		lines = 200
	}
	return m.ringLog.Tail(lines)
}

func (m *Manager) ClearLogs() error {
	return m.ringLog.Clear()
}

func (m *Manager) resolveInstalledCore(pref string) (coreID, binPath, version string, err error) {
	if m.pctx.Cores == nil {
		return "", "", "", errors.New("менеджер ядер не инициализирован")
	}
	order := []string{CoreFull, CoreLite}
	if pref == CoreLite {
		order = []string{CoreLite, CoreFull}
	}
	for _, id := range order {
		if m.pctx.Cores.HasBinary(id, "sing-box") {
			ver := ""
			for _, st := range m.pctx.Cores.ListStatusFor([]string{id}) {
				if st.Engine == id {
					ver = st.Version
				}
			}
			return id, m.pctx.Cores.BinaryPath(id, "sing-box"), ver, nil
		}
	}
	return "", "", "", errors.New("не установлено ядро маршрутизации (установите sing-box или sing-box-lite в Настройках → Компоненты)")
}

func (m *Manager) isRunning() bool {
	m.stateMu.RLock()
	defer m.stateMu.RUnlock()
	return m.state == "running"
}

func (m *Manager) setStateLocked(state, lastErr string, warnings []string) {
	m.stateMu.Lock()
	m.state = state
	m.lastError = lastErr
	m.warnings = warnings
	if state != "running" {
		m.startedAt = nil
		m.dnsActive = false
		m.firewallActive = false
	}
	m.stateMu.Unlock()
}

func (m *Manager) publishUpdate() {
	if m.pctx.PublishEvent != nil {
		m.pctx.PublishEvent("routing.state", m.Status())
	}
}

func (m *Manager) outboundHTTPClient(viaLocalProxy bool) *http.Client {
	if viaLocalProxy {
		proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", DefaultMixedPort))
		return &http.Client{
			Timeout:   25 * time.Second,
			Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		}
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func RecommendedCoreForRAM(memMB int) string {
	if memMB > 0 && memMB < 200 {
		return CoreLite
	}
	return CoreFull
}

func computeGoMemLimitMiB(custom int) int {
	if custom >= 32 {
		return custom
	}
	memMB := readTotalMemMB()
	if memMB <= 0 {
		return 96
	}
	if memMB < 200 {
		return 48
	}
	limit := memMB * 45 / 100
	if limit < 64 {
		limit = 64
	}
	if limit > 256 {
		limit = 256
	}
	return limit
}

func readTotalMemMB() int {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if kb, err := strconv.Atoi(fields[1]); err == nil && kb > 0 {
					return kb / 1024
				}
			}
		}
	}
	return 0
}

func detectCaptureMode() string {
	if runtime.GOOS != "linux" {
		return "hybrid"
	}
	raw, err := os.ReadFile("/proc/modules")
	if err != nil {
		return "redirect"
	}
	txt := string(raw)
	if strings.Contains(txt, "xt_TPROXY ") && strings.Contains(txt, "xt_socket ") {
		return "hybrid"
	}
	return "redirect"
}

// waitCoreReady ждёт готовности ядра через loopback Clash API (GET /version),
// не делая TCP-подключение к redirect-инбаунду (чтобы не вызывать самопетлю SO_ORIGINAL_DST).
func waitCoreReady(ctx context.Context, clashPort int, timeout time.Duration) error {
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/version", clashPort)
	client := &http.Client{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err == nil {
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("ядро не ответило на Clash API (порт %d) за %s", clashPort, timeout)
}

func hashFirewallPlan(p netctrl.RoutingFirewallPlan) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (m *Manager) reapplyLatest(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	cfg := m.store.Get()
	if !cfg.Enabled || !m.isRunning() {
		return nil
	}
	return m.applyLocked(ctx, cfg)
}

func refreshDue(last time.Time, hours int, now time.Time) bool {
	return hours > 0 && (last.IsZero() || now.Sub(last).Hours() >= float64(hours))
}

// Обновления выполняются последовательно, без параллельной распаковки больших баз.
func (m *Manager) refreshLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	attempts := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if !m.isRunning() {
				continue
			}
			cfg := m.store.Get()
			if !cfg.Enabled {
				continue
			}
			due := func(key string, last time.Time, hours int) bool {
				if !refreshDue(last, hours, now) || now.Sub(attempts[key]) < time.Hour {
					return false
				}
				attempts[key] = now
				return true
			}
			for _, sub := range cfg.Subscriptions {
				hours := sub.RefreshHours
				if hours == 0 {
					hours = cfg.Settings.AutoRefreshHours
				}
				var last time.Time
				if sub.LastUpdated != nil {
					last = *sub.LastUpdated
				}
				if sub.URL != "" && due("sub:"+sub.ID, last, hours) {
					if _, err := m.RefreshSubscription(ctx, sub.ID); err != nil {
						m.ringLog.Append("Не удалось обновить подписку " + sub.Name)
					}
				}
			}
			hours := cfg.Settings.AutoRefreshHours
			if refreshDue(attempts["lists"], hours, now) {
				attempts["lists"] = now
				_, errs := m.RefreshLists(ctx)
				for _, e := range errs {
					m.ringLog.Append(e)
				}
				kinds := map[string]bool{}
				for _, rule := range cfg.Rules {
					if rule.Enabled {
						for _, gt := range rule.Match.GeoTags {
							kinds[gt.Kind] = true
						}
					}
				}
				for kind := range kinds {
					if _, _, err := m.RefreshGeoData(ctx, kind, nil); err != nil {
						m.ringLog.Append("Ошибка обновления " + kind)
					}
				}
			}
		}
	}
}
