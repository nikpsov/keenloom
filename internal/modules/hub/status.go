package hub

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

// --- Статус и подсказки для Web UI ---

type HubStatusView struct {
	Role         string             `json:"role"`
	HasWireGuard bool               `json:"hasWireGuard"`
	LocalSubnets []ndms.IfaceSubnet `json:"localSubnets"`
	Hub          *HubPublicView     `json:"hub,omitempty"`
	Spoke        *SpokePublicView   `json:"spoke,omitempty"`
}

type HubPublicView struct {
	Name               string             `json:"name"`
	ExternalHost       string             `json:"externalHost"`
	PortalHost         string             `json:"portalHost,omitempty"`
	HubSubnet          string             `json:"hubSubnet"`
	ControlPort        int                `json:"controlPort"`
	LocalSubnets       []string           `json:"localSubnets"`
	Services           []NodeService      `json:"services,omitempty"`
	AutoApproveSubnets bool               `json:"autoApproveSubnets"`
	AllowSpokeToSpoke  bool               `json:"allowSpokeToSpoke"`
	ModelOverride      string             `json:"modelOverride,omitempty"`
	WGEnabled          bool               `json:"wgEnabled"`
	WGIface            string             `json:"wgIface,omitempty"`
	WGListenPort       int                `json:"wgListenPort,omitempty"`
	WGPublicKey        string             `json:"wgPublicKey,omitempty"`
	WGASCEnabled       bool               `json:"wgAscEnabled"`
	HasSavedASC        bool               `json:"hasSavedAsc"`
	WGASC              *ndms.WireGuardASC `json:"wgAsc,omitempty"`
	WGSavedASC         *ndms.WireGuardASC `json:"wgSavedAsc,omitempty"`
	PendingTransport   *PendingTransport  `json:"pendingTransport,omitempty"`
	Nodes              []NodeRuntimeView  `json:"nodes"`
}

type SpokePublicView struct {
	Enabled           bool               `json:"enabled"`
	HubName           string             `json:"hubName"`
	HubHost           string             `json:"hubHost"`
	HubModel          string             `json:"hubModel,omitempty"`
	HubDisplayModel   string             `json:"hubDisplayModel,omitempty"`
	HubModelOverride  string             `json:"hubModelOverride,omitempty"`
	HubOSVersion      string             `json:"hubOsVersion,omitempty"`
	HubKeenloomVer    string             `json:"hubKeenloomVer,omitempty"`
	HubKeenloomPort   int                `json:"hubKeenloomPort,omitempty"`
	HubNDMSHTTPPort   int                `json:"hubNdmsHttpPort,omitempty"`
	ViaExitIface      string             `json:"viaExitIface,omitempty"`
	ViaExitName       string             `json:"viaExitName,omitempty"`
	ViaMode           string             `json:"viaMode,omitempty"`
	EndpointOverride  string             `json:"endpointOverride,omitempty"`
	EffectiveEndpoint string             `json:"effectiveEndpoint,omitempty"`
	Transport         string             `json:"transport"`
	Port              int                `json:"port"`
	HubTunIP          string             `json:"hubTunIp"`
	NodeTunIP         string             `json:"nodeTunIp"`
	Profile           string             `json:"profile"`
	AllowRemoteAdmin  bool               `json:"allowRemoteAdmin"`
	AllowSpokeToSpoke bool               `json:"allowSpokeToSpoke"`
	LocalSubnets      []string           `json:"localSubnets"`
	HubSubnets        []string           `json:"hubSubnets"`
	HubServices       []NodeService      `json:"hubServices,omitempty"`
	HubSubnetNames    map[string]string  `json:"hubSubnetNames,omitempty"`
	HubVirtualSubnet  string             `json:"hubVirtualSubnet,omitempty"`
	RemoteNodeSubnets []string           `json:"remoteNodeSubnets"`
	RemotePeers       []RemotePeerInfo   `json:"remotePeers,omitempty"`
	VirtualSubnet     string             `json:"virtualSubnet,omitempty"`
	NDMSIface         string             `json:"ndmsIface,omitempty"`
	ASC               *ndms.WireGuardASC `json:"asc,omitempty"`
	PendingTransport  *PendingTransport  `json:"pendingTransport,omitempty"`
	Online            bool               `json:"online"`
	LastCheckin       time.Time          `json:"lastCheckin,omitempty"`
	LastError         string             `json:"lastError,omitempty"`
}

