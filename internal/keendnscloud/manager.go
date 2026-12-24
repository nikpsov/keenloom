package keendnscloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	ModeOff    = "off"
	ModeAuto   = "auto"
	ModeAlways = "always"

	RouteOff      = "off"
	RouteDirect   = "direct"
	RouteTunnel   = "tunnel"
	RouteFallback = "fallback"
)

// Config — настройка направления облачного трафика KeenDNS через выбранный туннель.
type Config struct {
	Mode    string `json:"mode"` // "off", "auto", "always"
	Enabled bool   `json:"enabled"`
	Target  string `json:"target"` // exit:<id> или iface:<name>
}

// EffectiveMode возвращает нормализованный режим работы ("off", "auto", "always").
func (c Config) EffectiveMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case ModeOff:
		return ModeOff
	case ModeAuto:
		return ModeAuto
	case ModeAlways:
		return ModeAlways
	default:
		if c.Enabled {
			return ModeAuto
		}
		return ModeOff
	}
}

// Status — наблюдаемое состояние для Web UI.
type Status struct {
	Mode      string `json:"mode"`
	Enabled   bool   `json:"enabled"`
	Active    bool   `json:"active"`              // true — трафик сейчас идёт через туннель
	Route     string `json:"route"`               // "off", "direct", "tunnel", "fallback"
	DirectOK  *bool  `json:"directOk,omitempty"`  // результат последней проверки прямого канала
	TunnelOK  *bool  `json:"tunnelOk,omitempty"`  // результат последней проверки через туннель
	Reason    string `json:"reason,omitempty"`    // короткое пояснение текущего состояния
	Interface string `json:"interface,omitempty"` // фактический Linux-интерфейс ядра
	Addresses int    `json:"addresses"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Deps — внешние зависимости менеджера (подменяются в тестах).
type Deps struct {
	Run    func(ctx context.Context, stdin, name string, args ...string) error
	Output func(ctx context.Context, name string, args ...string) (string, error)
	// ResolveTarget переводит target (exit:<id> или iface:<name>) в Linux-имя интерфейса и флаг готовности.
	ResolveTarget func(target string) (iface string, usable bool)
	// ProbeDirect проверяет доступность облака Keenetic напрямую (в обход KL_KDNS).
	ProbeDirect func(ctx context.Context, addrs []string) bool
	// ProbeTunnel проверяет сквозную доступность облака через интерфейс туннеля (защита от «чёрной дыры»).
	ProbeTunnel func(ctx context.Context, iface string, addrs []string) bool
	// Relays возвращает адреса и домены реле из NDMS.
	Relays     func(ctx context.Context) ([]netip.Addr, []string, error)
	Lookup     func(ctx context.Context, host string) ([]netip.Addr, error)
	// ResetAgent будит coalagent при смене маршрута.
	ResetAgent func(ctx context.Context)
	// EnsureModules подгружает ядерные модули ip_set/xt_set перед применением правил.
	EnsureModules func(ctx context.Context)
	// HookPath — путь к хуку netfilter.d; пусто — хук не пишется (тесты / не-Linux).
	HookPath string
	Warn     func(msg string)
}

const (
	addrRefresh            = 10 * time.Minute
	tick                   = 10 * time.Second
	probeEvery             = 3 // тиков между TCP-пробами (30 с)
	verifyEvery            = 6 // тиков между полной сверкой правила и маршрута (60 с)
	directFailThreshold    = 2 // сбоев подряд напрямую до переключения на туннель
	directRecoverThreshold = 3 // успехов подряд напрямую до возврата с туннеля в режиме auto
	tunnelFailThreshold    = 2 // сбоев подряд туннеля до аварийного отката на WAN
)

var (
	ErrNoTarget     = errors.New("выберите туннель для облака KeenDNS")
	ErrBadInterface = errors.New("недопустимое имя интерфейса")
	ifaceNameRe     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,15}$`)
)

