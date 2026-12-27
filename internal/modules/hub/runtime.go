package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

// --- Применение рантайма Хаба и Узла ---

func (m *Manager) applyHubRuntime(ctx context.Context) error {
	defer m.peerStatus.Clear()
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return nil
	}
	hubCfg := cfg.Hub
	m.setRoutePlans()
	hubTunIP, hubMask, err := ndms.CIDRToIPMask(hubCfg.HubSubnet)
	if err != nil {
		return err
	}
	certPath, keyPath, _, err := EnsureHubTLS(m.stateDir, hubTunIP)
	if err != nil {
		return err
	}

	// Запускаем Control API (если ещё не запущен).
	m.mu.Lock()
	if m.ctrlSrv == nil {
		srv, err := startControlServer(hubCfg.ControlPort, certPath, keyPath, m.handleCheckin, m.handleGoodbye)
		if err != nil {
			m.mu.Unlock()
			return err
		}
		m.ctrlSrv = srv
	}
	m.startHubUptimeLoopLocked()
	m.mu.Unlock()

	if hubCfg.AppliedRoutes == nil {
		hubCfg.AppliedRoutes = map[string][]string{}
	}

	var fwRules []netctrl.HubFirewallRule
	if hubCfg.WG != nil && hubCfg.WG.Enabled {
		peers := buildWGHubPeers(hubCfg)
		if m.pctx.OpkgTun != nil && hubCfg.WG.NDMSIface != "" {
			if err := m.ensureWGUp(ctx, &hubCfg.WG.NDMSIface, ndms.WireGuardSpec{
				Name:        hubCfg.WG.NDMSIface,
				Description: ndms.Desc(ndms.DescHub, hubCfg.Name),
				PrivateKey:  hubCfg.WG.PrivateKey,
				ListenPort:  hubCfg.WG.ListenPort,
				IP:          hubTunIP,
				Mask:        hubMask,
				MTU:         1360,
				ASC:         hubCfg.WG.EffectiveASC(),
				Peers:       peers,
			}); err != nil {
				m.logf("EnsureWireGuardUp(%s) error: %v", hubCfg.WG.NDMSIface, err)
			} else {
				m.logf("Хаб %s (%s :%d, asc=%v, peers=%d) применён", hubCfg.Name, hubCfg.WG.NDMSIface, hubCfg.WG.ListenPort, hubCfg.WG.IsASCEnabled(), len(peers))
			}
			hubCfg.WG.KernelIface = m.pctx.OpkgTun.ResolveKernelName(ctx, hubCfg.WG.NDMSIface)

			desiredRoutes := collectHubRoutesForTransport(hubCfg, TransportNDMSWG)
			prevRoutes := hubCfg.AppliedRoutes[hubCfg.WG.NDMSIface]
			applied, err := m.pctx.OpkgTun.ReconcileRoutes(ctx, hubCfg.WG.NDMSIface, desiredRoutes, prevRoutes)
			if err != nil {
				m.logf("SyncRoutes(%s) error: %v", hubCfg.WG.NDMSIface, err)
			} else if len(desiredRoutes) > 0 {
				m.logf("Маршруты Хаба (%s): %s", hubCfg.WG.NDMSIface, strings.Join(desiredRoutes, ", "))
			}
			hubCfg.AppliedRoutes[hubCfg.WG.NDMSIface] = applied
			m.setRoutePlans(ndms.RoutePlan{Interface: hubCfg.WG.KernelIface, Desired: desiredRoutes, Applied: applied})
		}

		fwRule := buildHubFirewallRule(hubCfg, "wg", hubCfg.WG.KernelIface, hubCfg.WG.ListenPort, nil, 0, TransportNDMSWG)
		// Симметричный 1:1 NETMAP для основного LAN-сегмента Хаба (например 10.100.1.0/24 -> 192.168.1.0/24),
		// чтобы узлы с совпадающей локальной подсетью могли обращаться к устройствам Хаба.
		if hubReal := m.resolvePrimaryHubLAN(ctx, hubCfg); hubReal != "" {
			fwRule.NetmapRealCIDR = hubReal
			fwRule.NetmapVirtualCIDR = DeriveHubVirtualSubnet(hubCfg.HubSubnet)
		}
		// Открываем веб-панели Хаба (KeenLoom + Keenetic) со стороны туннеля для узлов с объединением подсетей.
		var listenPort int
		if m.pctx.Settings != nil {
			if lp := m.pctx.Settings.Get().ListenPort; lp > 0 {
				listenPort = lp
				fwRule.AdminPorts = append(fwRule.AdminPorts, lp)
			}
		}
		if listenPort > 0 {
			fwRule.PortalIP = DerivePortalIP(hubCfg.HubSubnet)
			fwRule.PortalListenPort = listenPort
		}
		if m.pctx.OpkgTun != nil {
			if hp, ok := m.pctx.OpkgTun.GetHTTPPort(ctx); ok && hp > 0 {
				fwRule.AdminPorts = append(fwRule.AdminPorts, hp)
			}
		}
		fwRules = append(fwRules, fwRule)
	}

	// Синхронизируем локальное DNS-имя Хаба (например hub.keenloom.net -> 10.100.0.254) в KeeneticOS
	// только при изменении имени или IP, чтобы не писать startup-config на flash при каждом применении.
	if m.pctx.OpkgTun != nil {
		portalIP := DerivePortalIP(hubCfg.HubSubnet)
		desiredHost := strings.TrimSpace(hubCfg.PortalHost)
		if hubCfg.AppliedPortalHost != "" && hubCfg.AppliedPortalHost != desiredHost {
			if err := m.pctx.OpkgTun.RemoveStaticHost(ctx, hubCfg.AppliedPortalHost); err != nil {
				m.logf("RemoveStaticHost(%s) error: %v", hubCfg.AppliedPortalHost, err)
			}
			hubCfg.AppliedPortalHost = ""
			hubCfg.AppliedPortalIP = ""
		}
		if desiredHost != "" && portalIP != "" && (hubCfg.AppliedPortalHost != desiredHost || hubCfg.AppliedPortalIP != portalIP) {
			if err := m.pctx.OpkgTun.SetStaticHost(ctx, desiredHost, portalIP); err != nil {
				m.logf("SetStaticHost(%s -> %s) error: %v", desiredHost, portalIP, err)
			} else {
				hubCfg.AppliedPortalHost = desiredHost
				hubCfg.AppliedPortalIP = portalIP
				m.logf("Локальное имя Хаба зарегистрировано: %s -> %s", desiredHost, portalIP)
			}
		}
	}

	if err := m.store.Save(cfg); err != nil {
		m.logf("Сохранение маршрутов Хаба: %v", err)
	}

	if m.pctx.Firewall != nil {
		if err := m.pctx.Firewall.SetHubRules(ModuleID, fwRules); err != nil {
			m.logf("SetHubRules error: %v", err)
		}
	}
	return nil
}

