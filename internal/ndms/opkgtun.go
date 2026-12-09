package ndms

import (
	"context"
	"fmt"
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
	ID         string `json:"id"`
	SystemName string `json:"systemName"`
	Address    string `json:"address"`
	Connected  bool   `json:"connected"`
	DefaultGW  bool   `json:"defaultGw,omitempty"`
	Type       string `json:"type,omitempty"`
}

type IfaceSubnet struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CIDR        string `json:"cidr"`
}

type OpkgTunSpec struct {
	Name        string   // "OpkgTun2"
	Description string   // max 256 UTF-8 bytes
	IP          string   // "10.75.0.14"
	Mask        string   // "255.255.255.255" или "255.255.255.0"
	MTU         int      // 1300
	Public      bool     // true = выход в политиках Keenetic
	IPGlobal    bool     // true = ip global auto
	PermitAll   bool     // true = ACL _WEBADMIN_<Name>
	EnableNAT   bool     // true = ip nat <Name> (для серверных интерфейсов)
	Policies    []string // ["Policy0", ...]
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
	rci        *Client
	isHeldFunc func(kernelName string) bool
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
func (m *OpkgTunManager) EnsureCreated(ctx context.Context, name string) error {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return err
	}
	if _, exists := ifaces[name]; exists {
		return nil
	}
	if err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{}},
	}, nil); err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	return m.waitInterface(ctx, name)
}

// EnsureUp создаёт (если отсутствует) и настраивает OpkgTunN через RCI.
func (m *OpkgTunManager) EnsureUp(ctx context.Context, spec OpkgTunSpec) error {
	if err := m.EnsureCreated(ctx, spec.Name); err != nil {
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
		_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("no ip route default %s", spec.Name)}, nil)
		_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("interface %s no ip global", spec.Name)}, nil)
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

// SafeDelete выполняет безопасное удаление OpkgTun без C-ошибок в журнале NDM.
func (m *OpkgTunManager) SafeDelete(ctx context.Context, name string) error {
	// 1. Admin down
	_ = m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"up": false}},
	}, nil)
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
func (m *OpkgTunManager) ListPolicies(ctx context.Context) ([]PolicyInfo, error) {
	var raw map[string]struct {
		Description string `json:"description"`
		Permit      []struct {
			No        bool   `json:"no"`
			Interface string `json:"interface"`
		} `json:"permit"`
	}
	if err := m.rci.Get(ctx, "/show/rc/ip/policy", &raw); err != nil {
		return nil, err
	}
	out := make([]PolicyInfo, 0, len(raw))
	for id, p := range raw {
		pi := PolicyInfo{ID: id, Description: p.Description}
		for _, perm := range p.Permit {
			if !perm.No && perm.Interface != "" {
				pi.Interfaces = append(pi.Interfaces, perm.Interface)
			}
		}
		out = append(out, pi)
	}
	return out, nil
}

// ListWANs возвращает подключённые WAN-интерфейсы роутера.
func (m *OpkgTunManager) ListWANs(ctx context.Context) ([]WANInfo, error) {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []WANInfo
	for id, item := range ifaces {
		global, _ := item["global"].(bool)
		defaultGW, _ := item["defaultgw"].(bool)
		if !global && !defaultGW {
			continue
		}
		addr, _ := item["address"].(string)
		conn, _ := item["connected"].(string)
		sysName, _ := item["interface-name"].(string)
		typ, _ := item["type"].(string)
		out = append(out, WANInfo{
			ID:         id,
			SystemName: sysName,
			Address:    addr,
			Connected:  conn == "yes",
			DefaultGW:  defaultGW,
			Type:       typ,
		})
	}
	return out, nil
}

// ListInterfaceSubnets возвращает IPv4 CIDR всех интерфейсов роутера из /show/interface/.
func (m *OpkgTunManager) ListInterfaceSubnets(ctx context.Context) ([]IfaceSubnet, error) {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []IfaceSubnet
	for id, item := range ifaces {
		addrStr, _ := item["address"].(string)
		maskStr, _ := item["mask"].(string)
		if addrStr == "" || maskStr == "" {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(addrStr)).To4()
		maskIP := net.ParseIP(strings.TrimSpace(maskStr)).To4()
		if ip == nil || maskIP == nil {
			continue
		}
		ones, bits := net.IPMask(maskIP).Size()
		if bits != 32 || ones <= 0 || ones > 32 {
			continue
		}
		ipNet := &net.IPNet{IP: ip.Mask(net.IPMask(maskIP)), Mask: net.IPMask(maskIP)}
		desc, _ := item["description"].(string)
		out = append(out, IfaceSubnet{
			Name:        id,
			Description: desc,
			CIDR:        ipNet.String(),
		})
	}
	return out, nil
}

// GetKeenDNS пытается определить настроенный домен KeenDNS / Netcraze роутера через RCI.
func (m *OpkgTunManager) GetKeenDNS(ctx context.Context) string {
	// Способ 1: /show/ip/http/proxy или /show/ndns
	var ndns map[string]any
	if err := m.rci.Get(ctx, "/show/ndns", &ndns); err == nil {
		for _, k := range []string{"domain", "name", "fqdn"} {
			if s, ok := ndns[k].(string); ok && strings.Contains(s, ".") {
				return strings.TrimSpace(s)
			}
		}
	}
	// Способ 2: /show/running-config (строки вида "ndns domain myname.keenetic.pro" / "ip http ssl ...")
	var rc struct {
		Message []string `json:"message"`
	}
	if err := m.rci.Get(ctx, "/show/running-config", &rc); err == nil {
		for _, line := range rc.Message {
			line = strings.TrimSpace(line)
			for _, prefix := range []string{"ndns domain ", "cloud domain ", "ip http proxy "} {
				if strings.HasPrefix(line, prefix) {
					fields := strings.Fields(strings.TrimPrefix(line, prefix))
					for _, f := range fields {
						if strings.Contains(f, ".") && !strings.HasPrefix(f, "http") {
							return strings.TrimSpace(f)
						}
					}
				}
			}
		}
	}
	return ""
}

// GetHTTPPort возвращает HTTP-порт веб-интерфейса роутера из /show/running-config.
func (m *OpkgTunManager) GetHTTPPort(ctx context.Context) (int, bool) {
	var rc struct {
		Message []string `json:"message"`
	}
	if err := m.rci.Get(ctx, "/show/running-config", &rc); err != nil {
		return 80, false
	}
	for _, line := range rc.Message {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ip http port ") {
			var port int
			if _, err := fmt.Sscanf(line, "ip http port %d", &port); err == nil && port > 0 {
				return port, true
			}
		}
	}
	return 80, true
}

// CIDRToIPMask преобразует "10.77.66.1/24" -> ("10.77.66.1", "255.255.255.0").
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
