package hub

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/skip2/go-qrcode"
)

// NodeWGConfigResponse — готовый WireGuard/AmneziaWG конфиг, QR-код и команды CLI KeeneticOS
// для устройств (телефон / ПК) и роутеров без Entware.
type NodeWGConfigResponse struct {
	NodeID              string   `json:"nodeId"`
	Name                string   `json:"name"`
	Kind                string   `json:"kind"`
	Filename            string   `json:"filename"`
	Config              string   `json:"config"`
	QRCodeDataURL       string   `json:"qrCodeDataUrl,omitempty"`
	PortalURL           string   `json:"portalUrl,omitempty"`
	PortalHostURL       string   `json:"portalHostUrl,omitempty"`
	PortalQRCodeDataURL string   `json:"portalQrCodeDataUrl,omitempty"`
	KeeneticCLI         string   `json:"keeneticCli,omitempty"`
	KeeneticCLIFull     string   `json:"keeneticCliFull,omitempty"`
	KeeneticIface       string   `json:"keeneticIface,omitempty"`
	ASCEnabled          bool     `json:"ascEnabled"`
	HasPrivateKey       bool     `json:"hasPrivateKey"`
	AllowedIPs          []string `json:"allowedIps"`
	Warnings            []string `json:"warnings,omitempty"`
}

var wgIfaceRe = regexp.MustCompile(`^Wireguard[0-9]{1,2}$`)

func sanitizeKeeneticIface(raw string) string {
	s := strings.TrimSpace(raw)
	if wgIfaceRe.MatchString(s) {
		return s
	}
	return "Wireguard0"
}

func sanitizeConfFilename(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "keenloom-hub"
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out + ".conf"
}

