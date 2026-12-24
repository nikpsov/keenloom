package hub

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/nikpsov/keenloom/internal/ndms"
)

// --- Управление узлами Хаба ---

// NodeService хранится только на Хабе. Пустой IP означает сам узел.
type NodeService struct {
	Target string `json:"target,omitempty"`
	Name   string `json:"name"`
	Port   int    `json:"port"`
	IP     string `json:"ip,omitempty"`
	Icon   string `json:"icon,omitempty"`
}

var allowedServiceIcons = map[string]bool{
	"Камера": true, "Диск": true, "Дом": true, "Сервер": true,
	"Принтер": true, "Облако": true, "Терминал": true,
}

func validateServices(services []NodeService) error {
	for i := range services {
		s := &services[i]
		s.Name = strings.TrimSpace(s.Name)
		s.IP = strings.TrimSpace(s.IP)
		s.Target = strings.TrimSpace(s.Target)
		s.Icon = strings.TrimSpace(s.Icon)
		if s.Icon == "Ссылка" {
			s.Icon = ""
		} else if s.Icon != "" && !allowedServiceIcons[s.Icon] {
			return fmt.Errorf("сервис №%d: неизвестная иконка", i+1)
		}
		if s.Target != "" {
			if s.Name == "" || len(s.Target) > 2048 || strings.ContainsAny(s.Target, "\r\n\x00") {
				return fmt.Errorf("сервис №%d: укажите название и адрес в одну строку до 2048 байт", i+1)
			}
			s.IP, s.Port = "", 0
			continue
		}
		if s.Name == "" || s.Port < 1 || s.Port > 65535 {
			return fmt.Errorf("сервис №%d: укажите название и порт от 1 до 65535", i+1)
		}
		if s.IP != "" {
			if addr, err := netip.ParseAddr(s.IP); err != nil || !addr.Is4() {
				return fmt.Errorf("сервис №%d: укажите IPv4-адрес устройства", i+1)
			}
		}
	}
	return nil
}

type AddNodeRequest struct {
	Services          []NodeService `json:"services,omitempty"`
	Name              string        `json:"name"`
	Kind              string        `json:"kind,omitempty"`        // "keenloom" | "device" | "manual_router"
	ClientScope       string        `json:"clientScope,omitempty"` // для device: "hub_lan" | "all_hub" | "internet"
	ClientDNS         string        `json:"clientDns,omitempty"`   // для device: опциональный DNS IPv4
	PortalAccess      *bool         `json:"portalAccess,omitempty"`
	PortalAdminLinks  *bool         `json:"portalAdminLinks,omitempty"`
	ApprovedSubnets   []string      `json:"approvedSubnets,omitempty"`
	WGPublicKey       string        `json:"wgPublicKey,omitempty"` // опциональный внешний публичный ключ (для device / manual_router)
	ModelOverride     string        `json:"modelOverride,omitempty"`
	Transport         string        `json:"transport,omitempty"`
	Profile           string        `json:"profile,omitempty"`
	AllowSpokeToSpoke bool          `json:"allowSpokeToSpoke"`
}

func validateWGPublicKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", nil
	}
	decoded, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		return "", errors.New("некорректный публичный ключ WireGuard (ожидается 32 байта в base64)")
	}
	return key, nil
}

func validateClientDNS(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is4() {
		return "", errors.New("укажите корректный IPv4-адрес DNS")
	}
	return addr.String(), nil
}