// ValidInterface проверяет, что имя безопасно как имя сетевого интерфейса ядра Linux.
func ValidInterface(name string) bool { return ifaceNameRe.MatchString(name) }

// InterfaceUsable проверяет, что интерфейс поднят, активен и имеет IPv4-адрес.
func InterfaceUsable(name string) bool {
	if !ValidInterface(name) {
		return false
	}
	i, err := net.InterfaceByName(name)
	if err != nil || i.Flags&net.FlagUp == 0 || i.Flags&net.FlagRunning == 0 {
		return false
	}
	addrs, _ := i.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return true
		}
	}
	return false
}

// DefaultRun выполняет системную команду с таймаутом 10 с и поиском бинарника в /opt/sbin.
func DefaultRun(ctx context.Context, stdin, name string, args ...string) error {
	bin := resolveBin(name)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	if stdin != "" {
		cmd.Stdin = bytes.NewBufferString(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) && name == "ipset" {
			return errors.New("не найден ipset — установите пакет: opkg install ipset")
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("%s: %s (%w)", name, msg, err)
		}
		return err
	}
	return nil
}

// DefaultOutput выполняет системную команду и возвращает stdout.
func DefaultOutput(ctx context.Context, name string, args ...string) (string, error) {
	bin := resolveBin(name)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, args...).Output()
	return string(out), err
}