func (m *Manager) displayPeerStatus(ctx context.Context, iface string) ([]ndms.WireGuardPeerStats, error) {
	return m.peerStatus.Get(ctx, iface, time.Second, func(ctx context.Context) ([]ndms.WireGuardPeerStats, error) {
		return m.pctx.OpkgTun.GetWireGuardStatus(ctx, iface)
	})
}

func (m *Manager) GetStatus(ctx context.Context) HubStatusView {
	cfg := m.store.Get()
	view := HubStatusView{
		Role:         cfg.Role,
		HasWireGuard: true,
	}
	// Проверяем наличие компонента WireGuard только до первичной настройки,
	// а список LAN-подсетей берём из 5-минутного кэша (без лишних /show/interface в ndm).
	if cfg.Role == RoleNone && m.pctx.OpkgTun != nil {
		view.HasWireGuard = m.pctx.OpkgTun.HasWireGuardComponent(ctx)
	}
	view.LocalSubnets = m.cachedLAN(ctx)

	if cfg.Role == RoleHub && cfg.Hub != nil {
		h := cfg.Hub
		wgStats := map[string]ndms.WireGuardPeerStats{}
		if h.WG != nil && h.WG.Enabled && h.WG.NDMSIface != "" && m.pctx.OpkgTun != nil {
			if stats, err := m.displayPeerStatus(ctx, h.WG.NDMSIface); err == nil {
				for _, st := range stats {
					wgStats[st.PublicKey] = st
				}
			}
		}
		nodes := make([]NodeRuntimeView, 0, len(h.Nodes))
		for _, n := range h.Nodes {
			n = m.nodeWithRuntime(n)
			nv := NodeRuntimeView{
				Services:            n.Services,
				ID:                  n.ID,
				Name:                n.Name,
				Kind:                n.EffectiveKind(),
				ClientScope:         n.ClientScope,
				ClientDNS:           n.ClientDNS,
				PortalAccess:        n.AllowPortalAccess(),
				PortalAdminLinks:    n.ShowPortalAdminLinks(),
				HasPrivateKey:       strings.TrimSpace(n.WGPrivateKey) != "",
				Enabled:             n.Enabled,
				Transport:           n.Transport,
				TunnelIP:            n.TunnelIP,
				Profile:             n.Profile,
				AllowSpokeToSpoke:   n.AllowSpokeToSpoke,
				ApprovedSubnets:     n.ApprovedSubnets,
				PendingSubnets:      n.PendingSubnets,
				SubnetNames:         n.SubnetNames,
				VirtualSubnet:       n.VirtualSubnet,
				VirtualSourceBridge: n.VirtualSourceBridge,
				VirtualSourceCIDR:   n.VirtualSourceCIDR,
				ModelOverride:       n.ModelOverride,
				Meta:                n.Meta,
			}
			// Если узел прислал штатный goodbye, игнорируем старый WG handshake до следующего check-in.
			gracefullyDisconnected := n.IsManaged() && n.Meta != nil && !n.Meta.DisconnectedAt.IsZero() && n.Meta.LastCheckin.IsZero()
			if st, ok := wgStats[n.WGPublicKey]; ok {
				nv.LastHandshake = st.LastHandshake
				nv.RxBytes = st.RxBytes
				nv.TxBytes = st.TxBytes
				nv.RemoteEndpoint = st.Remote
				if !gracefullyDisconnected {
					nv.Online = st.Online
				}
			}
			if n.IsManaged() && !gracefullyDisconnected && !nv.Online && isNodeMetaOnline(n) {
				nv.Online = true
			}
			if !n.Enabled {
				nv.Online = false
			}
			if n.IsManaged() {
				nv.MinutesUp, nv.ObservedMin = m.uptimeSlices(n.ID, time.Now())
				if h.WG != nil && h.WG.Pending != nil && n.SyncedTransportVer == h.WG.Pending.Version {
					nv.TransportReady = true
				}
			}
			nodes = append(nodes, nv)
		}
		hp := &HubPublicView{
			Name:               h.Name,
			ExternalHost:       h.ExternalHost,
			PortalHost:         h.PortalHost,
			HubSubnet:          h.HubSubnet,
			ControlPort:        h.ControlPort,
			LocalSubnets:       h.LocalSubnets,
			Services:           h.Services,
			AutoApproveSubnets: h.AutoApproveSubnets,
			AllowSpokeToSpoke:  h.AllowSpokeToSpoke,
			ModelOverride:      h.ModelOverride,
			Nodes:              nodes,
		}
		if h.WG != nil {
			hp.WGEnabled = h.WG.Enabled
			hp.WGIface = h.WG.NDMSIface
			hp.WGListenPort = h.WG.ListenPort
			hp.WGPublicKey = h.WG.PublicKey
			hp.WGASCEnabled = h.WG.IsASCEnabled()
			hp.HasSavedASC = h.WG.ASC.IsSet()
			hp.WGASC = h.WG.EffectiveASC()
			hp.WGSavedASC = h.WG.ASC
			hp.PendingTransport = h.WG.Pending
		}
		view.Hub = hp
	} else if cfg.Role == RoleSpoke && cfg.Spoke != nil {
		sp := cfg.Spoke
		enabled := sp.IsEnabled()
		m.mu.Lock()
		lastCheckin := m.lastSpokeCheckin
		lastErr := m.lastSpokeErr
		m.mu.Unlock()

		online := false
		if enabled {
			online = !lastCheckin.IsZero() && time.Since(lastCheckin) < 150*time.Second
			if !online && sp.Transport == TransportNDMSWG && sp.NDMSIface != "" && m.pctx.OpkgTun != nil {
				if stats, err := m.displayPeerStatus(ctx, sp.NDMSIface); err == nil && len(stats) > 0 {
					online = stats[0].Online
				}
			}
		}
		effHost := sp.HubHost
		viaMode := sp.EffectiveViaMode()
		if sp.ViaExitIface != "" && viaMode != ViaModeTransit {
			if viaMode == ViaModeGateway {
				if ex, ok := m.findExitByNDMSIface(sp.ViaExitIface); ok {
					if gw := deriveExitGateway(ex); gw != "" {
						effHost = gw
					}
				}
			}
			if effHost == sp.HubHost && sp.EndpointOverride != "" {
				effHost = sp.EndpointOverride
			}
		}
		effEndpoint := ""
		if effHost != "" && sp.Port > 0 {
			effEndpoint = fmt.Sprintf("%s:%d", effHost, sp.Port)
		}
		remotePeers := make([]RemotePeerInfo, len(sp.RemotePeers))
		m.rtMu.RLock()
		for i, rp := range sp.RemotePeers {
			rp.MinutesUp = nil
			rp.ObservedMin = nil
			if pu, ok := m.peerUptime[rp.ID]; ok {
				rp.MinutesUp = pu.minutesUp
				rp.ObservedMin = pu.observedMin
			}
			remotePeers[i] = rp
		}
		m.rtMu.RUnlock()

		view.Spoke = &SpokePublicView{
			Enabled:           enabled,
			HubName:           sp.HubName,
			HubHost:           sp.HubHost,
			HubModel:          sp.HubModel,
			HubDisplayModel:   sp.HubDisplayModel,
			HubModelOverride:  sp.HubModelOverride,
			HubOSVersion:      sp.HubOSVersion,
			HubKeenloomVer:    sp.HubKeenloomVer,
			HubKeenloomPort:   sp.HubKeenloomPort,
			HubNDMSHTTPPort:   sp.HubNDMSHTTPPort,
			ViaExitIface:      sp.ViaExitIface,
			ViaExitName:       sp.ViaExitName,
			ViaMode:           viaMode,
			EndpointOverride:  sp.EndpointOverride,
			EffectiveEndpoint: effEndpoint,
			Transport:         sp.Transport,
			Port:              sp.Port,
			HubTunIP:          sp.HubTunIP,
			NodeTunIP:         sp.NodeTunIP,
			Profile:           sp.Profile,
			AllowRemoteAdmin:  sp.AllowRemoteAdmin,
			AllowSpokeToSpoke: sp.AllowSpokeToSpoke,
			LocalSubnets:      sp.LocalSubnets,
			HubSubnets:        sp.HubSubnets,
			HubServices:       sp.HubServices,
			HubSubnetNames:    sp.HubSubnetNames,
			HubVirtualSubnet:  sp.HubVirtualSubnet,
			RemoteNodeSubnets: sp.RemoteNodeSubnets,
			RemotePeers:       remotePeers,
			VirtualSubnet:     sp.VirtualSubnet,
			NDMSIface:         sp.NDMSIface,
			ASC:               sp.ASC,
			PendingTransport:  sp.PendingTransport,
			Online:            online,
			LastCheckin:       lastCheckin,
			LastError:         lastErr,
		}
	}
	return view
}

