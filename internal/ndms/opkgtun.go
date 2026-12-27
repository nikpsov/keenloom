package ndms

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"time"
)

type PolicyInfo struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Interfaces  []string `json:"interfaces"`
}

type WANInfo struct {
	ID          string   `json:"id"`
	Description string   `json:"description,omitempty"`
	SystemName  string   `json:"systemName"`
	Address     string   `json:"address"`
	Gateway     string   `json:"gateway,omitempty"`
	DNS         []string `json:"dns,omitempty"`
	Connected   bool     `json:"connected"`
	DefaultGW   bool     `json:"defaultGw,omitempty"`
	Type        string   `json:"type,omitempty"`
}

type IfaceSubnet struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CIDR        string `json:"cidr"`
}

type OpkgTunSpec struct {
	Name          string   // "OpkgTun2"
	Description   string   // max 256 UTF-8 bytes
	IP            string   // "10.75.0.14"
	Mask          string   // "255.255.255.255" или "255.255.255.0"
	MTU           int      // 1300
	Public        bool     // true = выход в политиках Keenetic
	IPGlobal      bool     // true = ip global auto
	PermitAll     bool     // true = ACL _WEBADMIN_<Name>
	EnableNAT     bool     // true = ip nat <Name> (для серверных интерфейсов)
	HotspotPolicy string   // политика маршрутизации для серверного интерфейса (ip hotspot policy <Name> <Policy>)
	Policies      []string // ["Policy0", ...]
}

// MaxOpkgTunIndex возвращает аппаратный потолок индексов OpkgTun на KeeneticOS 5.x.
func MaxOpkgTunIndex(arch string) int {
	a := strings.ToLower(arch)
	if strings.Contains(a, "mips") {
		return 16
	}
	return 49
}

// OpkgTunKernelName преобразует NDMS-имя OpkgTun3 в Linux-имя opkgtun3.
func OpkgTunKernelName(ndmsName string) string {
	return strings.ToLower(strings.TrimSpace(ndmsName))
}

type OpkgTunManager struct {
	routeErrors routeHistory
	rci         *Client
	isHeldFunc  func(kernelName string) bool
}

func NewOpkgTunManager(rci *Client, isHeldFunc func(string) bool) *OpkgTunManager {
	return &OpkgTunManager{rci: rci, isHeldFunc: isHeldFunc}
}

// ListInterfaces запрашивает целиком /show/interface/ (никогда не делаем point-read!).
func (m *OpkgTunManager) ListInterfaces(ctx context.Context) (map[string]map[string]any, error) {
	var res map[string]map[string]any
	if err := m.rci.Get(ctx, "/show/interface/", &res); err != nil {
		return nil, err
	}
	return res, nil
}

// PreferredOpkgTunStart — начальный индекс для выделения OpkgTun,
// чтобы оставить 0..4 сторонним скриптам с жёстко зашитыми именами (например awg-manager).
const PreferredOpkgTunStart = 5

// AllocateFree выбирает первый свободный OpkgTunN, не занятый ни в NDMS, ни другим процессом.
// Сначала ищет в диапазоне 5..maxIdx, при исчерпании — откатывается к 0..4.
func (m *OpkgTunManager) AllocateFree(ctx context.Context, arch string, extraReserved map[string]bool) (string, error) {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return "", err
	}
	maxIdx := MaxOpkgTunIndex(arch)
	tryRange := func(from, to int) (string, bool) {
		for i := from; i <= to; i++ {
			name := fmt.Sprintf("OpkgTun%d", i)
			if _, exists := ifaces[name]; exists {
				continue
			}
			if extraReserved[name] {
				continue
			}
			if m.isHeldFunc != nil && m.isHeldFunc(OpkgTunKernelName(name)) {
				continue
			}
			return name, true
		}
		return "", false
	}
	if start := PreferredOpkgTunStart; start <= maxIdx {
		if name, ok := tryRange(start, maxIdx); ok {
			return name, nil
		}
		if name, ok := tryRange(0, start-1); ok {
			return name, nil
		}
	} else if name, ok := tryRange(0, maxIdx); ok {
		return name, nil
	}
	return "", fmt.Errorf("нет свободных слотов OpkgTun (лимит 0..%d)", maxIdx)
}

// EnsureCreated гарантирует существование интерфейса OpkgTunN в NDMS
// (создаёт kernel TUN opkgtunN силами NDMS) до открытия /dev/net/tun процессом.
//
// Новый интерфейс сразу создаётся с описанием desc (маркер владения keenloom). Если интерфейс с таким
// именем уже есть, но его описание не содержит префикса keenloom — возвращается ErrForeignInterface.
func (m *OpkgTunManager) EnsureCreated(ctx context.Context, name, desc string) error {
	exists, owned, err := m.ifaceOwnership(ctx, name)
	if err != nil {
		return err
	}
	if exists {
		if !owned {
			return fmt.Errorf("%s: %w", name, ErrForeignInterface)
		}
		return nil
	}
	if err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"description": truncateUTF8(desc, 256)}},
	}, nil); err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	return m.waitInterface(ctx, name)
}