func resolveBin(name string) string {
	for _, dir := range []string{"/opt/sbin", "/opt/bin", "/usr/sbin", "/sbin"} {
		p := dir + "/" + name
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return name
}

// Manager управляет правилами маршрутизации облачного трафика KeenDNS и следит за связностью.
type Manager struct {
	d Deps

	mu             sync.Mutex
	mode           string // ModeOff, ModeAuto, ModeAlways
	target         string // exit:<id> или iface:<name>
	installed      string // интерфейс, под который сейчас стоят правила; "" — не стоят
	cleaned        bool
	active         bool // true — маршрут в table 1096 активен (трафик идёт через туннель)
	route          string
	reason         string
	directOK       *bool
	tunnelOK       *bool
	directFails    int
	directSuccess  int
	tunnelFails    int
	wantTunnelAuto bool // решение гистерезиса в режиме auto
	addrs          []string
	updatedAt      time.Time
	lastErr        string
	ticks          int

	cacheMu    sync.Mutex
	lastRelays []netip.Addr
	lastNames  []string
	lastLookup map[string][]netip.Addr
}

func New(d Deps) *Manager {
	return &Manager{d: d, mode: ModeOff, route: RouteOff}
}

// Cleanup снимает все системные следы модуля (вызывается из keenloom -cleanup).
func Cleanup(ctx context.Context) {
	if runtime.GOOS != "linux" {
		return
	}
	m := New(Deps{
		Run:      DefaultRun,
		Output:   DefaultOutput,
		HookPath: DefaultHookPath,
	})
	m.Teardown(ctx)
}

func (m *Manager) ipt(ctx context.Context, args ...string) error {
	return m.d.Run(ctx, "", "iptables", append([]string{"-w"}, args...)...)
}

func (m *Manager) ip(ctx context.Context, args ...string) error {
	return m.d.Run(ctx, "", "ip", args...)
}

// Apply применяет или отключает маршрутизацию облака KeenDNS согласно cfg.
func (m *Manager) Apply(ctx context.Context, cfg Config) error {
	cfg.Target = strings.TrimSpace(cfg.Target)
	mode := cfg.EffectiveMode()
	if mode == ModeOff || cfg.Target == "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.mode = ModeOff
		m.target = cfg.Target
		m.route = RouteOff
		m.reason = ""
		m.directOK = nil
		m.tunnelOK = nil
		m.directFails, m.directSuccess, m.tunnelFails = 0, 0, 0
		m.wantTunnelAuto = false
		m.lastErr = ""
		if m.installed == "" && m.cleaned {
			return nil
		}
		hadActive := m.active
		m.teardownLocked(ctx)
		m.cleaned = true
		if hadActive {
			m.resetFlowsLocked(ctx)
		}
		return nil
	}

	if kind, name, ok := strings.Cut(cfg.Target, ":"); !ok || (kind != "exit" && kind != "iface") || name == "" {
		return ErrNoTarget
	} else if kind == "iface" && !ValidInterface(name) {
		return ErrBadInterface
	}

	if m.d.EnsureModules != nil {
		m.d.EnsureModules(ctx)
	}
	next := m.collect(ctx) // DNS и RCI без m.mu

	// Первичная проба прямого канала выполняется без m.mu.
	iface, usable := m.resolveTarget(cfg.Target)
	var directRes *bool
	if mode == ModeAuto && m.d.ProbeDirect != nil {
		ok := m.d.ProbeDirect(ctx, next)
		directRes = &ok
	}

	m.mu.Lock()
	m.mode = mode
	m.target = cfg.Target
	m.directFails, m.directSuccess, m.tunnelFails = 0, 0, 0
	if directRes != nil {
		m.directOK = directRes
		m.wantTunnelAuto = !*directRes
		if !*directRes {
			m.directFails = directFailThreshold
		} else {
			m.directSuccess = directRecoverThreshold
		}
	} else {
		m.directOK = nil
		m.wantTunnelAuto = false
	}
	m.tunnelOK = nil

	if err := m.applySetLocked(ctx, next); err != nil {
		m.mu.Unlock()
		return m.failLocked(err)
	}

	// Если планируем идти в туннель — сначала ставим маршрут в таблице 1096, затем пробим туннель.
	wantTunnel := m.mode == ModeAlways || (m.mode == ModeAuto && m.wantTunnelAuto)
	needProbe := wantTunnel && usable && iface != "" && m.d.ProbeTunnel != nil
	if needProbe {
		if err := m.ensureProbeRouteLocked(ctx, iface); err != nil {
			m.mu.Unlock()
			return m.failLocked(err)
		}
	}
	m.mu.Unlock()

	var tunnelRes *bool
	if needProbe {
		ok := m.d.ProbeTunnel(ctx, iface, next)
		tunnelRes = &ok
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if tunnelRes != nil {
		m.tunnelOK = tunnelRes
		if !*tunnelRes {
			m.tunnelFails = tunnelFailThreshold
			// Проба не прошла — сразу убираем временный маршрут из таблицы 1096.
			_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
		}
	}

	if err := m.reconcileLocked(ctx, iface, usable, true); err != nil {
		return m.failLocked(err)
	}
	m.cleaned = true
	m.lastErr = ""
	return nil
}

// ensureProbeRouteLocked поднимает правило 1096 и маршрут в таблице 1096 на время пробы,
// чтобы DefaultProbeTunnel с SO_MARK=Mark работал даже для туннелей без default в main.
func (m *Manager) ensureProbeRouteLocked(ctx context.Context, iface string) error {
	if err := m.ensureRuleLocked(ctx); err != nil {
		return err
	}
	return m.ip(ctx, "-4", "route", "replace", "default", "dev", iface, "table", Table)
}

func (m *Manager) failLocked(err error) error {
	m.lastErr = err.Error()
	return err
}

func (m *Manager) resolveTarget(target string) (string, bool) {
	if target == "" {
		return "", false
	}
	if m.d.ResolveTarget != nil {
		iface, usable := m.d.ResolveTarget(target)
		if iface != "" && !ValidInterface(iface) {
			return "", false
		}
		return iface, usable
	}
	if kind, name, ok := strings.Cut(target, ":"); ok && kind == "iface" && ValidInterface(name) {
		return name, InterfaceUsable(name)
	}
	return "", false
}

// Shutdown безопасно снимает правила при остановке службы (S99keenloom stop),
// чтобы правила и ipset не оставались без наблюдателя.
func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.installed == "" && !m.active && len(m.addrs) == 0 {
		return
	}
	hadActive := m.active
	m.teardownLocked(ctx)
	m.mode = ModeOff
	m.route = RouteOff
	m.reason = ""
	m.addrs = nil
	if hadActive {
		m.resetFlowsLocked(ctx)
	}
}