func (m *Manager) AddNode(ctx context.Context, req AddNodeRequest) (HubNode, string, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return HubNode{}, "", ErrNotConfigured
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return HubNode{}, "", errors.New("укажите имя")
	}
	if cfg.Hub.WG == nil || !cfg.Hub.WG.Enabled {
		return HubNode{}, "", errors.New("интерфейс WireGuard Хаба не инициализирован")
	}
	kind := normalizeKind(req.Kind)
	tunIP, err := allocateNextNodeIP(cfg.Hub.HubSubnet, cfg.Hub.Nodes)
	if err != nil {
		return HubNode{}, "", err
	}

	var priv, pub string
	if customPub := strings.TrimSpace(req.WGPublicKey); customPub != "" && kind != NodeKindKeenloom {
		pub, err = validateWGPublicKey(customPub)
		if err != nil {
			return HubNode{}, "", err
		}
	} else {
		priv, pub, err = GenerateWGKeyPair()
		if err != nil {
			return HubNode{}, "", err
		}
	}

	if err := validateServices(req.Services); err != nil {
		return HubNode{}, "", err
	}
	clientDNS, err := validateClientDNS(req.ClientDNS)
	if err != nil {
		return HubNode{}, "", err
	}

	node := HubNode{
		Services:          req.Services,
		ID:                "n-" + randomHex(4),
		Name:              name,
		Kind:              kind,
		ModelOverride:     strings.TrimSpace(req.ModelOverride),
		Enabled:           true,
		Transport:         TransportNDMSWG,
		TunnelIP:          tunIP,
		Profile:           normalizeProfile(req.Profile),
		AllowSpokeToSpoke: req.AllowSpokeToSpoke,
		WGPrivateKey:      priv,
		WGPublicKey:       pub,
	}
	switch kind {
	case NodeKindKeenloom:
		node.Token = randomToken(24)
	case NodeKindDevice:
		node.ClientScope = normalizeClientScope(req.ClientScope)
		node.ClientDNS = clientDNS
		node.PortalAccess = req.PortalAccess
		node.PortalAdminLinks = req.PortalAdminLinks
		node.Profile = ProfileAdminOnly
		node.AllowSpokeToSpoke = false
		node.Services = nil
	case NodeKindManualRouter:
		if len(req.ApprovedSubnets) > 0 {
			node.ApprovedSubnets = filterSafeSubnets(req.ApprovedSubnets, cfg.Hub.LocalSubnets)
		}
	}

	cfg.Hub.Nodes = append(cfg.Hub.Nodes, node)
	if err := m.store.Save(cfg); err != nil {
		return HubNode{}, "", err
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		log.Printf("[hub] applyHubRuntime after AddNode: %v", err)
	}
	var invite string
	if node.IsManaged() {
		invite, err = m.buildInvite(cfg.Hub, node)
		if err != nil {
			return node, "", err
		}
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": node.ID})
	return node, invite, nil
}

type UpdateNodeRequest struct {
	Services          []NodeService `json:"services,omitempty"`
	Name              *string       `json:"name,omitempty"`
	ClientScope       *string       `json:"clientScope,omitempty"`
	ClientDNS         *string       `json:"clientDns,omitempty"`
	PortalAccess      *bool         `json:"portalAccess,omitempty"`
	PortalAdminLinks  *bool         `json:"portalAdminLinks,omitempty"`
	ModelOverride     *string       `json:"modelOverride,omitempty"`
	Enabled           *bool         `json:"enabled,omitempty"`
	Profile           *string       `json:"profile,omitempty"`
	AllowSpokeToSpoke *bool         `json:"allowSpokeToSpoke,omitempty"`
	ApprovedSubnets   []string      `json:"approvedSubnets,omitempty"`
	HasApproved       bool          `json:"hasApproved,omitempty"`
	VirtualSubnet     *string       `json:"virtualSubnet,omitempty"`
}