// EnsureUp создаёт (если отсутствует) и настраивает OpkgTunN через RCI.
func (m *OpkgTunManager) EnsureUp(ctx context.Context, spec OpkgTunSpec) error {
	if err := m.EnsureCreated(ctx, spec.Name, spec.Description); err != nil {
		return err
	}

	desc := truncateUTF8(spec.Description, 256)
	secLevel := map[string]any{"private": true}
	if spec.Public {
		secLevel = map[string]any{"public": true}
	}

	ifaceCfg := map[string]any{
		"description":    desc,
		"security-level": secLevel,
		"up":             true,
	}
	ipCfg := map[string]any{}
	if spec.IPGlobal {
		ipCfg["global"] = map[string]any{"auto": true}
	}
	if spec.IP != "" && spec.Mask != "" {
		ipCfg["address"] = map[string]any{"address": spec.IP, "mask": spec.Mask}
	}
	if spec.MTU > 0 {
		ipCfg["mtu"] = spec.MTU
		ipCfg["tcp"] = map[string]any{"adjust-mss": map[string]any{"pmtu": true}}
	}
	if len(ipCfg) > 0 {
		ifaceCfg["ip"] = ipCfg
	}

	if err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{spec.Name: ifaceCfg},
	}, nil); err != nil {
		return fmt.Errorf("configure %s: %w", spec.Name, err)
	}

	if spec.IPGlobal {
		// Без `ip route default <OpkgTunN>` NDMS не подставляет интерфейс как default-шлюз в таблицы политик.
		if err := m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("ip route default %s", spec.Name)}, nil); err != nil {
			return fmt.Errorf("default route %s: %w", spec.Name, err)
		}
	} else {
		if err := m.ClearIPGlobal(ctx, spec.Name); err != nil {
			log.Printf("[ndms] ClearIPGlobal(%s): %v", spec.Name, err)
		}
	}

	if spec.PermitAll {
		if err := m.ensurePermitAllACL(ctx, spec.Name); err != nil {
			return err
		}
	}

	if spec.EnableNAT {
		_ = m.rci.Post(ctx, map[string]any{
			"ip": map[string]any{
				"nat": map[string]any{
					"interface": spec.Name,
				},
			},
		}, nil)
		// Для серверного интерфейса применяем (или сбрасываем) нативную политику маршрутизации ip hotspot policy.
		if pol := strings.TrimSpace(spec.HotspotPolicy); pol != "" && !strings.EqualFold(pol, "default") && !strings.EqualFold(pol, "none") {
			if err := m.SetHotspotPolicy(ctx, spec.Name, pol); err != nil {
				log.Printf("[ndms] SetHotspotPolicy(%s, %s): %v", spec.Name, pol, err)
			}
		} else {
			if err := m.ClearHotspotPolicy(ctx, spec.Name); err != nil {
				log.Printf("[ndms] ClearHotspotPolicy(%s): %v", spec.Name, err)
			}
		}
	}

	for _, pol := range spec.Policies {
		pol = strings.TrimSpace(pol)
		if pol == "" || strings.EqualFold(pol, "default") {
			continue
		}
		_ = m.rci.Post(ctx, map[string]any{
			"ip": map[string]any{
				"policy": map[string]any{
					pol: map[string]any{
						"permit": map[string]any{
							"global":    true,
							"interface": spec.Name,
							"order":     0,
						},
					},
				},
			},
		}, nil)
	}
	return nil
}

// RemoveFromPolicies удаляет интерфейс из указанных политик KeeneticOS (при снятии галочки в UI).
func (m *OpkgTunManager) RemoveFromPolicies(ctx context.Context, ifaceName string, policies []string) {
	if ifaceName == "" || len(policies) == 0 {
		return
	}
	for _, pol := range policies {
		pol = strings.TrimSpace(pol)
		if pol == "" || strings.EqualFold(pol, "default") {
			continue
		}
		_ = m.rci.Post(ctx, map[string]any{
			"ip": map[string]any{
				"policy": map[string]any{
					pol: map[string]any{
						"permit": map[string]any{
							"no":        true,
							"interface": ifaceName,
						},
					},
				},
			},
		}, nil)
	}
}

func (m *OpkgTunManager) ensurePermitAllACL(ctx context.Context, ifaceName string) error {
	aclName := "_WEBADMIN_" + ifaceName
	cmds := []string{
		fmt.Sprintf("access-list %s permit ip 0.0.0.0 0.0.0.0 0.0.0.0 0.0.0.0", aclName),
		fmt.Sprintf("interface %s ip access-group %s in", ifaceName, aclName),
		fmt.Sprintf("access-list %s auto-delete", aclName),
	}
	for _, cmd := range cmds {
		if err := m.rci.Post(ctx, map[string]any{"parse": cmd}, nil); err != nil && !IsToleratedDeleteError(err) {
			return fmt.Errorf("acl %s (%s): %w", ifaceName, cmd, err)
		}
	}
	return nil
}