// Teardown полностью снимает правила, маршрут, ipset и хук netfilter.d.
func (m *Manager) Teardown(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = ModeOff
	m.route = RouteOff
	m.teardownLocked(ctx)
}

func (m *Manager) reconcileLocked(ctx context.Context, iface string, usable bool, force bool) error {
	wantTunnel := m.mode == ModeAlways || (m.mode == ModeAuto && m.wantTunnelAuto)
	tunnelHealthy := usable && iface != "" && (m.tunnelOK == nil || m.tunnelFails < tunnelFailThreshold)

	if !wantTunnel {
		// Режим auto, прямой канал доступен — туннель держим в резерве, маршрут не ставим.
		if m.installed != "" && m.active {
			_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
			m.active = false
			m.resetFlowsLocked(ctx)
		}
		m.route = RouteDirect
		m.reason = "Прямой доступ к облаку работает; туннель в резерве"
		return nil
	}

	if iface == "" || !usable {
		if m.installed != "" && m.active {
			_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
			m.active = false
			m.resetFlowsLocked(ctx)
		}
		m.route = RouteFallback
		m.reason = "Туннель неактивен — используется основной канал"
		return nil
	}

	if !tunnelHealthy {
		if m.installed != "" && m.active {
			_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
			m.active = false
			m.resetFlowsLocked(ctx)
		}
		m.route = RouteFallback
		m.reason = "Туннель не отвечает — используется основной канал"
		return nil
	}

	if m.installed != iface {
		if err := m.installLocked(ctx, iface, true); err != nil {
			return err
		}
		force = true
	}
	m.syncRouteLocked(ctx, iface, true, force)
	if m.active {
		m.route = RouteTunnel
		if m.mode == ModeAuto {
			m.reason = "Прямой доступ недоступен — трафик идёт через туннель"
		} else {
			m.reason = "Трафик облака идёт через туннель"
		}
	} else {
		m.route = RouteFallback
		m.reason = "Не удалось применить маршрут — используется основной канал"
	}
	return nil
}

func (m *Manager) installLocked(ctx context.Context, iface string, usable bool) error {
	if m.installed == "" && m.d.HookPath != "" {
		if cur, err := os.ReadFile(m.d.HookPath); err == nil && string(cur) == hookScript(iface) {
			m.installed = iface
			m.active = usable
		}
	}
	if m.installed != iface {
		_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
		m.installed, m.active = "", false
	}
	for _, table := range []string{"mangle", "nat"} {
		for _, j := range jumps {
			if j.table != table {
				continue
			}
			chain := j.args[1]
			_ = m.ipt(ctx, "-t", table, "-N", chain)
			if err := m.ipt(ctx, "-t", table, "-F", chain); err != nil {
				return err
			}
			for _, r := range rules(iface) {
				if r.table == table && r.chain == chain {
					if err := m.ipt(ctx, append([]string{"-t", table, "-A", chain}, r.args...)...); err != nil {
						return err
					}
				}
			}
			if m.ipt(ctx, append([]string{"-t", table, "-C", j.chain}, j.args...)...) != nil {
				if err := m.ipt(ctx, append([]string{"-t", table, "-I", j.chain, "1"}, j.args...)...); err != nil {
					return err
				}
			}
		}
	}
	if err := m.ensureRuleLocked(ctx); err != nil {
		return err
	}
	if m.d.HookPath != "" {
		if err := config.WriteFileAtomicIfChanged(m.d.HookPath, []byte(hookScript(iface)), 0o755); err != nil {
			return fmt.Errorf("хук netfilter: %w", err)
		}
	}
	m.installed = iface
	return nil
}