// BuildNodeWGConfig формирует `.conf`, QR-код (PNG data URL) и команды CLI KeeneticOS
// для выбранного узла / устройства Хаба.
func (m *Manager) BuildNodeWGConfig(nodeID, keeneticIface string) (*NodeWGConfigResponse, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil || cfg.Hub.WG == nil {
		return nil, ErrNotConfigured
	}
	idx := findNodeIdx(cfg.Hub.Nodes, nodeID)
	if idx < 0 {
		return nil, ErrNodeNotFound
	}
	h := cfg.Hub
	n := h.Nodes[idx]
	if h.WG.PublicKey == "" || h.ExternalHost == "" || h.WG.ListenPort <= 0 {
		return nil, errors.New("WireGuard Хаба ещё не настроен")
	}

	iface := sanitizeKeeneticIface(keeneticIface)
	asc := h.WG.EffectiveASC()
	ascEnabled := asc.IsSet()
	hasPriv := strings.TrimSpace(n.WGPrivateKey) != ""
	allowed := computePeerClientAllowedIPs(h, n)

	var warnings []string
	if ascEnabled {
		warnings = append(warnings, "На Хабе включена обфускация AmneziaWG — на телефоне и ПК используйте приложение AmneziaWG (обычный WireGuard не подключится).")
	}
	if !hasPriv {
		warnings = append(warnings, "Указан собственный публичный ключ — вставьте свой PrivateKey в секцию [Interface] перед импортом.")
	}
	if n.IsManualRouter() && len(n.ApprovedSubnets) == 0 && (n.Profile == ProfileHubToSpoke || n.Profile == ProfileBidirectional) {
		warnings = append(warnings, "Для роутера не указаны его домашние подсети — в настройках роутера укажите, например, 192.168.2.0/24, чтобы к его устройствам можно было подключаться.")
	}

	privVal := n.WGPrivateKey
	if !hasPriv {
		privVal = "<ВСТАВЬТЕ_ВАШ_PRIVATE_KEY>"
	}

	hubTunIP, _, _ := ndms.CIDRToIPMask(h.HubSubnet)
	if hubTunIP == "" {
		hubTunIP = strings.Split(h.HubSubnet, "/")[0]
	}
	listenPort := 9000
	if m.pctx.Settings != nil {
		if lp := m.pctx.Settings.Get().ListenPort; lp > 0 {
			listenPort = lp
		}
	}
	var portalURL, portalHostURL, portalQR string
	if n.IsDevice() && n.AllowPortalAccess() && hubTunIP != "" {
		portalURL = fmt.Sprintf("http://%s:%d/portal", hubTunIP, listenPort)
		if ph := strings.TrimSpace(h.PortalHost); ph != "" {
			portalHostURL = fmt.Sprintf("http://%s:%d/portal", ph, listenPort)
		}
		if png, err := qrcode.Encode(portalURL, qrcode.Medium, 220); err == nil {
			portalQR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}

	var conf strings.Builder
	if portalURL != "" {
		if portalHostURL != "" {
			fmt.Fprintf(&conf, "# Портал Хаба: %s (%s)\n", portalHostURL, portalURL)
		} else {
			fmt.Fprintf(&conf, "# Портал Хаба: %s\n", portalURL)
		}
	}
	conf.WriteString("[Interface]\n")
	fmt.Fprintf(&conf, "PrivateKey = %s\n", privVal)
	fmt.Fprintf(&conf, "Address = %s/32\n", n.TunnelIP)
	if n.IsDevice() {
		dns := strings.TrimSpace(n.ClientDNS)
		if dns == "" {
			if hubTunIP != "" {
				dns = hubTunIP
			} else if n.EffectiveClientScope() == ClientScopeInternet {
				dns = "1.1.1.1"
			}
		}
		if dns != "" {
			fmt.Fprintf(&conf, "DNS = %s\n", dns)
		}
	}
	conf.WriteString("MTU = 1360\n")
	if ascEnabled {
		fmt.Fprintf(&conf, "Jc = %d\n", asc.Jc)
		fmt.Fprintf(&conf, "Jmin = %d\n", asc.Jmin)
		fmt.Fprintf(&conf, "Jmax = %d\n", asc.Jmax)
		fmt.Fprintf(&conf, "S1 = %d\n", asc.S1)
		fmt.Fprintf(&conf, "S2 = %d\n", asc.S2)
		fmt.Fprintf(&conf, "H1 = %d\n", asc.H1)
		fmt.Fprintf(&conf, "H2 = %d\n", asc.H2)
		fmt.Fprintf(&conf, "H3 = %d\n", asc.H3)
		fmt.Fprintf(&conf, "H4 = %d\n", asc.H4)
	}
	conf.WriteString("\n[Peer]\n")
	fmt.Fprintf(&conf, "PublicKey = %s\n", h.WG.PublicKey)
	fmt.Fprintf(&conf, "Endpoint = %s:%d\n", h.ExternalHost, h.WG.ListenPort)
	fmt.Fprintf(&conf, "AllowedIPs = %s\n", strings.Join(allowed, ", "))
	conf.WriteString("PersistentKeepalive = 25\n")

	confStr := conf.String()
	var qrDataURL string
	if hasPriv {
		if png, err := qrcode.Encode(confStr, qrcode.Medium, 256); err == nil {
			qrDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}

	res := &NodeWGConfigResponse{
		NodeID:              n.ID,
		Name:                n.Name,
		Kind:                n.EffectiveKind(),
		Filename:            sanitizeConfFilename(n.Name),
		Config:              confStr,
		QRCodeDataURL:       qrDataURL,
		PortalURL:           portalURL,
		PortalHostURL:       portalHostURL,
		PortalQRCodeDataURL: portalQR,
		KeeneticIface:       iface,
		ASCEnabled:          ascEnabled,
		HasPrivateKey:       hasPriv,
		AllowedIPs:          allowed,
		Warnings:            warnings,
	}

	if n.IsManualRouter() {
		res.KeeneticCLI = buildKeeneticPostImportCLI(iface, n, asc, allowed)
		res.KeeneticCLIFull = buildKeeneticFullCLI(iface, h, n, privVal, asc, allowed)
	}

	return res, nil
}

// computePeerClientAllowedIPs вычисляет AllowedIPs для клиентской стороны (.conf) устройства или ручного роутера.
func computePeerClientAllowedIPs(h *HubConfig, n HubNode) []string {
	if n.IsDevice() {
		if n.EffectiveClientScope() == ClientScopeInternet {
			return []string{"0.0.0.0/0"}
		}
		var out []string
		seen := map[string]bool{}
		add := func(cidr string) {
			c := strings.TrimSpace(cidr)
			if c == "" || seen[c] {
				return
			}
			seen[c] = true
			out = append(out, c)
		}
		if hubNet := canonicalNetworkCIDR(h.HubSubnet); hubNet != "" {
			add(hubNet)
		}
		for _, s := range h.LocalSubnets {
			add(s)
		}
		if virt := DeriveHubVirtualSubnet(h.HubSubnet); virt != "" {
			add(virt)
		}
		if n.EffectiveClientScope() == ClientScopeAllHub {
			for _, other := range h.Nodes {
				if other.ID == n.ID || !other.Enabled || other.IsDevice() {
					continue
				}
				if other.Profile != ProfileHubToSpoke && other.Profile != ProfileBidirectional {
					continue
				}
				for _, s := range effectiveNodeSubnets(other) {
					add(s)
				}
			}
		}
		return out
	}

	// manual_router (или обычный узел для справки)
	var out []string
	seen := map[string]bool{}
	ownSubnets := map[string]bool{}
	for _, s := range n.ApprovedSubnets {
		if c := canonicalNetworkCIDR(s); c != "" {
			ownSubnets[c] = true
		}
	}
	add := func(cidr string) {
		c := strings.TrimSpace(cidr)
		if c == "" || seen[c] || ownSubnets[c] {
			return
		}
		seen[c] = true
		out = append(out, c)
	}
	if hubIP, _, err := ndms.CIDRToIPMask(h.HubSubnet); err == nil && hubIP != "" {
		add(hubIP + "/32")
	}
	if n.Profile == ProfileBidirectional {
		for _, s := range h.LocalSubnets {
			add(s)
		}
		if virt := DeriveHubVirtualSubnet(h.HubSubnet); virt != "" {
			add(virt)
		}
		if h.AllowSpokeToSpoke && n.AllowSpokeToSpoke {
			for _, other := range h.Nodes {
				if other.ID == n.ID || !other.Enabled || other.IsDevice() {
					continue
				}
				if !other.AllowSpokeToSpoke || other.Profile != ProfileBidirectional {
					continue
				}
				for _, s := range effectiveNodeSubnets(other) {
					add(s)
				}
			}
		}
	}
	return out
}

func canonicalNetworkCIDR(raw string) string {
	canon, _, _, err := ndms.NormalizeNetworkCIDR(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return canon
}

func cidrToIPMaskArgs(cidr string) (string, string, bool) {
	_, ipNet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ipNet == nil || ipNet.IP.To4() == nil {
		return "", "", false
	}
	m := ipNet.Mask
	if len(m) != 4 {
		return "", "", false
	}
	return ipNet.IP.To4().String(), fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3]), true
}

// buildKeeneticPostImportCLI возвращает короткий список команд CLI KeeneticOS,
// которые нужно выполнить ПОСЛЕ импорта .conf через веб-интерфейс роутера.
func buildKeeneticPostImportCLI(iface string, n HubNode, asc *ndms.WireGuardASC, allowed []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "interface %s\n", iface)
	b.WriteString("  security-level private\n")
	if n.Profile == ProfileHubToSpoke {
		b.WriteString("  ip nat\n")
	}
	if asc.IsSet() {
		fmt.Fprintf(&b, "  wireguard asc %d %d %d %d %d %d %d %d %d\n",
			asc.Jc, asc.Jmin, asc.Jmax, asc.S1, asc.S2, asc.H1, asc.H2, asc.H3, asc.H4)
	}
	b.WriteString("  up\n")
	b.WriteString("exit\n")
	for _, cidr := range allowed {
		if ip, mask, ok := cidrToIPMaskArgs(cidr); ok {
			fmt.Fprintf(&b, "ip route %s %s %s auto\n", ip, mask, iface)
		}
	}
	b.WriteString("system configuration save\n")
	return b.String()
}