func (m *Manager) applySpokeRuntime(ctx context.Context) error {
	defer m.peerStatus.Clear()
	m.spokeMu.Lock()
	defer m.spokeMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil {
		return nil
	}
	sp := cfg.Spoke
	m.setRoutePlans()

	// Если узел поставлен на паузу (тумблер выключен) — останавливаем check-in, гасим WG и очищаем маршруты/фаервол, сохраняя конфиг.
	if !sp.IsEnabled() {
		m.spokeFirewall = nil
		m.mu.Lock()
		if m.spokeCancel != nil {
			m.spokeCancel()
			m.spokeCancel = nil
		}
		m.lastSpokeCheckin = time.Time{}
		m.lastSpokeErr = ""
		m.mu.Unlock()
		var cleanup error
		if m.pctx.OpkgTun != nil {
			if sp.NDMSIface != "" {
				sp.AppliedRoutes, cleanup = m.pctx.OpkgTun.ReconcileRoutes(ctx, sp.NDMSIface, nil, sp.AppliedRoutes)
				cleanup = errors.Join(cleanup, m.pctx.OpkgTun.SafeDeleteWireGuard(ctx, sp.NDMSIface))
			}
			if sp.ViaEndpointRoute != "" && sp.ViaExitIface != "" {
				if err := m.pctx.OpkgTun.RemoveRoute(ctx, sp.ViaEndpointRoute, sp.ViaExitIface); err != nil {
					cleanup = errors.Join(cleanup, err)
				} else {
					sp.ViaEndpointRoute = ""
				}
			}
		}
		cleanup = errors.Join(cleanup, m.store.Save(cfg))
		if m.pctx.Firewall != nil {
			cleanup = errors.Join(cleanup, m.pctx.Firewall.SetHubRules(ModuleID, nil))
		}
		if cleanup != nil {
			m.logf("Ошибка при остановке узла: %v", cleanup)
			return cleanup
		}
		m.logf("Узел %s приостановлен (тумблер выключен)", sp.HubName)
		return nil
	}

	defer m.ensureSpokeCheckinLoop()
	if m.spokeUpdated != nil {
		close(m.spokeUpdated)
	}
	m.spokeUpdated = make(chan struct{})
	m.exitChanged, m.waitingExit, m.retrySpoke = nil, false, false
	if sp.ViaExitIface != "" && m.pctx.Exits != nil {
		var up bool
		m.exitChanged, up = m.pctx.Exits.Watch(sp.ViaExitIface)
		if m.exitChanged != nil && !up {
			m.waitingExit = true
			m.logf("Ожидание подключения %s для связи с хабом", sp.ViaExitIface)
			return nil
		}
	}
	nodeIP, _, err := ndms.CIDRToIPMask(sp.NodeTunIP)
	if err != nil {
		nodeIP = strings.Split(sp.NodeTunIP, "/")[0]
	}

	// Собираем реальные локальные LAN-подсети роутера, чтобы точно определять конфликт с Хабом.
	var routerLANSubnets []string
	if m.pctx.OpkgTun != nil {
		if subs, err := m.pctx.OpkgTun.ListInterfaceSubnets(ctx); err == nil {
			for _, s := range subs {
				if isLANInterface(s.Name) {
					routerLANSubnets = append(routerLANSubnets, s.CIDR)
				}
			}
		}
	}
	conflictCheckSet := append(append([]string(nil), sp.LocalSubnets...), routerLANSubnets...)

	desiredRoutes := []string{sp.HubTunIP + "/32"}
	if sp.Profile == ProfileBidirectional {
		hubConflict := false
		for _, s := range sp.HubSubnets {
			if overlapsAny(s, conflictCheckSet) {
				hubConflict = true
			} else {
				desiredRoutes = append(desiredRoutes, s)
			}
		}
		// Если локальная подсеть Хаба (например 192.168.1.0/24) совпадает с нашей — маршрутизируем виртуальную 1:1 подсеть Хаба (10.100.1.0/24).
		if hubConflict && sp.HubVirtualSubnet != "" && !overlapsAny(sp.HubVirtualSubnet, conflictCheckSet) {
			desiredRoutes = append(desiredRoutes, sp.HubVirtualSubnet)
		}
		if sp.AllowSpokeToSpoke {
			for _, s := range sp.RemoteNodeSubnets {
				if !overlapsAny(s, conflictCheckSet) {
					desiredRoutes = append(desiredRoutes, s)
				}
			}
			for _, rp := range sp.RemotePeers {
				if rp.TunnelIP != "" {
					desiredRoutes = append(desiredRoutes, rp.TunnelIP+"/32")
				}
			}
		}
	}
	desiredRoutes = normalizeCIDRList(desiredRoutes)

	if m.pctx.OpkgTun != nil && sp.NDMSIface != "" {
		original := cloneConfig(cfg)
		var plans []ndms.RoutePlan
		endpointHost, routeTargetIP, mtu := m.resolveSpokeEndpoint(ctx, sp)
		if sp.ViaExitIface != "" && routeTargetIP == "" {
			m.logf("Не удалось определить IPv4 хаба через %s", sp.ViaExitIface)
			m.retrySpoke = true
			return nil
		}
		if sp.ViaExitIface != "" {
			hostCIDR := routeTargetIP + "/32"
			plans = append(plans, ndms.RoutePlan{Interface: sp.ViaExitIface, ViaExit: true, Desired: []string{hostCIDR}})
			if sp.ViaEndpointRoute != "" && sp.ViaEndpointRoute != hostCIDR {
				if err := m.pctx.OpkgTun.RemoveRoute(ctx, sp.ViaEndpointRoute, sp.ViaExitIface); err != nil {
					plans[0].Applied = []string{sp.ViaEndpointRoute}
					m.setRoutePlans(plans...)
					m.logf("Смена адреса Хаба: %v", err)
					m.retrySpoke = true
					return nil
				}
			}
			if err := m.pctx.OpkgTun.EnsureRoute(ctx, hostCIDR, sp.ViaExitIface); err != nil {
				m.setRoutePlans(plans...)
				msg := fmt.Sprintf("EnsureRoute via %s (%s): %v", sp.ViaExitIface, hostCIDR, err)
				if m.routeError.changed(msg, time.Now()) {
					m.logf("%s", msg)
				}
				m.retrySpoke = true
				return nil
			}
			m.routeError.changed("", time.Now())
			sp.ViaEndpointRoute = hostCIDR
		}
		allowed := append([]string(nil), desiredRoutes...)
		if err := m.ensureWGUp(ctx, &sp.NDMSIface, ndms.WireGuardSpec{
			Name:        sp.NDMSIface,
			Description: ndms.Desc(ndms.DescNode, sp.HubName),
			PrivateKey:  sp.WGPrivateKey,
			IP:          nodeIP,
			Mask:        "255.255.255.255",
			MTU:         mtu,
			ASC:         sp.ASC,
			Peers: []ndms.WireGuardPeerSpec{
				{
					PublicKey:   sp.WGHubPubKey,
					Description: sp.HubName,
					Endpoint:    fmt.Sprintf("%s:%d", endpointHost, sp.Port),
					AllowedIPs:  allowed,
					Keepalive:   25,
				},
			},
		}); err != nil {
			m.logf("EnsureWireGuardUp spoke (%s) error: %v", sp.NDMSIface, err)
			m.retrySpoke = true
		} else {
			m.logf("Узел %s (%s -> %s:%d, ip=%s, asc=%v) применён", sp.HubName, sp.NDMSIface, endpointHost, sp.Port, nodeIP, sp.ASC.IsSet())
		}
		sp.KernelIface = m.pctx.OpkgTun.ResolveKernelName(ctx, sp.NDMSIface)
		applied, err := m.pctx.OpkgTun.ReconcileRoutes(ctx, sp.NDMSIface, desiredRoutes, sp.AppliedRoutes)
		sp.AppliedRoutes = applied
		m.setRoutePlans(append(plans, ndms.RoutePlan{Interface: sp.KernelIface, Desired: desiredRoutes, Applied: applied})...)
		if err != nil {
			m.logf("SyncRoutes spoke (%s) error: %v", sp.NDMSIface, err)
			m.retrySpoke = true
		}
		if err := m.store.Update(func(current *Config) (bool, error) {
			if !reflect.DeepEqual(*current, original) || reflect.DeepEqual(original, cfg) {
				return false, nil
			}
			*current = cfg
			return true, nil
		}); err != nil {
			m.logf("Сохранение маршрутов узла: %v", err)
			m.retrySpoke = true
		}
	}

	var adminPorts []int
	if sp.AllowRemoteAdmin {
		if m.pctx.Settings != nil {
			if lp := m.pctx.Settings.Get().ListenPort; lp > 0 {
				adminPorts = append(adminPorts, lp)
			}
		}
		if m.pctx.OpkgTun != nil {
			if hp, ok := m.pctx.OpkgTun.GetHTTPPort(ctx); ok && hp > 0 {
				adminPorts = append(adminPorts, hp)
			}
		}
		// Явно разрешаем SSH Keenetic (22) и SSH Entware (222) со стороны туннеля Хаба.
		adminPorts = append(adminPorts, 22, 222)
	}

	var remoteSubs []string
	remoteSubs = append(remoteSubs, sp.HubSubnets...)
	if sp.HubVirtualSubnet != "" {
		remoteSubs = append(remoteSubs, sp.HubVirtualSubnet)
	}
	if sp.AllowSpokeToSpoke {
		remoteSubs = append(remoteSubs, sp.RemoteNodeSubnets...)
	}

	var netmapReal, netmapVirt string
	if sp.VirtualSubnet != "" {
		netmapVirt = sp.VirtualSubnet
		// Для 1:1 NETMAP берём именно конфликтующий с Хабом LAN-сегмент (обычно Bridge0 192.168.1.0/24).
		if m.pctx.OpkgTun != nil {
			if subs, err := m.pctx.OpkgTun.ListInterfaceSubnets(ctx); err == nil {
				for _, s := range subs {
					if isLANInterface(s.Name) && overlapsAny(s.CIDR, sp.HubSubnets) {
						netmapReal = s.CIDR
						break
					}
				}
				if netmapReal == "" {
					for _, s := range subs {
						if s.Name == "Bridge0" {
							netmapReal = s.CIDR
							break
						}
					}
				}
			}
		}
		if netmapReal == "" && len(sp.LocalSubnets) > 0 {
			netmapReal = sp.LocalSubnets[0]
		}
	}
	fwdLocal := append([]string(nil), sp.LocalSubnets...)
	if netmapReal != "" && !toSet(fwdLocal)[netmapReal] {
		fwdLocal = append(fwdLocal, netmapReal)
	}

	fwRule := netctrl.HubFirewallRule{
		ID:                "spoke",
		KernelIface:       sp.KernelIface,
		Role:              RoleSpoke,
		HubSubnet:         sp.HubTunIP + "/32",
		AdminPorts:        adminPorts,
		LocalSubnets:      fwdLocal,
		RemoteSubnets:     remoteSubs,
		AllowHubToSpoke:   sp.Profile == ProfileHubToSpoke || sp.Profile == ProfileBidirectional,
		AllowSpokeToHub:   sp.Profile == ProfileBidirectional,
		NetmapRealCIDR:    netmapReal,
		NetmapVirtualCIDR: netmapVirt,
	}
	// Reapplying the same rules would rewrite the firewall hook on flash.
	if m.pctx.Firewall != nil && !reflect.DeepEqual(m.spokeFirewall, &fwRule) {
		if err := m.pctx.Firewall.SetHubRules(ModuleID, []netctrl.HubFirewallRule{fwRule}); err != nil {
			m.logf("SetHubRules spoke error: %v", err)
			m.retrySpoke = true
		} else {
			m.spokeFirewall = &fwRule
		}
	}

	return nil
}

