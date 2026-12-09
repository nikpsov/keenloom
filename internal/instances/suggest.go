package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	goRuntime "runtime"
	"strings"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

// ServerSuggestion — гарантированно свободные параметры для создания нового сервера.
type ServerSuggestion struct {
	Name           string `json:"name"`
	Engine         string `json:"engine"`
	UDPPort        int    `json:"udpPort"`
	RawPort        int    `json:"rawPort,omitempty"`  // для qwdtt: UDPPort + 1
	BindPort       int    `json:"bindPort,omitempty"` // для mrtt: по умолчанию = UDPPort (если свободен по TCP)
	Subnet         string `json:"subnet"`
	DefaultWorkers int    `json:"defaultWorkers"`
	ExternalHost   string `json:"externalHost,omitempty"`
}

type parsedServerNetCfg struct {
	ExternalHost string `json:"externalHost"`
	UDPPort      int    `json:"udpPort"`
	RawPort      int    `json:"rawPort"`
	BindPort     int    `json:"bindPort"`
	Subnet       string `json:"subnet"`
}

func parseServerNetCfg(inst engines.Instance) parsedServerNetCfg {
	var cfg parsedServerNetCfg
	_ = json.Unmarshal(inst.Config, &cfg)
	if cfg.UDPPort == 0 {
		if inst.Engine == "qwdtt" {
			cfg.UDPPort = 56100
		} else {
			cfg.UDPPort = 56000
		}
	}
	return cfg
}

// serverPorts возвращает все UDP и TCP порты, которые резервирует серверный инстанс.
func serverPorts(inst engines.Instance) (udpPorts []int, tcpPorts []int) {
	if inst.Role != engines.RoleServer {
		return nil, nil
	}
	cfg := parseServerNetCfg(inst)
	if cfg.UDPPort > 0 {
		udpPorts = append(udpPorts, cfg.UDPPort)
		if inst.Engine == "qwdtt" {
			rawPort := cfg.RawPort
			if rawPort <= 0 && cfg.UDPPort < 65535 {
				rawPort = cfg.UDPPort + 1
			}
			if rawPort > 0 && rawPort != cfg.UDPPort {
				udpPorts = append(udpPorts, rawPort)
			}
		}
	}
	if inst.Engine == "mrtt" && cfg.BindPort > 0 {
		tcpPorts = append(tcpPorts, cfg.BindPort)
	}
	return udpPorts, tcpPorts
}

func (m *Manager) getSystemPorts() netctrl.UsedPorts {
	if m.scanPortsFn != nil {
		return m.scanPortsFn()
	}
	return netctrl.ScanSystemPorts()
}

func (m *Manager) getRouterSubnets(ctx context.Context) []ndms.IfaceSubnet {
	if m.listSubnetsFn != nil {
		list, err := m.listSubnetsFn(ctx)
		if err == nil {
			return list
		}
		return nil
	}
	if m.opkgTun == nil {
		return nil
	}
	list, err := m.opkgTun.ListInterfaceSubnets(ctx)
	if err != nil {
		return nil
	}
	return list
}