func (m *Manager) UpdateNode(ctx context.Context, nodeID string, req UpdateNodeRequest) (HubNode, error) {
	var saved HubNode
	var networkChanged bool
	err := m.store.Update(func(cfg *Config) (bool, error) {
		if cfg.Role != RoleHub || cfg.Hub == nil {
			return false, ErrNotConfigured
		}
		idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
		if idx < 0 {
			return false, ErrNodeNotFound
		}
		n := &cfg.Hub.Nodes[idx]
		before := *n
		if req.Services != nil && !n.IsDevice() {
			if err := validateServices(req.Services); err != nil {
				return false, err
			}
			n.Services = req.Services
		}
		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			n.Name = strings.TrimSpace(*req.Name)
		}
		if req.ModelOverride != nil {
			n.ModelOverride = strings.TrimSpace(*req.ModelOverride)
		}
		if req.Enabled != nil {
			n.Enabled = *req.Enabled
		}
		if n.IsDevice() {
			if req.ClientScope != nil {
				n.ClientScope = normalizeClientScope(*req.ClientScope)
			}
			if req.ClientDNS != nil {
				dns, err := validateClientDNS(*req.ClientDNS)
				if err != nil {
					return false, err
				}
				n.ClientDNS = dns
			}
			if req.PortalAccess != nil {
				v := *req.PortalAccess
				n.PortalAccess = &v
			}
			if req.PortalAdminLinks != nil {
				v := *req.PortalAdminLinks
				n.PortalAdminLinks = &v
			}
		} else {
			if req.Profile != nil {
				n.Profile = normalizeProfile(*req.Profile)
			}
			if req.AllowSpokeToSpoke != nil {
				n.AllowSpokeToSpoke = *req.AllowSpokeToSpoke
			}
			if req.HasApproved || req.ApprovedSubnets != nil {
				n.ApprovedSubnets = filterSafeSubnets(req.ApprovedSubnets, cfg.Hub.LocalSubnets)
			}
			if req.VirtualSubnet != nil {
				vs := strings.TrimSpace(*req.VirtualSubnet)
				if vs == "" {
					n.VirtualSubnet = ""
				} else if canon, _, _, err := ndms.NormalizeNetworkCIDR(vs); err == nil {
					n.VirtualSubnet = canon
				}
			}
		}
		saved = *n
		// Ссылки хранятся на Хабе и не участвуют в настройке туннеля и маршрутов.
		networkChanged = before.Name != n.Name || before.Enabled != n.Enabled || before.Profile != n.Profile ||
			before.AllowSpokeToSpoke != n.AllowSpokeToSpoke || before.VirtualSubnet != n.VirtualSubnet ||
			before.ClientScope != n.ClientScope ||
			!equalStringSlices(before.ApprovedSubnets, n.ApprovedSubnets)
		return networkChanged || before.ModelOverride != n.ModelOverride || before.ClientDNS != n.ClientDNS ||
			before.AllowPortalAccess() != n.AllowPortalAccess() || before.ShowPortalAdminLinks() != n.ShowPortalAdminLinks() ||
			!slices.Equal(before.Services, n.Services), nil
	})
	if err != nil {
		return HubNode{}, err
	}
	if networkChanged {
		if err := m.applyHubRuntime(ctx); err != nil {
			return saved, err
		}
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": nodeID})
	return saved, nil
}

// RotateNodeKey перевыпускает ключевую пару WireGuard для устройства или ручного роутера,
// немедленно отзывая старый публичный ключ на интерфейсе Хаба.
func (m *Manager) RotateNodeKey(ctx context.Context, nodeID string) (HubNode, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return HubNode{}, ErrNotConfigured
	}
	idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
	if idx < 0 {
		return HubNode{}, ErrNodeNotFound
	}
	n := &cfg.Hub.Nodes[idx]
	if n.IsManaged() {
		return HubNode{}, errors.New("перевыпуск ключа доступен только для устройств и роутеров без Keenloom")
	}
	oldPub := n.WGPublicKey
	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		return HubNode{}, err
	}
	n.WGPrivateKey = priv
	n.WGPublicKey = pub
	saved := *n
	if err := m.store.Save(cfg); err != nil {
		return HubNode{}, err
	}
	if cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" && oldPub != "" && m.pctx.OpkgTun != nil {
		_ = m.pctx.OpkgTun.SyncWireGuardPeers(ctx, cfg.Hub.WG.NDMSIface, buildWGHubPeers(cfg.Hub), []string{oldPub})
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		log.Printf("[hub] applyHubRuntime after RotateNodeKey: %v", err)
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": nodeID})
	return saved, nil
}