func (m *Manager) ensureRuleLocked(ctx context.Context) error {
	if m.d.Output != nil {
		if out, err := m.d.Output(ctx, "ip", "-4", "rule", "show", "pref", Priority); err == nil &&
			strings.Count(out, "lookup "+Table) == 1 {
			return nil
		}
	}
	for range 8 {
		if m.ip(ctx, "-4", "rule", "del", "pref", Priority, "fwmark", markMatch, "lookup", Table) != nil {
			break
		}
	}
	return m.ip(ctx, "-4", "rule", "add", "pref", Priority, "fwmark", markMatch, "lookup", Table)
}

func (m *Manager) teardownLocked(ctx context.Context) {
	if m.d.HookPath != "" {
		_ = os.Remove(m.d.HookPath)
	}
	for _, j := range jumps {
		for range 8 {
			if m.ipt(ctx, append([]string{"-t", j.table, "-D", j.chain}, j.args...)...) != nil {
				break
			}
		}
		_ = m.ipt(ctx, "-t", j.table, "-F", j.args[1])
		_ = m.ipt(ctx, "-t", j.table, "-X", j.args[1])
	}
	for range 8 {
		if m.ip(ctx, "-4", "rule", "del", "pref", Priority, "fwmark", markMatch, "lookup", Table) != nil {
			break
		}
	}
	_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
	_ = m.d.Run(ctx, "", "ipset", "destroy", SetName)
	m.installed, m.active = "", false
}

func (m *Manager) syncRouteLocked(ctx context.Context, iface string, up bool, force bool) {
	if iface == "" || m.installed != iface {
		return
	}
	verify := force || m.ticks%verifyEvery == 0
	if up && (verify || !m.active) {
		if err := m.ip(ctx, "-4", "route", "replace", "default", "dev", iface, "table", Table); err != nil {
			up = false
		}
	}
	if !up && (verify || m.active) {
		_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
	}
	if verify {
		if err := m.ensureRuleLocked(ctx); err != nil && m.d.Warn != nil {
			m.d.Warn("правило маршрутизации: " + err.Error())
		}
	}
	if up != m.active {
		m.active = up
		m.resetFlowsLocked(ctx)
	}
}

func (m *Manager) resetFlowsLocked(ctx context.Context) {
	for _, a := range m.addrs {
		if p, err := netip.ParsePrefix(a); err == nil {
			_ = m.d.Run(ctx, "", "conntrack", "-D", "-d", p.Addr().String(), "--mask-dst", prefixMask(p.Bits()).String())
		} else {
			_ = m.d.Run(ctx, "", "conntrack", "-D", "-d", a)
		}
	}
	if m.d.ResetAgent != nil {
		m.d.ResetAgent(ctx)
	}
}

func prefixMask(bits int) netip.Addr {
	v := ^uint32(0) << (32 - bits)
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

func (m *Manager) collect(ctx context.Context) []string {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.d.Relays != nil {
		if addrs, names, err := m.d.Relays(ctx); err == nil {
			m.lastRelays, m.lastNames = addrs, names
		}
	}
	extra := slices.Clone(m.lastRelays)
	hosts := append(slices.Clone(baseDomains), m.lastNames...)
	next := make(map[string][]netip.Addr, len(hosts))
	for _, h := range hosts {
		next[h] = m.lastLookup[h]
		if m.d.Lookup != nil {
			lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if ips, err := m.d.Lookup(lctx, h); err == nil {
				next[h] = ips
			}
			cancel()
		}
		extra = append(extra, next[h]...)
	}
	m.lastLookup = next
	return buildAddresses(extra)
}

func (m *Manager) applySetLocked(ctx context.Context, next []string) error {
	if slices.Equal(next, m.addrs) && m.installed != "" {
		m.updatedAt = time.Now()
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "create %s hash:net -exist\nflush %s\n", stagingSet, stagingSet)
	for _, a := range next {
		fmt.Fprintf(&b, "add %s %s\n", stagingSet, a)
	}
	if err := m.d.Run(ctx, b.String(), "ipset", "restore", "-exist"); err != nil {
		return fmt.Errorf("ipset: %w", err)
	}
	_ = m.d.Run(ctx, "", "ipset", "create", SetName, "hash:net", "-exist")
	if err := m.d.Run(ctx, "", "ipset", "swap", stagingSet, SetName); err != nil {
		return fmt.Errorf("ipset swap: %w", err)
	}
	_ = m.d.Run(ctx, "", "ipset", "destroy", stagingSet)
	m.addrs, m.updatedAt = next, time.Now()
	return nil
}

// Run периодически проверяет интерфейс (10 с), связность (30 с) и обновляет адреса облака (10 мин).
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	lastRefresh := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var next []string
		if time.Since(lastRefresh) >= addrRefresh && m.Status().Enabled {
			lastRefresh = time.Now()
			next = m.collect(ctx)
		}
		m.step(ctx, next)
	}
}

