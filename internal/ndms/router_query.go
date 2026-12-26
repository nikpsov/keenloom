package ndms

import (
	"context"
	"fmt"
	"net"
	"strings"
)

// NDMTunnelInfo описывает сторонний или системный туннель из NDMS /show/interface/.
type NDMTunnelInfo struct {
	NDMSIface   string
	KernelIface string
	Description string
	LocalAddr   string
	Connected   bool
	Kind        string // "tun" | "proxy"
}

func isNDMSTunnelPrefix(id string) bool {
	for _, prefix := range []string{"Wireguard", "OpkgTun", "OpenVPN", "Proxy", "SSTP", "L2TP", "PPTP"} {
		if strings.HasPrefix(id, prefix) {
			return true
		}
	}
	return false
}

// UpdateConnectionLabels returns WAN and VPN labels keyed by Linux device name.
func (m *OpkgTunManager) UpdateConnectionLabels(ctx context.Context) map[string]string {
	ifaces, _ := m.ListInterfaces(ctx)
	return updateConnectionLabels(ifaces)
}

func updateConnectionLabels(ifaces map[string]map[string]any) map[string]string {
	labels := make(map[string]string, len(ifaces))
	for id, item := range ifaces {
		isTunnel := isNDMSTunnelPrefix(id)
		isWAN := item["global"] == true || item["defaultgw"] == true
		if !isTunnel && !isWAN {
			continue
		}
		if state, _ := item["state"].(string); state == "down" {
			continue
		}
		if !isTunnel {
			if conn, _ := item["connected"].(string); conn == "no" {
				continue
			}
		}
		label, _ := item["description"].(string)
		if label == "" {
			label = id
		}
		labels[canonicalKernelName(id)] = label
		for _, key := range []string{"system-name", "interface-name"} {
			if name, _ := item[key].(string); name != "" {
				labels[name] = label
			}
		}
	}
	return labels
}

// ListNDMSTunnels возвращает активные туннельные интерфейсы NDMS (OpkgTun, Wireguard, OpenVPN, SSTP, L2TP, PPTP, Proxy),
// исключая служебные интерфейсы Хаба/Узла и серверные VK TURN.
func (m *OpkgTunManager) ListNDMSTunnels(ctx context.Context) []NDMTunnelInfo {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return nil
	}
	return listNDMSTunnels(ifaces)
}

func listNDMSTunnels(ifaces map[string]map[string]any) []NDMTunnelInfo {
	out := make([]NDMTunnelInfo, 0)
	for id, item := range ifaces {
		if !isNDMSTunnelPrefix(id) {
			continue
		}
		if state, _ := item["state"].(string); state == "down" {
			continue
		}
		desc, _ := item["description"].(string)
		desc = strings.TrimSpace(desc)
		if strings.HasPrefix(desc, DescHub+" // ") ||
			strings.HasPrefix(desc, DescNode+" // ") ||
			strings.HasPrefix(desc, DescTunServer+" // ") {
			continue
		}
		kernel := canonicalKernelName(id)
		for _, key := range []string{"system-name", "interface-name"} {
			if v, _ := item[key].(string); v != "" && !strings.EqualFold(v, id) {
				kernel = v
				break
			}
		}
		localAddr := ""
		if addrStr, _ := item["address"].(string); addrStr != "" {
			if ip := net.ParseIP(strings.TrimSpace(addrStr)).To4(); ip != nil {
				localAddr = ip.String()
				if maskStr, _ := item["mask"].(string); maskStr != "" {
					if maskIP := net.ParseIP(strings.TrimSpace(maskStr)).To4(); maskIP != nil {
						if ones, bits := net.IPMask(maskIP).Size(); bits == 32 && ones > 0 {
							localAddr = fmt.Sprintf("%s/%d", ip.String(), ones)
						}
					}
				}
			}
		}
		conn, _ := item["connected"].(string)
		kind := "tun"
		if strings.HasPrefix(id, "Proxy") {
			kind = "proxy"
		}
		out = append(out, NDMTunnelInfo{
			NDMSIface:   id,
			KernelIface: kernel,
			Description: desc,
			LocalAddr:   localAddr,
			Connected:   conn == "yes",
			Kind:        kind,
		})
	}
	return out
}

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
		out = append(out, parseWANInfo(id, item))
	}
	return out, nil
}

// GetWAN возвращает актуальные параметры конкретного WAN-интерфейса из /show/interface/.
func (m *OpkgTunManager) GetWAN(ctx context.Context, id string) (WANInfo, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return WANInfo{}, false, nil
	}
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return WANInfo{}, false, err
	}
	item, ok := ifaces[id]
	if !ok {
		return WANInfo{}, false, nil
	}
	return parseWANInfo(id, item), true, nil
}

func parseWANInfo(id string, item map[string]any) WANInfo {
	addr, _ := item["address"].(string)
	gw, _ := item["gateway"].(string)
	desc, _ := item["description"].(string)
	conn, _ := item["connected"].(string)
	sysName := ""
	for _, key := range []string{"system-name", "interface-name"} {
		if s, ok := item[key].(string); ok && strings.TrimSpace(s) != "" {
			sysName = strings.TrimSpace(s)
			break
		}
	}
	typ, _ := item["type"].(string)
	defaultGW, _ := item["defaultgw"].(bool)
	var dns []string
	switch raw := item["dns"].(type) {
	case string:
		if ip := net.ParseIP(strings.TrimSpace(raw)); ip != nil && ip.To4() != nil {
			dns = append(dns, ip.String())
		}
	case []any:
		for _, v := range raw {
			if s, ok := v.(string); ok {
				if ip := net.ParseIP(strings.TrimSpace(s)); ip != nil && ip.To4() != nil {
					dns = append(dns, ip.String())
				}
			}
		}
	}
	return WANInfo{
		ID:          id,
		Description: strings.TrimSpace(desc),
		SystemName:  strings.TrimSpace(sysName),
		Address:     strings.TrimSpace(addr),
		Gateway:     strings.TrimSpace(gw),
		DNS:         dns,
		Connected:   conn == "yes",
		DefaultGW:   defaultGW,
		Type:        strings.TrimSpace(typ),
	}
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

// isFullKeenDNSDomain возвращает true для полного домена 3-го+ уровня (минимум 2 точки, например myrouter.crazedns.ru)
// и отсеивает голые корневые зоны 2-го уровня (crazedns.ru, keenetic.pro).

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
