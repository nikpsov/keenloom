package hub

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/version"
)

// PortalNodeView — безопасное read-only представление узла для страницы /portal (без секретов и настроек).
type PortalNodeView struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Kind                string            `json:"kind"`
	TunnelIP            string            `json:"tunnelIp"`
	Profile             string            `json:"profile"`
	Online              bool              `json:"online"`
	Model               string            `json:"model,omitempty"`
	OSVersion           string            `json:"osVersion,omitempty"`
	KeenloomVer         string            `json:"keenloomVer,omitempty"`
	RemoteAdmin         bool              `json:"remoteAdmin,omitempty"`
	KeenloomPort        int               `json:"keenloomPort,omitempty"`
	NDMSHTTPPort        int               `json:"ndmsHttpPort,omitempty"`
	ApprovedSubnets     []string          `json:"approvedSubnets,omitempty"`
	SubnetNames         map[string]string `json:"subnetNames,omitempty"`
	VirtualSubnet       string            `json:"virtualSubnet,omitempty"`
	VirtualSourceBridge string            `json:"virtualSourceBridge,omitempty"`
	VirtualSourceCIDR   string            `json:"virtualSourceCidr,omitempty"`
	Services            []NodeService     `json:"services,omitempty"`
	MinutesUp           []*int            `json:"minutesUp,omitempty"`
	ObservedMin         []*int            `json:"observedMin,omitempty"`
}

// PortalView — ответ GET /api/portal/hub для клиентского устройства (телефон / ПК) или администратора.
type PortalView struct {
	HubName          string            `json:"hubName"`
	HubTunnelIP      string            `json:"hubTunnelIp"`
	HubModel         string            `json:"hubModel,omitempty"`
	HubOSVersion     string            `json:"hubOsVersion,omitempty"`
	HubKeenloomVer   string            `json:"hubKeenloomVer,omitempty"`
	HubKeenloomPort  int               `json:"hubKeenloomPort,omitempty"`
	HubNDMSHTTPPort  int               `json:"hubNdmsHttpPort,omitempty"`
	HubLocalSubnets  []string          `json:"hubLocalSubnets,omitempty"`
	HubSubnetNames   map[string]string `json:"hubSubnetNames,omitempty"`
	HubVirtualSubnet string            `json:"hubVirtualSubnet,omitempty"`
	HubServices      []NodeService     `json:"hubServices,omitempty"`
	PortalHost       string            `json:"portalHost,omitempty"`
	ViewerName       string            `json:"viewerName"`
	ClientScope      string            `json:"clientScope"`
	ShowAdminLinks   bool              `json:"showAdminLinks"`
	Nodes            []PortalNodeView  `json:"nodes"`
}

func extractRemoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}