func (m *Manager) ApproveNodeSubnets(ctx context.Context, nodeID string, approve bool) (HubNode, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return HubNode{}, ErrNotConfigured
	}
	idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
	if idx < 0 {
		return HubNode{}, ErrNodeNotFound
	}
	n := &cfg.Hub.Nodes[idx]
	if approve {
		combined := append(append([]string(nil), n.ApprovedSubnets...), n.PendingSubnets...)
		n.ApprovedSubnets = filterSafeSubnets(combined, cfg.Hub.LocalSubnets)
	}
	n.PendingSubnets = nil
	saved := *n
	if err := m.store.Save(cfg); err != nil {
		return HubNode{}, err
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		return saved, err
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": nodeID})
	return saved, nil
}

func (m *Manager) DeleteNode(ctx context.Context, nodeID string) error {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return ErrNotConfigured
	}
	idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
	if idx < 0 {
		return ErrNodeNotFound
	}
	removedPubKey := cfg.Hub.Nodes[idx].WGPublicKey
	cfg.Hub.Nodes = append(cfg.Hub.Nodes[:idx], cfg.Hub.Nodes[idx+1:]...)
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	m.rtMu.Lock()
	delete(m.nodeRT, nodeID)
	delete(m.uptime, nodeID)
	m.rtMu.Unlock()
	if cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" && removedPubKey != "" && m.pctx.OpkgTun != nil {
		_ = m.pctx.OpkgTun.SyncWireGuardPeers(ctx, cfg.Hub.WG.NDMSIface, buildWGHubPeers(cfg.Hub), []string{removedPubKey})
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		return err
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": nodeID, "removed": true})
	return nil
}

func (m *Manager) NodeInvite(nodeID string) (string, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return "", ErrNotConfigured
	}
	idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
	if idx < 0 {
		return "", ErrNodeNotFound
	}
	return m.buildInvite(cfg.Hub, cfg.Hub.Nodes[idx])
}

func (m *Manager) buildInvite(hubCfg *HubConfig, node HubNode) (string, error) {
	hubTunIP, _, err := ndms.CIDRToIPMask(hubCfg.HubSubnet)
	if err != nil {
		return "", err
	}
	_, _, pin, err := EnsureHubTLS(m.stateDir, hubTunIP)
	if err != nil {
		return "", err
	}
	var hubLanIP string
	if m.pctx.OpkgTun != nil {
		hubLanIP = m.pctx.OpkgTun.GetHomeBridgeIP(context.Background())
	}
	p := InvitePayload{
		HubName:    hubCfg.Name,
		NodeName:   node.Name,
		Host:       hubCfg.ExternalHost,
		HubLanIP:   hubLanIP,
		Transport:  TransportNDMSWG,
		HubTunIP:   hubTunIP,
		NodeTunIP:  node.TunnelIP + "/32",
		CtrlPort:   hubCfg.ControlPort,
		CtrlPin:    pin,
		NodeToken:  node.Token,
		HubSubnets: hubCfg.LocalSubnets,
		Profile:    node.Profile,
	}
	if hubCfg.WG != nil {
		p.Port = hubCfg.WG.ListenPort
		p.WGPrivateKey = node.WGPrivateKey
		p.WGHubPubKey = hubCfg.WG.PublicKey
		p.ASC = hubCfg.WG.EffectiveASC()
	}
	return EncodeInvite(p)
}

func allocateNextNodeIP(hubSubnet string, nodes []HubNode) (string, error) {
	ip, ipNet, err := net.ParseCIDR(hubSubnet)
	if err != nil || ip.To4() == nil {
		return "", fmt.Errorf("некорректная подсеть Хаба: %s", hubSubnet)
	}
	used := map[string]bool{}
	base := ipNet.IP.To4()
	gw := net.IPv4(base[0], base[1], base[2], 1).String()
	used[gw] = true
	used[ip.To4().String()] = true
	for _, n := range nodes {
		used[n.TunnelIP] = true
	}
	for host := 2; host <= 254; host++ {
		cand := net.IPv4(base[0], base[1], base[2], byte(host))
		if !ipNet.Contains(cand) {
			break
		}
		if !used[cand.String()] {
			return cand.String(), nil
		}
	}
	return "", errors.New("в подсети Хаба не осталось свободных адресов")
}

func findNodeIdx(nodes []HubNode, id string) int {
	for i := range nodes {
		if nodes[i].ID == id {
			return i
		}
	}
	return -1
}