type SuggestView struct {
	ExternalHost string             `json:"externalHost"`
	HubSubnet    string             `json:"hubSubnet"`
	WGPort       int                `json:"wgPort"`
	ControlPort  int                `json:"controlPort"`
	HasWireGuard bool               `json:"hasWireGuard"`
	LocalSubnets []ndms.IfaceSubnet `json:"localSubnets"`
}

func (m *Manager) Suggest(ctx context.Context) SuggestView {
	res := SuggestView{
		HubSubnet:    DefaultHubSubnet,
		WGPort:       pickFreeUDPPort(DefaultWGPort),
		ControlPort:  pickFreeTCPPort(DefaultControlPort),
		HasWireGuard: true,
	}
	if m.pctx.OpkgTun != nil {
		res.HasWireGuard = m.pctx.OpkgTun.HasWireGuardComponent(ctx)
		if host := m.pctx.OpkgTun.GetKeenDNS(ctx); host != "" {
			res.ExternalHost = host
		} else if wans, err := m.pctx.OpkgTun.ListWANs(ctx); err == nil {
			// Выбираем только публичный IPv4 (приоритет — DefaultGW), никогда не подставляем серые 172.16/10/192.168.
			for _, w := range wans {
				if w.Connected && w.DefaultGW && netctrl.IsPublicIPv4(w.Address) {
					res.ExternalHost = w.Address
					break
				}
			}
			if res.ExternalHost == "" {
				for _, w := range wans {
					if w.Connected && netctrl.IsPublicIPv4(w.Address) {
						res.ExternalHost = w.Address
						break
					}
				}
			}
		}
		if subs, err := m.pctx.OpkgTun.ListInterfaceSubnets(ctx); err == nil {
			var used []string
			for _, s := range subs {
				used = append(used, s.CIDR)
				if isLANInterface(s.Name) {
					res.LocalSubnets = append(res.LocalSubnets, s)
				}
			}
			// Подбираем неконфликтующую /16-базу 10.100..150.0.1/24 (чтобы 10.X.N.0/24 тоже были свободны).
			for second := 100; second < 150; second++ {
				cand16 := fmt.Sprintf("10.%d.0.0/16", second)
				if !overlapsAny(cand16, used) {
					res.HubSubnet = fmt.Sprintf("10.%d.0.1/24", second)
					break
				}
			}
		}
	}
	return res
}

