package instances

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/qwdtt"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

func (m *Manager) validateBinding(inst engines.Instance) error {
	if inst.Role != engines.RoleClient || strings.TrimSpace(inst.BindWAN) == "" {
		return nil
	}
	if m.cores == nil {
		return errors.New("не удалось проверить версию клиентского ядра")
	}
	return cores.RequireWANBinding(inst.Engine, m.cores.BinaryPath(inst.Engine, inst.Engine+"-client"))
}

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
		mode := strings.TrimSpace(inst.ActivationMode)
		if mode != "" && mode != engines.ActivationAlways && mode != engines.ActivationAuto {
			return fmt.Errorf("некорректный режим работы клиента: %q", mode)
		}
		if mode == engines.ActivationAuto && strings.TrimSpace(inst.BindWAN) == "" {
			return errors.New("для режима «Авто (при ограничениях)» выберите базовое подключение (WAN / модем)")
		}
		return m.validateBinding(inst)
	}

	cfg := parseServerNetCfg(inst)
	if cfg.UDPPort < 1 || cfg.UDPPort > 65535 {
		return fmt.Errorf("UDP порт должен быть в диапазоне 1..65535 (указано %d)", cfg.UDPPort)
	}
	if inst.Engine == "qwdtt" {
		mode := qwdtt.NormalizeServerMode(cfg.Mode)
		if (mode == qwdtt.ModeRaw || mode == qwdtt.ModeDual) && cfg.RawPort == 0 && cfg.UDPPort > 65535-qwdtt.OffsetRawPort {
			return errors.New("для qWDTT основной UDP порт должен быть не выше 65532 (порт +3 используется для RAW)")
		}
		if (mode == qwdtt.ModeWG || mode == qwdtt.ModeDual) && cfg.WGPort == 0 && cfg.UDPPort > 65535-qwdtt.OffsetWGPort {
			return errors.New("для qWDTT основной UDP порт должен быть не выше 65534 (порт +1 используется для WG)")
		}
		if (mode == qwdtt.ModeWG || mode == qwdtt.ModeDual) && cfg.DirectPort == 0 && cfg.UDPPort > 65535-qwdtt.OffsetDirect {
			return errors.New("для qWDTT основной UDP порт должен быть не выше 65533 (порт +2 используется для Direct)")
		}
		if cfg.WGPort < 0 || cfg.WGPort > 65535 {
			return fmt.Errorf("WG порт должен быть в диапазоне 1..65535 (указано %d)", cfg.WGPort)
		}
		if cfg.DirectPort < -1 || cfg.DirectPort > 65535 {
			return fmt.Errorf("Direct порт должен быть в диапазоне 1..65535 (указано %d)", cfg.DirectPort)
		}
		if cfg.RawPort < 0 || cfg.RawPort > 65535 {
			return fmt.Errorf("RAW порт должен быть в диапазоне 1..65535 (указано %d)", cfg.RawPort)
		}
		seenOwn := map[int]string{}
		for _, lp := range serverLabeledUDPPorts(inst) {
			if prev, dup := seenOwn[lp.port]; dup {
				return fmt.Errorf("для qWDTT порты %s и %s не должны совпадать (%d)", prev, lp.label, lp.port)
			}
			seenOwn[lp.port] = lp.label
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

	wantLabeledUDP := serverLabeledUDPPorts(inst)
	_, wantTCP := serverPorts(inst)

	// 1. Проверка пересечений с другими серверами keenloom.
	for _, other := range all {
		if other.ID == excludeID || other.Role != engines.RoleServer {
			continue
		}
		otherLabeledUDP := serverLabeledUDPPorts(other)
		_, otherTCP := serverPorts(other)
		for _, wp := range wantLabeledUDP {
			for _, op := range otherLabeledUDP {
				if wp.port == op.port {
					roleLabel := ""
					if op.label != "" {
						roleLabel = fmt.Sprintf(" (%s-порт)", op.label)
					}
					return fmt.Errorf("UDP порт %d уже занят сервером «%s»%s", wp.port, other.Name, roleLabel)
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
	// Исключаем порты, которые в данный момент держит сам редактируемый запущенный сервер
	// (включая локальные loopback-порты WG).
	ownRunningUDP := map[int]bool{}
	ownRunningTCP := map[int]bool{}
	if excludeID != "" {
		m.mu.Lock()
		if cur, ok := m.running[excludeID]; ok {
			if cur.fwRule != nil {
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
			for _, ip := range cur.internalUDPPorts {
				if ip > 0 {
					ownRunningUDP[ip] = true
				}
			}
		}
		m.mu.Unlock()
	}

	sysPorts := m.getSystemPorts()
	for _, wp := range wantLabeledUDP {
		if sysPorts.UDP[wp.port] && !ownRunningUDP[wp.port] {
			if wp.label != "" && wp.label != "DTLS" {
				return fmt.Errorf("UDP порт %d (%s-порт) уже занят другим процессом на роутере", wp.port, wp.label)
			}
			return fmt.Errorf("UDP порт %d уже занят другим процессом на роутере", wp.port)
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
