package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
)

// --- Подключение узла (Spoke) ---

type DecodedInviteCheck struct {
	Invite                 *InvitePayload           `json:"invite"`
	LocalSubnets           []ndms.IfaceSubnet       `json:"localSubnets"`
	ConflictingCIDRs       []string                 `json:"conflictingCidrs,omitempty"`
	HasWireGuard           bool                     `json:"hasWireGuard"`
	SuggestedSubnets       []string                 `json:"suggestedSubnets,omitempty"`
	SuggestedVirtualSubnet string                   `json:"suggestedVirtualSubnet,omitempty"`
	AvailableExits         []exitreg.ExitDescriptor `json:"availableExits,omitempty"`
}

func (m *Manager) DecodeInviteWithCheck(ctx context.Context, raw string) (*DecodedInviteCheck, error) {
	inv, err := DecodeInvite(raw)
	if err != nil {
		return nil, err
	}
	res := &DecodedInviteCheck{
		Invite:       inv,
		HasWireGuard: true,
	}
	res.AvailableExits = m.AvailableExits(ctx)
	var allUsed []string
	allUsed = append(allUsed, inv.HubSubnets...)
	if m.pctx.OpkgTun != nil {
		res.HasWireGuard = m.pctx.OpkgTun.HasWireGuardComponent(ctx)
		if subs, err := m.pctx.OpkgTun.ListInterfaceSubnets(ctx); err == nil {
			for _, s := range subs {
				allUsed = append(allUsed, s.CIDR)
				if isLANInterface(s.Name) {
					res.LocalSubnets = append(res.LocalSubnets, s)
					conflict := false
					for _, hs := range inv.HubSubnets {
						if ndms.CIDRsOverlap(s.CIDR, hs) {
							conflict = true
							res.ConflictingCIDRs = append(res.ConflictingCIDRs, s.CIDR)
							break
						}
					}
					if !conflict && s.Name == "Bridge0" {
						res.SuggestedSubnets = append(res.SuggestedSubnets, s.CIDR)
					}
				}
			}
		}
	}
	if len(res.ConflictingCIDRs) > 0 {
		res.SuggestedVirtualSubnet = DeriveNodeVirtualSubnet(inv.NodeTunIP, allUsed)
	}
	return res, nil
}

type ConnectSpokeRequest struct {
	Invite           string   `json:"invite"`
	LocalSubnets     []string `json:"localSubnets,omitempty"`
	AllowRemoteAdmin *bool    `json:"allowRemoteAdmin,omitempty"`
	VirtualSubnet    string   `json:"virtualSubnet,omitempty"`
	ViaExitIface     string   `json:"viaExitIface,omitempty"`     // опционально: имя OpkgTunN из exitreg
	ViaExitName      string   `json:"viaExitName,omitempty"`      // опционально: имя выбранного туннеля
	ViaMode          string   `json:"viaMode,omitempty"`          // "gateway" | "transit" | "custom"
	EndpointOverride string   `json:"endpointOverride,omitempty"` // опционально: ручной IP Хаба (для viaMode="custom")
}