// SetDown переводит интерфейс OpkgTunN в состояние down (up: false), чтобы остановленный
// или потерявший связь туннель не удерживал статус «в сети» в KeeneticOS и не мешал модему/WAN.
func (m *OpkgTunManager) SetDown(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if ok, err := m.mutableOwned(ctx, name); err != nil || !ok {
		return err
	}
	err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"up": false}},
	}, nil)
	if err != nil && !IsToleratedDeleteError(err) {
		return fmt.Errorf("down %s: %w", name, err)
	}
	return nil
}

// ClearIPGlobal снимает глобальный приоритет и маршрут по умолчанию с интерфейса OpkgTunN.
func (m *OpkgTunManager) ClearIPGlobal(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("no ip route default %s", name)}, nil)
	err := m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("interface %s no ip global", name)}, nil)
	if err != nil && !IsToleratedDeleteError(err) {
		return fmt.Errorf("no ip global %s: %w", name, err)
	}
	return nil
}

// SetHotspotPolicy привязывает интерфейс (например серверный OpkgTunN) к политике маршрутизации Keenetic
// (CLI: `ip hotspot policy <Name> <Policy>`).
func (m *OpkgTunManager) SetHotspotPolicy(ctx context.Context, ifaceName, policy string) error {
	ifaceName = strings.TrimSpace(ifaceName)
	policy = strings.TrimSpace(policy)
	if ifaceName == "" || policy == "" {
		return nil
	}
	err := m.rci.Post(ctx, map[string]any{
		"ip": map[string]any{
			"hotspot": map[string]any{
				"policy": map[string]any{
					"interface": ifaceName,
					"policy":    policy,
				},
			},
		},
	}, nil)
	if err != nil {
		return fmt.Errorf("hotspot policy %s -> %s: %w", ifaceName, policy, err)
	}
	return nil
}

// ClearHotspotPolicy снимает привязку интерфейса к политике маршрутизации (`ip hotspot no policy <Name>`).
func (m *OpkgTunManager) ClearHotspotPolicy(ctx context.Context, ifaceName string) error {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return nil
	}
	err := m.rci.Post(ctx, map[string]any{
		"ip": map[string]any{
			"hotspot": map[string]any{
				"policy": map[string]any{
					"interface": ifaceName,
					"no":        true,
				},
			},
		},
	}, nil)
	if err != nil && !IsToleratedDeleteError(err) {
		return fmt.Errorf("clear hotspot policy %s: %w", ifaceName, err)
	}
	return nil
}

// SafeDelete выполняет безопасное удаление OpkgTun без C-ошибок в журнале NDM.
// Чужие интерфейсы (описание без префикса keenloom) и отсутствующие не затрагиваются.
func (m *OpkgTunManager) SafeDelete(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if ok, err := m.mutableOwned(ctx, name); err != nil || !ok {
		if err == nil {
			log.Printf("[ndms] SafeDelete(%s): интерфейс отсутствует или не принадлежит keenloom — пропуск", name)
		}
		return err
	}
	// 1. Admin down & clear hotspot policy
	_ = m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"up": false}},
	}, nil)
	_ = m.ClearHotspotPolicy(ctx, name)
	// 2. Clear default route, ip global & ip nat
	_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("no ip route default %s", name)}, nil)
	_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("interface %s no ip global", name)}, nil)
	_ = m.rci.Post(ctx, map[string]any{
		"ip": map[string]any{
			"nat": []map[string]any{{"no": true, "interface": name}},
		},
	}, nil)
	// 3. Delete interface record
	err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"no": true}},
	}, nil)
	if err != nil && !IsToleratedDeleteError(err) {
		return fmt.Errorf("delete %s: %w", name, err)
	}
	return nil
}

func (m *OpkgTunManager) waitInterface(ctx context.Context, name string) error {
	for _, wait := range []time.Duration{200 * time.Millisecond, 500 * time.Millisecond, time.Second} {
		ifaces, err := m.ListInterfaces(ctx)
		if err == nil {
			if _, ok := ifaces[name]; ok {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return fmt.Errorf("interface %s did not appear in /show/interface/", name)
}

// ListPolicies возвращает политики доступа Keenetic (/show/rc/ip/policy).

func CIDRToIPMask(cidr string) (string, string, error) {
	ip, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return "", "", err
	}
	v4 := ip.To4()
	if v4 == nil {
		return "", "", fmt.Errorf("not ipv4 cidr: %s", cidr)
	}
	mask := net.IP(ipNet.Mask).To4()
	return v4.String(), mask.String(), nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for len(s) > maxBytes {
		_, size := len(s), 1
		for size < len(s) && (s[len(s)-size]&0xc0) == 0x80 {
			size++
		}
		s = s[:len(s)-size]
	}
	return s
}