// --- Вспомогательные функции ---

// resolveSpokeEndpoint определяет итоговый хост WG-подключения, целевой IPv4 для host-маршрута
// через выбранный туннель (если включён режим «Через туннель») и безопасный MTU.
func (m *Manager) resolveSpokeEndpoint(ctx context.Context, sp *SpokeConfig) (endpointHost, routeTargetIP string, mtu int) {
	if sp == nil {
		return "", "", 1360
	}
	if sp.ViaExitIface == "" {
		return sp.HubHost, "", 1360
	}
	mtu = 1200 // безопасный MTU поверх внешнего туннеля (VK TURN / VLESS) без фрагментации
	switch sp.EffectiveViaMode() {
	case ViaModeGateway:
		gw := ""
		if ex, ok := m.findExitByNDMSIface(sp.ViaExitIface); ok {
			gw = deriveExitGateway(ex)
		}
		if gw != "" {
			sp.EndpointOverride = gw
		} else {
			gw = strings.TrimSpace(sp.EndpointOverride)
		}
		if gw == "" {
			return sp.HubHost, "", mtu
		}
		return gw, resolveHostIPv4(ctx, gw), mtu

	case ViaModeTransit:
		return sp.HubHost, resolveHostIPv4(ctx, sp.HubHost), mtu

	default: // ViaModeCustom
		ep := strings.TrimSpace(sp.EndpointOverride)
		if ep == "" {
			return sp.HubHost, "", mtu
		}
		return ep, resolveHostIPv4(ctx, ep), mtu
	}
}