func (m *Manager) Summary() components.RuntimeSummary {
	cfg := m.store.Get()
	switch cfg.Role {
	case RoleHub:
		if cfg.Hub == nil {
			break
		}
		total := len(cfg.Hub.Nodes)
		active := 0
		for _, n := range cfg.Hub.Nodes {
			if isNodeMetaOnline(m.nodeWithRuntime(n)) {
				active++
			}
		}
		badge := "Хаб"
		if total > 0 {
			badge = fmt.Sprintf("%d/%d", active, total)
		}
		health := "ok"
		if total == 0 {
			health = "idle"
		}
		return components.RuntimeSummary{
			BadgeText:   badge,
			ActiveCount: active,
			TotalCount:  total,
			Health:      health,
			Counts: map[string]int{
				"nodes":  total,
				"online": active,
			},
		}
	case RoleSpoke:
		enabled := cfg.Spoke != nil && cfg.Spoke.IsEnabled()
		m.mu.Lock()
		ok := enabled && !m.lastSpokeCheckin.IsZero() && time.Since(m.lastSpokeCheckin) < 150*time.Second
		hasErr := enabled && m.lastSpokeErr != ""
		m.mu.Unlock()
		health := "idle"
		active := 0
		if ok {
			health = "ok"
			active = 1
		} else if hasErr {
			health = "degraded"
		}
		return components.RuntimeSummary{
			BadgeText:   "Узел",
			ActiveCount: active,
			TotalCount:  1,
			Health:      health,
		}
	}
	return components.RuntimeSummary{Health: "idle"}
}

func isNodeMetaOnline(n HubNode) bool {
	if !n.Enabled || n.Meta == nil {
		return false
	}
	if !n.Meta.DisconnectedAt.IsZero() && n.Meta.LastCheckin.IsZero() {
		return false
	}
	return !n.Meta.LastCheckin.IsZero() && time.Since(n.Meta.LastCheckin) < nodeOnlineTimeout
}