// buildKeeneticFullCLI возвращает полную последовательность команд CLI KeeneticOS
// для создания WireGuard-туннеля к Хабу без импорта файла.
func buildKeeneticFullCLI(iface string, h *HubConfig, n HubNode, privKey string, asc *ndms.WireGuardASC, allowed []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "interface %s\n", iface)
	fmt.Fprintf(&b, "  description \"kl-hub // %s\"\n", strings.ReplaceAll(h.Name, `"`, ""))
	b.WriteString("  security-level private\n")
	fmt.Fprintf(&b, "  ip address %s 255.255.255.255\n", n.TunnelIP)
	b.WriteString("  ip mtu 1360\n")
	b.WriteString("  ip tcp adjust-mss pmtu\n")
	if n.Profile == ProfileHubToSpoke {
		b.WriteString("  ip nat\n")
	}
	fmt.Fprintf(&b, "  wireguard private-key %s\n", privKey)
	if asc.IsSet() {
		fmt.Fprintf(&b, "  wireguard asc %d %d %d %d %d %d %d %d %d\n",
			asc.Jc, asc.Jmin, asc.Jmax, asc.S1, asc.S2, asc.H1, asc.H2, asc.H3, asc.H4)
	}
	fmt.Fprintf(&b, "  wireguard peer %s\n", h.WG.PublicKey)
	fmt.Fprintf(&b, "    endpoint %s:%d\n", h.ExternalHost, h.WG.ListenPort)
	b.WriteString("    keepalive-interval 25\n")
	for _, cidr := range allowed {
		if ip, mask, ok := cidrToIPMaskArgs(cidr); ok {
			fmt.Fprintf(&b, "    allow-ips %s %s\n", ip, mask)
		}
	}
	b.WriteString("  exit\n")
	b.WriteString("  up\n")
	b.WriteString("exit\n")
	for _, cidr := range allowed {
		if ip, mask, ok := cidrToIPMaskArgs(cidr); ok {
			fmt.Fprintf(&b, "ip route %s %s %s auto\n", ip, mask, iface)
		}
	}
	b.WriteString("system configuration save\n")
	return b.String()
}