// GetPortalView проверяет право доступа (сессия администратора или туннельный IP активного device)
// и возвращает read-only снимок Хаба и доступных узлов.
func (m *Manager) GetPortalView(ctx context.Context, remoteAddr string, isAdmin bool) (*PortalView, int, string) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return nil, http.StatusNotFound, "Хаб не настроен на этом роутере"
	}
	h := cfg.Hub

	var viewerName, scope string
	var showAdmin bool
	if isAdmin {
		viewerName = "Администратор"
		scope = ClientScopeAllHub
		showAdmin = true
	} else {
		remoteIP := extractRemoteIP(remoteAddr)
		if remoteIP == "" {
			return nil, http.StatusForbidden, "Доступ к порталу разрешён только с подключённого устройства Хаба или после входа в Keenloom."
		}
		var matched *HubNode
		for i := range h.Nodes {
			n := &h.Nodes[i]
			if n.Enabled && n.IsDevice() && n.AllowPortalAccess() && n.TunnelIP == remoteIP {
				matched = n
				break
			}
		}
		if matched == nil {
			return nil, http.StatusForbidden, "Доступ к порталу разрешён только с подключённого устройства Хаба или после входа в Keenloom."
		}
		viewerName = matched.Name
		scope = matched.EffectiveClientScope()
		showAdmin = matched.ShowPortalAdminLinks()
	}

	hubTunIP, _, _ := ndms.CIDRToIPMask(h.HubSubnet)
	if hubTunIP == "" {
		hubTunIP = strings.Split(h.HubSubnet, "/")[0]
	}

	hubModel := strings.TrimSpace(h.ModelOverride)
	var hubOS string
	if info := m.cachedRouterInfo(ctx); info.Model != "" || info.DisplayModel != "" || info.Release != "" {
		if hubModel == "" {
			if info.DisplayModel != "" {
				hubModel = info.DisplayModel
			} else {
				hubModel = info.Model
			}
		}
		hubOS = info.Release
	}

	var hubKLPort, hubNDMSPort int
	if showAdmin {
		if m.pctx.Settings != nil {
			hubKLPort = m.pctx.Settings.Get().ListenPort
		}
		if m.pctx.OpkgTun != nil {
			if hp, ok := m.pctx.OpkgTun.GetHTTPPort(ctx); ok {
				hubNDMSPort = hp
			}
		}
	}

	subnetNames := map[string]string{}
	for _, ls := range m.cachedLAN(ctx) {
		label := strings.TrimSpace(ls.Description)
		if label == "" {
			label = ls.Name
		}
		if ls.CIDR != "" && label != "" {
			subnetNames[ls.CIDR] = label
		}
	}

	wgStats := map[string]ndms.WireGuardPeerStats{}
	if scope != ClientScopeHubLAN && h.WG != nil && h.WG.Enabled && h.WG.NDMSIface != "" && m.pctx.OpkgTun != nil {
		if stats, err := m.displayPeerStatus(ctx, h.WG.NDMSIface); err == nil {
			for _, st := range stats {
				wgStats[st.PublicKey] = st
			}
		}
	}

	nodes := make([]PortalNodeView, 0)
	if scope != ClientScopeHubLAN {
		now := time.Now()
		for _, n := range h.Nodes {
			if !n.Enabled || n.IsDevice() {
				continue
			}
			n = m.nodeWithRuntime(n)
			online := false
			gracefullyDisconnected := n.IsManaged() && n.Meta != nil && !n.Meta.DisconnectedAt.IsZero() && n.Meta.LastCheckin.IsZero()
			if st, ok := wgStats[n.WGPublicKey]; ok && !gracefullyDisconnected {
				online = st.Online
			}
			if n.IsManaged() && !gracefullyDisconnected && !online && isNodeMetaOnline(n) {
				online = true
			}
			model := strings.TrimSpace(n.ModelOverride)
			var osVer, klVer string
			var remoteAdmin bool
			var klPort, ndmsPort int
			if n.Meta != nil {
				if model == "" {
					if n.Meta.DisplayModel != "" {
						model = n.Meta.DisplayModel
					} else {
						model = n.Meta.Model
					}
				}
				osVer = n.Meta.OSVersion
				klVer = n.Meta.KeenloomVer
				if showAdmin {
					remoteAdmin = n.Meta.RemoteAdmin
					klPort = n.Meta.KeenloomPort
					ndmsPort = n.Meta.NDMSHTTPPort
				}
			}
			pv := PortalNodeView{
				ID:                  n.ID,
				Name:                n.Name,
				Kind:                n.EffectiveKind(),
				TunnelIP:            n.TunnelIP,
				Profile:             n.Profile,
				Online:              online,
				Model:               model,
				OSVersion:           osVer,
				KeenloomVer:         klVer,
				RemoteAdmin:         remoteAdmin,
				KeenloomPort:        klPort,
				NDMSHTTPPort:        ndmsPort,
				ApprovedSubnets:     n.ApprovedSubnets,
				SubnetNames:         n.SubnetNames,
				VirtualSubnet:       n.VirtualSubnet,
				VirtualSourceBridge: n.VirtualSourceBridge,
				VirtualSourceCIDR:   n.VirtualSourceCIDR,
				Services:            n.Services,
			}
			if n.IsManaged() {
				pv.MinutesUp, pv.ObservedMin = m.uptimeSlices(n.ID, now)
			}
			nodes = append(nodes, pv)
		}
	}

	return &PortalView{
		HubName:          h.Name,
		HubTunnelIP:      hubTunIP,
		HubModel:         hubModel,
		HubOSVersion:     hubOS,
		HubKeenloomVer:   version.Version,
		HubKeenloomPort:  hubKLPort,
		HubNDMSHTTPPort:  hubNDMSPort,
		HubLocalSubnets:  h.LocalSubnets,
		HubSubnetNames:   subnetNames,
		HubVirtualSubnet: DeriveHubVirtualSubnet(h.HubSubnet),
		HubServices:      h.Services,
		PortalHost:       h.PortalHost,
		ViewerName:       viewerName,
		ClientScope:      scope,
		ShowAdminLinks:   showAdmin,
		Nodes:            nodes,
	}, http.StatusOK, ""
}

func (h *apiHandlers) Portal(w http.ResponseWriter, r *http.Request, isAdmin func(*http.Request) bool) {
	admin := isAdmin != nil && isAdmin(r)
	view, status, errMsg := h.mgr.GetPortalView(r.Context(), r.RemoteAddr, admin)
	if status != http.StatusOK {
		code := "FORBIDDEN"
		if status == http.StatusNotFound {
			code = "NOT_FOUND"
		}
		writeError(w, status, errMsg, code)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