func (m *Manager) ConnectSpoke(ctx context.Context, req ConnectSpokeRequest) error {
	inv, err := DecodeInvite(req.Invite)
	if err != nil {
		return err
	}
	if m.pctx.OpkgTun != nil && !m.pctx.OpkgTun.HasWireGuardComponent(ctx) {
		return errors.New("в прошивке KeeneticOS не установлен системный компонент «WireGuard VPN» — установите его в веб-интерфейсе Keenetic")
	}

	allowAdmin := true
	if req.AllowRemoteAdmin != nil {
		allowAdmin = *req.AllowRemoteAdmin
	}

	viaIface := strings.TrimSpace(req.ViaExitIface)
	viaName := strings.TrimSpace(req.ViaExitName)
	viaMode, epOverride, err := m.resolveViaTunnelConfig(ctx, viaIface, req.ViaMode, req.EndpointOverride, "")
	if err != nil {
		return err
	}

	if err := m.PurgeAll(ctx); err != nil {
		return err
	}

	var ndmsIface, kernelIface string
	if m.pctx.OpkgTun != nil {
		iface, err := m.pctx.OpkgTun.AllocateFreeWireGuard(ctx, nil)
		if err != nil {
			return err
		}
		ndmsIface = iface
		kernelIface = m.pctx.OpkgTun.ResolveKernelName(ctx, iface)
	}

	vs := strings.TrimSpace(req.VirtualSubnet)
	if vs != "" {
		if canon, _, _, err := ndms.NormalizeNetworkCIDR(vs); err == nil {
			vs = canon
		}
	}

	cfg := Config{
		Role: RoleSpoke,
		Spoke: &SpokeConfig{
			HubName:          inv.HubName,
			HubHost:          inv.Host,
			HubLanIP:         inv.HubLanIP,
			ViaExitIface:     viaIface,
			ViaExitName:      viaName,
			ViaMode:          viaMode,
			EndpointOverride: epOverride,
			Transport:        TransportNDMSWG,
			Port:             inv.Port,
			HubTunIP:         inv.HubTunIP,
			NodeTunIP:        inv.NodeTunIP,
			CtrlPort:         inv.CtrlPort,
			CtrlPin:          inv.CtrlPin,
			NodeToken:        inv.NodeToken,
			Profile:          inv.Profile,
			AllowRemoteAdmin: allowAdmin,
			LocalSubnets:     normalizeCIDRList(req.LocalSubnets),
			HubSubnets:       normalizeCIDRList(inv.HubSubnets),
			VirtualSubnet:    vs,
			NDMSIface:        ndmsIface,
			KernelIface:      kernelIface,
			WGPrivateKey:     inv.WGPrivateKey,
			WGHubPubKey:      inv.WGHubPubKey,
			ASC:              inv.ASC,
		},
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applySpokeRuntime(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	return nil
}

type UpdateSpokeRequest struct {
	Invite           string   `json:"invite,omitempty"`
	LocalSubnets     []string `json:"localSubnets,omitempty"`
	HasLocalSubnets  bool     `json:"hasLocalSubnets,omitempty"`
	AllowRemoteAdmin *bool    `json:"allowRemoteAdmin,omitempty"`
	VirtualSubnet    *string  `json:"virtualSubnet,omitempty"`
	ViaExitIface     *string  `json:"viaExitIface,omitempty"`
	ViaExitName      *string  `json:"viaExitName,omitempty"`
	ViaMode          *string  `json:"viaMode,omitempty"`
	EndpointOverride *string  `json:"endpointOverride,omitempty"`
}

func (m *Manager) UpdateSpoke(ctx context.Context, req UpdateSpokeRequest) error {
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil {
		return ErrNotConfigured
	}
	sp := cfg.Spoke
	inviteUpdated := false
	if rawInv := strings.TrimSpace(req.Invite); rawInv != "" {
		inv, err := DecodeInvite(rawInv)
		if err != nil {
			return err
		}
		sp.HubName = inv.HubName
		sp.HubHost = inv.Host
		sp.HubLanIP = inv.HubLanIP
		sp.Port = inv.Port
		sp.HubTunIP = inv.HubTunIP
		sp.NodeTunIP = inv.NodeTunIP
		sp.CtrlPort = inv.CtrlPort
		sp.CtrlPin = inv.CtrlPin
		sp.NodeToken = inv.NodeToken
		sp.Profile = inv.Profile
		if len(inv.HubSubnets) > 0 {
			sp.HubSubnets = normalizeCIDRList(inv.HubSubnets)
		}
		sp.WGPrivateKey = inv.WGPrivateKey
		sp.WGHubPubKey = inv.WGHubPubKey
		sp.ASC = inv.ASC
		sp.PendingTransport = nil
		sp.PrevPort = 0
		sp.PrevASC = nil
		inviteUpdated = true
		m.logf("Параметры подключения узла обновлены по ссылке klhub:// (%s:%d, asc=%v)", sp.HubHost, sp.Port, sp.ASC.IsSet())
	}
	if req.HasLocalSubnets || req.LocalSubnets != nil {
		sp.LocalSubnets = normalizeCIDRList(req.LocalSubnets)
	}
	if req.AllowRemoteAdmin != nil {
		sp.AllowRemoteAdmin = *req.AllowRemoteAdmin
	}
	if req.VirtualSubnet != nil {
		vs := strings.TrimSpace(*req.VirtualSubnet)
		if vs == "" {
			sp.VirtualSubnet = ""
		} else if canon, _, _, err := ndms.NormalizeNetworkCIDR(vs); err == nil {
			sp.VirtualSubnet = canon
		}
	}
	if req.ViaExitIface != nil || req.ViaMode != nil || req.EndpointOverride != nil {
		prevIface := sp.ViaExitIface
		nextIface := sp.ViaExitIface
		if req.ViaExitIface != nil {
			nextIface = strings.TrimSpace(*req.ViaExitIface)
		}
		if nextIface == "" {
			if sp.ViaEndpointRoute != "" && prevIface != "" && m.pctx.OpkgTun != nil {
				_ = m.pctx.OpkgTun.RemoveRoute(ctx, sp.ViaEndpointRoute, prevIface)
				sp.ViaEndpointRoute = ""
			}
			sp.ViaExitIface = ""
			sp.ViaExitName = ""
			sp.ViaMode = ""
			sp.EndpointOverride = ""
		} else {
			reqMode := sp.ViaMode
			if req.ViaMode != nil {
				reqMode = strings.TrimSpace(*req.ViaMode)
			}
			reqEP := sp.EndpointOverride
			if req.EndpointOverride != nil {
				reqEP = strings.TrimSpace(*req.EndpointOverride)
			}
			prevEP := ""
			if nextIface == prevIface {
				prevEP = sp.EndpointOverride
			}
			viaMode, epOverride, err := m.resolveViaTunnelConfig(ctx, nextIface, reqMode, reqEP, prevEP)
			if err != nil {
				return err
			}
			if nextIface != prevIface && sp.ViaEndpointRoute != "" && prevIface != "" && m.pctx.OpkgTun != nil {
				_ = m.pctx.OpkgTun.RemoveRoute(ctx, sp.ViaEndpointRoute, prevIface)
				sp.ViaEndpointRoute = ""
			}
			sp.ViaExitIface = nextIface
			if req.ViaExitName != nil {
				sp.ViaExitName = strings.TrimSpace(*req.ViaExitName)
			}
			sp.ViaMode = viaMode
			sp.EndpointOverride = epOverride
		}
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applySpokeRuntime(ctx); err != nil {
		return err
	}
	if inviteUpdated {
		go func() {
			tctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = m.TriggerSpokeCheckin(tctx)
		}()
	}
	m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	return nil
}

// ToggleSpoke включает или приостанавливает подключение Узла без удаления конфигурации и ссылки.
func (m *Manager) ToggleSpoke(ctx context.Context, enabled bool) error {
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil {
		return ErrNotConfigured
	}
	sp := cfg.Spoke
	if !enabled && sp.IsEnabled() {
		m.sendSpokeGoodbyeBestEffort(ctx, sp)
	}
	v := enabled
	sp.Enabled = &v
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applySpokeRuntime(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	return nil
}

func (m *Manager) sendSpokeGoodbyeBestEffort(ctx context.Context, sp *SpokeConfig) {
	if sp == nil || sp.HubTunIP == "" || sp.NodeToken == "" {
		return
	}
	gbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := SendGoodbye(gbCtx, sp.HubTunIP, sp.CtrlPort, sp.CtrlPin, sp.NodeToken); err != nil {
		m.logf("goodbye -> %s:%d (best-effort): %v", sp.HubTunIP, sp.CtrlPort, err)
	} else {
		m.logf("goodbye -> %s:%d отправлен", sp.HubTunIP, sp.CtrlPort)
	}
}

func (m *Manager) DisconnectSpoke(ctx context.Context) error {
	cfg := m.store.Get()
	if cfg.Role == RoleSpoke && cfg.Spoke != nil && cfg.Spoke.IsEnabled() {
		m.sendSpokeGoodbyeBestEffort(ctx, cfg.Spoke)
	}
	if err := m.PurgeAll(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleNone})
	return nil
}

// AvailableExits возвращает все доступные туннели для подключения Узла:
// сначала активные клиентские выходы Keenloom (exitreg), затем сторонние туннели NDMS (OpkgTun, Wireguard, OpenVPN, SSTP, L2TP, PPTP, Proxy).
func (m *Manager) AvailableExits(ctx context.Context) []exitreg.ExitDescriptor {
	out := make([]exitreg.ExitDescriptor, 0)
	seen := make(map[string]bool)

	if m.pctx.Exits != nil {
		for _, ex := range m.pctx.Exits.List() {
			if ex.NDMSIface == "" {
				continue
			}
			seen[ex.NDMSIface] = true
			out = append(out, ex)
		}
	}

	// Исключаем собственные интерфейсы Хаба/Узла.
	cfg := m.store.Get()
	if cfg.Spoke != nil && cfg.Spoke.NDMSIface != "" {
		seen[cfg.Spoke.NDMSIface] = true
	}
	if cfg.Hub != nil && cfg.Hub.WG != nil && cfg.Hub.WG.NDMSIface != "" {
		seen[cfg.Hub.WG.NDMSIface] = true
	}

	if m.pctx.OpkgTun != nil {
		tunnels := m.pctx.OpkgTun.ListNDMSTunnels(ctx)
		sort.Slice(tunnels, func(i, j int) bool {
			if tunnels[i].Connected != tunnels[j].Connected {
				return tunnels[i].Connected
			}
			return tunnels[i].NDMSIface < tunnels[j].NDMSIface
		})
		for _, t := range tunnels {
			if t.NDMSIface == "" || seen[t.NDMSIface] {
				continue
			}
			seen[t.NDMSIface] = true
			name := t.Description
			if name == "" {
				name = t.NDMSIface
			}
			state := "down"
			if t.Connected {
				state = "up"
			}
			out = append(out, exitreg.ExitDescriptor{
				InstanceID:  "ndms:" + t.NDMSIface,
				Name:        name,
				Engine:      "ndms",
				Kind:        t.Kind,
				KernelIface: t.KernelIface,
				NDMSIface:   t.NDMSIface,
				LocalAddr:   t.LocalAddr,
				State:       state,
			})
		}
	}
	return out
}

// findExitByNDMSIface ищет активный клиентский выход в реестре по имени NDMS-интерфейса.
func (m *Manager) findExitByNDMSIface(ndmsIface string) (exitreg.ExitDescriptor, bool) {
	if m.pctx.Exits == nil || ndmsIface == "" {
		return exitreg.ExitDescriptor{}, false
	}
	for _, ex := range m.pctx.Exits.List() {
		if ex.NDMSIface == ndmsIface {
			return ex, true
		}
	}
	return exitreg.ExitDescriptor{}, false
}

// findAnyExitByNDMSIface ищет выход сначала в exitreg, а затем среди сторонних туннелей NDMS.
func (m *Manager) findAnyExitByNDMSIface(ctx context.Context, ndmsIface string) (exitreg.ExitDescriptor, bool) {
	if ex, ok := m.findExitByNDMSIface(ndmsIface); ok {
		return ex, true
	}
	for _, ex := range m.AvailableExits(ctx) {
		if ex.NDMSIface == ndmsIface {
			return ex, true
		}
	}
	return exitreg.ExitDescriptor{}, false
}

// deriveExitGateway возвращает IP шлюза туннеля (GatewayIP или .1 из LocalAddr).
func deriveExitGateway(ex exitreg.ExitDescriptor) string {
	if gw := strings.TrimSpace(ex.GatewayIP); gw != "" {
		return gw
	}
	raw := strings.Split(strings.TrimSpace(ex.LocalAddr), "/")[0]
	v4 := net.ParseIP(raw).To4()
	if v4 == nil {
		return ""
	}
	gw := make(net.IP, 4)
	copy(gw, v4)
	gw[3] = 1
	return gw.String()
}

// resolveViaTunnelConfig валидирует и нормализует параметры подключения Узла через туннель.
func (m *Manager) resolveViaTunnelConfig(ctx context.Context, viaIface, requestedMode, requestedEndpoint, prevEndpoint string) (mode, endpoint string, err error) {
	viaIface = strings.TrimSpace(viaIface)
	if viaIface == "" {
		return "", "", nil
	}
	reqMode := strings.ToLower(strings.TrimSpace(requestedMode))
	reqEP := strings.TrimSpace(requestedEndpoint)
	if reqMode == "" {
		if reqEP != "" {
			reqMode = ViaModeCustom
		} else {
			reqMode = ViaModeGateway
		}
	}

	switch reqMode {
	case ViaModeGateway:
		if ex, ok := m.findAnyExitByNDMSIface(ctx, viaIface); ok {
			if gw := deriveExitGateway(ex); gw != "" {
				return ViaModeGateway, gw, nil
			}
		}
		if prev := strings.TrimSpace(prevEndpoint); prev != "" {
			return ViaModeGateway, prev, nil
		}
		return "", "", errors.New("не удалось определить адрес роутера-хаба в выбранном туннеле — дождитесь подключения туннеля или выберите другой вариант")

	case ViaModeTransit:
		return ViaModeTransit, "", nil

	case ViaModeCustom:
		if reqEP == "" {
			return "", "", errors.New("укажите IP-адрес хаба в выбранном туннеле (например, 10.77.66.1 или 192.168.10.1)")
		}
		if err := m.validateNotLocalLAN(ctx, reqEP); err != nil {
			return "", "", err
		}
		return ViaModeCustom, reqEP, nil

	default:
		return "", "", fmt.Errorf("неизвестный режим маршрутизации через туннель: %q", requestedMode)
	}
}

// validateNotLocalLAN защищает от указания IP из собственной локальной сети узла
// (например 192.168.1.1 при совпадающих Bridge0): такой трафик никогда не уйдёт в туннель.
func (m *Manager) validateNotLocalLAN(ctx context.Context, host string) error {
	ip := net.ParseIP(strings.TrimSpace(host)).To4()
	if ip == nil {
		return nil
	}
	for _, s := range m.cachedLAN(ctx) {
		_, ipNet, err := net.ParseCIDR(s.CIDR)
		if err != nil {
			continue
		}
		if ipNet.Contains(ip) {
			return fmt.Errorf("адрес %s принадлежит локальной сети этого роутера (%s) — трафик не пойдёт в туннель; выберите «На роутер-хаб» или укажите шлюз туннеля", ip.String(), s.CIDR)
		}
	}
	return nil
}