// resolveHostIPv4 возвращает IPv4-адрес для IP-литерала или доменного имени (с коротким таймаутом).
func resolveHostIPv4(ctx context.Context, host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return ""
	}
	if ip := net.ParseIP(h).To4(); ip != nil {
		return ip.String()
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(rctx, h)
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if v4 := a.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

// ensureWGUp поднимает WireguardN; если сохранённый номер занят сторонним пакетом (описание без префикса keenloom),
// выделяет новый свободный слот, обновляет *iface (сохраняется вызывающим) и повторяет попытку.
func (m *Manager) ensureWGUp(ctx context.Context, iface *string, spec ndms.WireGuardSpec) error {
	err := m.pctx.OpkgTun.EnsureWireGuardUp(ctx, spec)
	if !errors.Is(err, ndms.ErrForeignInterface) {
		return err
	}
	newName, aerr := m.pctx.OpkgTun.AllocateFreeWireGuard(ctx, nil)
	if aerr != nil {
		return aerr
	}
	m.logf("%s занят сторонним пакетом — переносим на %s", spec.Name, newName)
	*iface = newName
	spec.Name = newName
	return m.pctx.OpkgTun.EnsureWireGuardUp(ctx, spec)
}

func buildWGHubPeers(h *HubConfig) []ndms.WireGuardPeerSpec {
	var peers []ndms.WireGuardPeerSpec
	for _, n := range h.Nodes {
		if !n.Enabled || n.Transport != TransportNDMSWG || n.WGPublicKey == "" {
			continue
		}
		allowed := []string{n.TunnelIP + "/32"}
		if !n.IsDevice() && (n.Profile == ProfileHubToSpoke || n.Profile == ProfileBidirectional) {
			allowed = append(allowed, effectiveNodeSubnets(n)...)
		}
		peers = append(peers, ndms.WireGuardPeerSpec{
			PublicKey:   n.WGPublicKey,
			Description: n.Name,
			AllowedIPs:  allowed,
		})
	}
	return peers
}

func collectHubRoutesForTransport(h *HubConfig, transport string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range h.Nodes {
		if !n.Enabled || n.Transport != transport || n.IsDevice() {
			continue
		}
		if n.Profile != ProfileHubToSpoke && n.Profile != ProfileBidirectional {
			continue
		}
		for _, s := range effectiveNodeSubnets(n) {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}

func buildHubFirewallRule(h *HubConfig, id, kernelIface string, udpPort int, extraUDP []int, tcpPort int, transport string) netctrl.HubFirewallRule {
	var peers []netctrl.HubPeerForwardRule
	var clientPeers []netctrl.HubClientPeerRule
	var allRemote []string
	var masqCIDRs []string
	var allNodeSubnets []string
	seenNodeSubnets := map[string]bool{}

	for _, n := range h.Nodes {
		if !n.Enabled || n.Transport != transport || n.IsDevice() {
			continue
		}
		subs := effectiveNodeSubnets(n)
		peers = append(peers, netctrl.HubPeerForwardRule{
			TunnelIP:          n.TunnelIP,
			Subnets:           subs,
			Profile:           n.Profile,
			AllowSpokeToSpoke: n.AllowSpokeToSpoke,
		})
		if n.Profile == ProfileHubToSpoke || n.Profile == ProfileBidirectional {
			for _, s := range subs {
				if !seenNodeSubnets[s] {
					seenNodeSubnets[s] = true
					allNodeSubnets = append(allNodeSubnets, s)
				}
			}
		}
		if n.VirtualSubnet != "" || n.Profile == ProfileHubToSpoke {
			// При конфликте LAN (есть VirtualSubnet) или в одностороннем режиме hub_to_spoke
			// Узел не может принимать реальную подсеть Хаба в AllowedIPs -> маскарадим трафик
			// ко всем подсетям этого узла (как к виртуальной, так и к дополнительным неконфликтующим сегментам).
			masqCIDRs = append(masqCIDRs, subs...)
		} else {
			allRemote = append(allRemote, subs...)
		}
	}
	for _, n := range h.Nodes {
		if !n.Enabled || n.Transport != transport || !n.IsDevice() {
			continue
		}
		scope := n.EffectiveClientScope()
		cp := netctrl.HubClientPeerRule{
			TunnelIP:      n.TunnelIP,
			AllowHubLAN:   scope != ClientScopeInternetOnly,
			AllowNodes:    scope == ClientScopeAllHub || scope == ClientScopeInternet,
			AllowInternet: scope == ClientScopeInternet || scope == ClientScopeInternetOnly,
			InternetOnly:  scope == ClientScopeInternetOnly,
		}
		if cp.AllowNodes && len(allNodeSubnets) > 0 {
			cp.RemoteSubnets = append([]string(nil), allNodeSubnets...)
		}
		clientPeers = append(clientPeers, cp)
	}
	return netctrl.HubFirewallRule{
		ID:                id,
		KernelIface:       kernelIface,
		Role:              RoleHub,
		HubSubnet:         h.HubSubnet,
		UDPPort:           udpPort,
		ExtraUDPPorts:     extraUDP,
		TCPPort:           tcpPort,
		ControlPort:       h.ControlPort,
		LocalSubnets:      h.LocalSubnets,
		RemoteSubnets:     allRemote,
		AllowSpokeToSpoke: h.AllowSpokeToSpoke,
		ForwardPeers:      peers,
		ClientPeers:       clientPeers,
		MasqueradeToCIDRs: masqCIDRs,
	}
}

func effectiveNodeSubnets(n HubNode) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range n.ApprovedSubnets {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if n.VirtualSubnet != "" && !seen[n.VirtualSubnet] {
		out = append(out, n.VirtualSubnet)
	}
	return out
}