func (m *Manager) step(ctx context.Context, next []string) {
	m.mu.Lock()
	mode := m.mode
	target := m.target
	addrs := slices.Clone(m.addrs)
	if mode == ModeOff {
		m.mu.Unlock()
		return
	}
	m.ticks++
	doProbe := m.ticks%probeEvery == 0
	m.mu.Unlock()

	iface, usable := m.resolveTarget(target)

	var directRes, tunnelRes *bool
	if doProbe {
		if mode == ModeAuto && m.d.ProbeDirect != nil {
			ok := m.d.ProbeDirect(ctx, addrs)
			directRes = &ok
		}
		if usable && iface != "" && m.d.ProbeTunnel != nil {
			m.mu.Lock()
			wasActive := m.active
			if !wasActive {
				_ = m.ensureProbeRouteLocked(ctx, iface)
			}
			m.mu.Unlock()
			ok := m.d.ProbeTunnel(ctx, iface, addrs)
			tunnelRes = &ok
			if !wasActive && !ok {
				m.mu.Lock()
				if !m.active {
					_ = m.ip(ctx, "-4", "route", "flush", "table", Table)
				}
				m.mu.Unlock()
			}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mode == ModeOff || m.target != target {
		return
	}
	if next != nil {
		if err := m.applySetLocked(ctx, next); err != nil {
			m.lastErr = err.Error()
			if m.d.Warn != nil {
				m.d.Warn(err.Error())
			}
		}
	}

	if directRes != nil {
		m.directOK = directRes
		if *directRes {
			m.directFails = 0
			m.directSuccess++
			if m.directSuccess >= directRecoverThreshold {
				m.wantTunnelAuto = false
			}
		} else {
			m.directSuccess = 0
			m.directFails++
			if m.directFails >= directFailThreshold {
				m.wantTunnelAuto = true
			}
		}
	}

	if tunnelRes != nil {
		m.tunnelOK = tunnelRes
		if *tunnelRes {
			m.tunnelFails = 0
		} else {
			m.tunnelFails++
		}
	} else if !usable || iface == "" {
		m.tunnelOK = nil
		m.tunnelFails = 0
	}

	if err := m.reconcileLocked(ctx, iface, usable, false); err != nil {
		m.lastErr = err.Error()
		if m.d.Warn != nil {
			m.d.Warn(err.Error())
		}
		return
	}
	m.lastErr = ""
}

// Status возвращает текущее состояние модуля.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	var dOK, tOK *bool
	if m.directOK != nil {
		v := *m.directOK
		dOK = &v
	}
	if m.tunnelOK != nil {
		v := *m.tunnelOK
		tOK = &v
	}
	s := Status{
		Mode:      m.mode,
		Enabled:   m.mode != ModeOff,
		Active:    m.active,
		Route:     m.route,
		DirectOK:  dOK,
		TunnelOK:  tOK,
		Reason:    m.reason,
		Interface: m.installed,
		Addresses: len(m.addrs),
		Error:     m.lastErr,
	}
	if !m.updatedAt.IsZero() {
		s.UpdatedAt = m.updatedAt.Unix()
	}
	return s
}