// Suggest подбирает свободные имя, порты, подсеть и внешний хост для нового сервера.
func (m *Manager) Suggest(ctx context.Context, engine string) ServerSuggestion {
	engine = strings.ToLower(strings.TrimSpace(engine))
	if engine != "qwdtt" {
		engine = "mrtt"
	}

	existing := m.store.List()
	sysPorts := m.getSystemPorts()
	routerSubnets := m.getRouterSubnets(ctx)

	usedNames := make(map[string]bool, len(existing))
	usedUDP := make(map[int]bool, len(sysPorts.UDP)+len(existing)*2)
	usedTCP := make(map[int]bool, len(sysPorts.TCP)+len(existing))
	for p := range sysPorts.UDP {
		usedUDP[p] = true
	}
	for p := range sysPorts.TCP {
		usedTCP[p] = true
	}

	var usedSubnets []string
	for _, s := range routerSubnets {
		if s.CIDR != "" {
			usedSubnets = append(usedSubnets, s.CIDR)
		}
	}

	var reusedHost string
	for _, inst := range existing {
		usedNames[strings.ToLower(strings.TrimSpace(inst.Name))] = true
		if inst.Role != engines.RoleServer {
			continue
		}
		up, tp := serverPorts(inst)
		for _, p := range up {
			usedUDP[p] = true
		}
		for _, p := range tp {
			usedTCP[p] = true
		}
		cfg := parseServerNetCfg(inst)
		if cfg.Subnet != "" {
			usedSubnets = append(usedSubnets, cfg.Subnet)
		}
		if reusedHost == "" && strings.TrimSpace(cfg.ExternalHost) != "" {
			reusedHost = strings.TrimSpace(cfg.ExternalHost)
		}
	}

	// 1. Уникальное имя: server-mrtt, server-mrtt-2, ... / server-qwdtt, server-qwdtt-2, ...
	baseName := "server-" + engine
	name := baseName
	for i := 2; usedNames[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s-%d", baseName, i)
	}

	// 2. Свободные порты (стартуем с 56100, чтобы минимизировать пересечения с дефолтами 56000-56003 awg-manager).
	udpPort := 0
	bindPort := 0
	rawPort := 0
	if engine == "qwdtt" {
		// Нужна свободная смежная пара UDP: p (DTLS/ping) и p+1 (RAW).
		udpPort = findFreeUDPBlock(usedUDP, 56100, 2, 10)
		if udpPort == 0 {
			udpPort = findFreeUDPBlock(usedUDP, 56100, 2, 1)
		}
		if udpPort == 0 {
			udpPort = 56100
		}
		rawPort = udpPort + 1
	} else {
		// Для MRTT: ищем порт, свободный по UDP (желательно сразу свободный и по TCP, чтобы UDP == TCP).
		udpPort = findFreeMRTTPort(usedUDP, usedTCP, 56100, 10)
		if udpPort == 0 {
			udpPort = findFreeUDPBlock(usedUDP, 56100, 1, 1)
		}
		if udpPort == 0 {
			udpPort = 56100
		}
		if !usedTCP[udpPort] {
			bindPort = udpPort
		} else {
			bindPort = findFreePort(usedTCP, udpPort+2)
			if bindPort == 0 {
				bindPort = udpPort + 2
			}
		}
	}

	// 3. Свободная подсеть из единого диапазона 10.77.66.1/24 .. 10.77.250.1/24.
	subnet := "10.77.66.1/24"
	for third := 66; third <= 250; third++ {
		cand := fmt.Sprintf("10.77.%d.1/24", third)
		conflict := false
		for _, used := range usedSubnets {
			if netctrl.CIDRsOverlap(cand, used) {
				conflict = true
				break
			}
		}
		if !conflict {
			subnet = cand
			break
		}
	}

	arch := goRuntime.GOARCH
	if m.cores != nil && m.cores.Arch() != "" {
		arch = m.cores.Arch()
	}

	return ServerSuggestion{
		Name:           name,
		Engine:         engine,
		UDPPort:        udpPort,
		RawPort:        rawPort,
		BindPort:       bindPort,
		Subnet:         subnet,
		DefaultWorkers: engines.DefaultWorkers(arch),
		ExternalHost:   reusedHost,
	}
}

func findFreeUDPBlock(used map[int]bool, start, width, step int) int {
	for p := start; p <= 65000-width; p += step {
		ok := true
		for i := 0; i < width; i++ {
			if used[p+i] {
				ok = false
				break
			}
		}
		if ok {
			return p
		}
	}
	return 0
}

func findFreeMRTTPort(usedUDP, usedTCP map[int]bool, start, step int) int {
	for p := start; p <= 65000; p += step {
		if !usedUDP[p] && !usedTCP[p] {
			return p
		}
	}
	for p := start; p <= 65000; p += step {
		if !usedUDP[p] {
			return p
		}
	}
	return 0
}

func findFreePort(used map[int]bool, start int) int {
	for p := start; p <= 65000; p++ {
		if !used[p] {
			return p
		}
	}
	return 0
}

// validateInstance проверяет уникальность имени и отсутствие конфликтов портов/подсетей
// как с другими инстансами keenloom, так и с системой/роутером (awg-manager, LAN, WG и др.).
func (m *Manager) validateInstance(ctx context.Context, inst engines.Instance, excludeID string) error {
	name := strings.TrimSpace(inst.Name)
	if name == "" {
		return errors.New("укажите название туннеля")
	}

	all := m.store.List()
	for _, other := range all {
		if other.ID == excludeID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(other.Name), name) {
			return fmt.Errorf("туннель с именем «%s» уже существует", name)
		}
	}

	if inst.Role != engines.RoleServer {
		return nil
	}

	cfg := parseServerNetCfg(inst)
	if cfg.UDPPort < 1 || cfg.UDPPort > 65535 {
		return fmt.Errorf("UDP порт должен быть в диапазоне 1..65535 (указано %d)", cfg.UDPPort)
	}
	if inst.Engine == "qwdtt" {
		if cfg.RawPort == 0 && cfg.UDPPort >= 65535 {
			return errors.New("для qWDTT основной UDP порт должен быть не выше 65534 (порт +1 используется для RAW)")
		}
		if cfg.RawPort < 0 || cfg.RawPort > 65535 {
			return fmt.Errorf("RAW порт должен быть в диапазоне 1..65535 (указано %d)", cfg.RawPort)
		}
		if cfg.RawPort > 0 && cfg.RawPort == cfg.UDPPort {
			return errors.New("для qWDTT RAW порт должен отличаться от основного UDP порта")
		}
	}
	if inst.Engine == "mrtt" && (cfg.BindPort < 0 || cfg.BindPort > 65535) {
		return fmt.Errorf("TCP порт привязки должен быть в диапазоне 0..65535 (указано %d)", cfg.BindPort)
	}
	if strings.TrimSpace(cfg.Subnet) == "" {
		return errors.New("укажите подсеть сервера (например 10.77.66.1/24)")
	}
	netCIDR, err := netctrl.ValidateServerSubnet(cfg.Subnet)
	if err != nil {
		return err
	}

	wantUDP, wantTCP := serverPorts(inst)

	// 1. Проверка пересечений с другими серверами keenloom.
	for _, other := range all {
		if other.ID == excludeID || other.Role != engines.RoleServer {
			continue
		}
		otherUDP, otherTCP := serverPorts(other)
		for _, wp := range wantUDP {
			for idx, op := range otherUDP {
				if wp == op {
					roleLabel := ""
					if other.Engine == "qwdtt" && idx == 1 {
						roleLabel = " (RAW-порт)"
					}
					return fmt.Errorf("UDP порт %d уже занят сервером «%s»%s", wp, other.Name, roleLabel)
				}
			}
		}
		for _, wp := range wantTCP {
			for _, op := range otherTCP {
				if wp == op {
					return fmt.Errorf("TCP порт %d уже занят сервером «%s»", wp, other.Name)
				}
			}
		}
		otherCfg := parseServerNetCfg(other)
		if otherCfg.Subnet != "" && netctrl.CIDRsOverlap(cfg.Subnet, otherCfg.Subnet) {
			return fmt.Errorf("подсеть %s пересекается с сервером «%s» (%s)", netCIDR, other.Name, otherCfg.Subnet)
		}
	}

	// 2. Проверка занятости портов другими процессами ОС (например awg-manager).
	// Исключаем порты, которые в данный момент держит сам редактируемый запущенный сервер.
	ownRunningUDP := map[int]bool{}
	ownRunningTCP := map[int]bool{}
	if excludeID != "" {
		m.mu.Lock()
		if cur, ok := m.running[excludeID]; ok && cur.fwRule != nil {
			if cur.fwRule.UDPPort > 0 {
				ownRunningUDP[cur.fwRule.UDPPort] = true
			}
			for _, ep := range cur.fwRule.ExtraUDPPorts {
				ownRunningUDP[ep] = true
			}
			if cur.fwRule.TCPPort > 0 {
				ownRunningTCP[cur.fwRule.TCPPort] = true
			}
		}
		m.mu.Unlock()
	}

	sysPorts := m.getSystemPorts()
	for idx, wp := range wantUDP {
		if sysPorts.UDP[wp] && !ownRunningUDP[wp] {
			if inst.Engine == "qwdtt" && idx == 1 {
				return fmt.Errorf("UDP порт %d (RAW-порт = основной + 1) уже занят другим процессом на роутере", wp)
			}
			return fmt.Errorf("UDP порт %d уже занят другим процессом на роутере", wp)
		}
	}
	for _, wp := range wantTCP {
		if sysPorts.TCP[wp] && !ownRunningTCP[wp] {
			return fmt.Errorf("TCP порт %d уже занят другим процессом на роутере", wp)
		}
	}

	// 3. Проверка пересечения подсети с интерфейсами роутера в NDMS (LAN, WG, OpkgTun других пакетов).
	ownIface := strings.TrimSpace(inst.NDMSIface)
	for _, rsub := range m.getRouterSubnets(ctx) {
		if ownIface != "" && strings.EqualFold(rsub.Name, ownIface) {
			continue
		}
		if netctrl.CIDRsOverlap(cfg.Subnet, rsub.CIDR) {
			desc := rsub.Name
			if rsub.Description != "" {
				desc += " — " + rsub.Description
			}
			return fmt.Errorf("подсеть %s пересекается с интерфейсом роутера %s (%s)", netCIDR, desc, rsub.CIDR)
		}
	}

	return nil
}
