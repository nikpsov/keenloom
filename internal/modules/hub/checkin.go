package hub

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/version"
)

func (m *Manager) ensureSpokeCheckinLoop() {
	m.mu.Lock()
	if m.spokeCancel != nil {
		m.mu.Unlock()
		return
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	m.spokeCancel = cancel
	m.mu.Unlock()

	go func() {
		// Быстрые ретраи при первичном поднятии туннеля (3s -> 5s -> 8s -> 15s),
		// затем спокойный heartbeat раз в 60 секунд (или раз в 10s, если Хаб готовит миграцию транспорта).
		backoff := []time.Duration{3 * time.Second, 5 * time.Second, 8 * time.Second, 15 * time.Second}
		attempt := 0
		consecErrs := 0
		var nextRepair time.Time
		for {
			wait := 60 * time.Second
			if pending, _ := m.store.spokeTransportState(); pending {
				wait = 10 * time.Second
			}
			if attempt < len(backoff) {
				wait = backoff[attempt]
			}
			m.spokeMu.Lock()
			updated := m.spokeUpdated
			ready := m.spokeReady
			changed, waiting, retry := m.exitChanged, m.waitingExit, m.retrySpoke
			m.spokeMu.Unlock()
			var tick <-chan time.Time
			if !waiting {
				tick = time.After(wait)
			}
			select {
			case <-updated:
				attempt, consecErrs = 0, 0
				continue
			case <-changed:
				if loopCtx.Err() != nil {
					return
				}
				_ = m.applySpokeRuntime(loopCtx)
				attempt, consecErrs = 0, 0
				nextRepair = time.Time{}
				continue
			case <-loopCtx.Done():
				return
			case <-tick:
			}
			// Даём KeeneticOS до 15 секунд от запуска цикла, включая первые 3 секунды.
			// Смена выхода, пауза и повторная настройка прерывают ожидание.
			if ready != nil && !retry {
				select {
				case <-loopCtx.Done():
					return
				case <-updated:
					continue
				case <-changed:
					continue
				case <-ready:
				case <-time.After(12 * time.Second):
					m.logf("Событие готовности IPv4 не получено, проверяем связь с Хабом")
				}
				m.spokeMu.Lock()
				if updated != m.spokeUpdated {
					m.spokeMu.Unlock()
					continue
				}
				m.spokeReady = nil
				m.spokeMu.Unlock()
			}
			if retry && time.Now().After(nextRepair) {
				_ = m.applySpokeRuntime(loopCtx)
				nextRepair = time.Now().Add(time.Minute)
				continue
			}
			if err := m.TriggerSpokeCheckin(loopCtx); err == nil {
				attempt = len(backoff) // связь установлена -> переходим на штатный heartbeat
				consecErrs = 0
			} else {
				consecErrs++
				if attempt == len(backoff) {
					attempt = 0
				}
				pending, previous := m.store.spokeTransportState()
				if consecErrs >= 3 && !pending && time.Now().After(nextRepair) {
					m.logf("Нет связи с хабом, повторная настройка WireGuard и маршрутов")
					_ = m.applySpokeRuntime(loopCtx)
					nextRepair = time.Now().Add(time.Minute)
				}
				if pending && consecErrs >= 2 {
					if !previous {
						if m.switchSpokeToPendingTransport(loopCtx) {
							consecErrs = 0
							attempt = 0 // сразу пробуем check-in на новом транспорте через 3s
							continue
						}
					} else {
						// Новый транспорт тоже не отвечает -> откатываемся на прежний, сохраняя PendingTransport.
						if m.rollbackSpokeTransport(loopCtx) {
							consecErrs = 0
							attempt = len(backoff)
							continue
						}
					}
				}
				if attempt < len(backoff)-1 {
					attempt++
				}
			}
		}
	}()
}

func (m *Manager) switchSpokeToPendingTransport(ctx context.Context) bool {
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil || cfg.Spoke.PendingTransport == nil {
		return false
	}
	sp := cfg.Spoke
	p := sp.PendingTransport
	sp.PrevPort = sp.Port
	sp.PrevASC = sp.ASC
	sp.Port = p.ListenPort
	if p.ASCEnabled {
		sp.ASC = p.ASC
	} else {
		sp.ASC = nil
	}
	if err := m.store.Save(cfg); err != nil {
		return false
	}
	m.logf("Связь по прежнему транспорту потеряна — пробуем применить подготовленный переход (port=%d, asc=%v)", sp.Port, sp.ASC.IsSet())
	_ = m.applySpokeRuntime(ctx)
	m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	return true
}

func (m *Manager) rollbackSpokeTransport(ctx context.Context) bool {
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil || cfg.Spoke.PrevPort <= 0 {
		return false
	}
	sp := cfg.Spoke
	sp.Port = sp.PrevPort
	sp.ASC = sp.PrevASC
	sp.PrevPort = 0
	sp.PrevASC = nil
	if err := m.store.Save(cfg); err != nil {
		return false
	}
	m.logf("Подготовленный транспорт пока недоступен — откат на прежние параметры (port=%d, asc=%v)", sp.Port, sp.ASC.IsSet())
	_ = m.applySpokeRuntime(ctx)
	m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	return true
}

// TriggerSpokeCheckin отправляет текущий статус и подсети узла на Хаб и применяет ответ.
func (m *Manager) TriggerSpokeCheckin(ctx context.Context) error {
	cfg := m.store.Get()
	if cfg.Role != RoleSpoke || cfg.Spoke == nil {
		return ErrNotConfigured
	}
	sp := cfg.Spoke
	if !sp.IsEnabled() {
		return nil
	}

	req := CheckinRequest{
		KeenloomVer:     version.Version,
		RemoteAdmin:     sp.AllowRemoteAdmin,
		ReportedSubnets: sp.LocalSubnets,
		VirtualSubnet:   sp.VirtualSubnet,
	}
	if sp.PendingTransport != nil {
		req.SyncedTransportVer = sp.PendingTransport.Version
	}
	if m.pctx.Settings != nil {
		req.KeenloomPort = m.pctx.Settings.Get().ListenPort
	}
	if hp := m.cachedNDMSHTTPPort(ctx); hp > 0 {
		req.NDMSHTTPPort = hp
	}
	if subs := m.cachedLAN(ctx); len(subs) > 0 {
		names := map[string]string{}
		for _, s := range subs {
			names[s.CIDR] = subnetLabel(s)
			if sp.VirtualSubnet != "" && req.VirtualSourceBridge == "" && overlapsAny(s.CIDR, sp.HubSubnets) {
				req.VirtualSourceBridge = subnetLabel(s)
				req.VirtualSourceCIDR = s.CIDR
			}
		}
		if sp.VirtualSubnet != "" && req.VirtualSourceBridge == "" {
			for _, s := range subs {
				if s.Name == "Bridge0" {
					req.VirtualSourceBridge = subnetLabel(s)
					req.VirtualSourceCIDR = s.CIDR
					break
				}
			}
		}
		if len(names) > 0 {
			req.SubnetNames = names
		}
	}
	if info := m.cachedRouterInfo(ctx); info.Model != "" || info.DisplayModel != "" || info.Release != "" {
		req.Model = info.Model
		req.DisplayModel = info.DisplayModel
		req.OSVersion = info.Release
	}

	resp, err := SendCheckin(ctx, sp.HubTunIP, sp.CtrlPort, sp.CtrlPin, sp.NodeToken, req)
	m.mu.Lock()
	if err != nil {
		prevErr := m.lastSpokeErr
		m.lastSpokeErr = err.Error()
		m.mu.Unlock()
		msg := fmt.Sprintf("check-in -> %s:%d error: %v", sp.HubTunIP, sp.CtrlPort, err)
		if m.checkinError.changed(msg, time.Now()) {
			m.logf("%s", msg)
		}

		if prevErr != err.Error() {
			m.publish("hub.updated", map[string]any{"role": RoleSpoke})
		}
		return err
	}
	wasErr := m.lastSpokeErr != "" || m.lastSpokeCheckin.IsZero()
	m.lastSpokeCheckin = time.Now()
	m.lastSpokeErr = ""
	m.mu.Unlock()
	m.checkinError.changed("", time.Now())
	m.logf("check-in -> %s:%d OK (profile=%s, hubSubnets=%v)", sp.HubTunIP, sp.CtrlPort, resp.Profile, resp.HubSubnets)
	if wasErr {
		m.publish("hub.updated", map[string]any{"role": RoleSpoke})
	}

	routesChanged := false
	metaChanged := false
	if resp.Profile != "" && resp.Profile != sp.Profile {
		sp.Profile = resp.Profile
		routesChanged = true
	}
	if resp.AllowSpokeToSpoke != sp.AllowSpokeToSpoke {
		sp.AllowSpokeToSpoke = resp.AllowSpokeToSpoke
		routesChanged = true
	}
	if !equalStringSlices(sp.HubSubnets, resp.HubSubnets) {
		sp.HubSubnets = resp.HubSubnets
		routesChanged = true
	}
	if !slices.Equal(sp.HubServices, resp.HubServices) {
		sp.HubServices = slices.Clone(resp.HubServices)
		metaChanged = true
	}
	if resp.HubVirtualSubnet != sp.HubVirtualSubnet {
		sp.HubVirtualSubnet = resp.HubVirtualSubnet
		routesChanged = true
	}
	if !equalStringSlices(sp.RemoteNodeSubnets, resp.RemoteNodeSubnets) {
		sp.RemoteNodeSubnets = resp.RemoteNodeSubnets
		routesChanged = true
	}
	if resp.HubName != "" && resp.HubName != sp.HubName {
		sp.HubName = resp.HubName
		metaChanged = true
	}
	if resp.HubModel != sp.HubModel || resp.HubDisplayModel != sp.HubDisplayModel ||
		resp.HubModelOverride != sp.HubModelOverride || resp.HubOSVersion != sp.HubOSVersion ||
		resp.HubKeenloomVer != sp.HubKeenloomVer ||
		resp.HubKeenloomPort != sp.HubKeenloomPort || resp.HubNDMSHTTPPort != sp.HubNDMSHTTPPort {
		sp.HubModel = resp.HubModel
		sp.HubDisplayModel = resp.HubDisplayModel
		sp.HubModelOverride = resp.HubModelOverride
		sp.HubOSVersion = resp.HubOSVersion
		sp.HubKeenloomVer = resp.HubKeenloomVer
		sp.HubKeenloomPort = resp.HubKeenloomPort
		sp.HubNDMSHTTPPort = resp.HubNDMSHTTPPort
		metaChanged = true
	}
	if !equalStringMap(sp.HubSubnetNames, resp.HubSubnetNames) {
		sp.HubSubnetNames = resp.HubSubnetNames
		metaChanged = true
	}
	// Телеметрию доступности соседей храним только в RAM, чтобы не писать config.json на flash каждую минуту.
	peerUp := make(map[string]peerUptimeSnap, len(resp.RemotePeers))
	storedPeers := make([]RemotePeerInfo, len(resp.RemotePeers))
	for i, rp := range resp.RemotePeers {
		peerUp[rp.ID] = peerUptimeSnap{minutesUp: rp.MinutesUp, observedMin: rp.ObservedMin}
		rp.MinutesUp = nil
		rp.ObservedMin = nil
		storedPeers[i] = rp
	}
	m.rtMu.Lock()
	m.peerUptime = peerUp
	m.rtMu.Unlock()

	if !equalRemotePeers(sp.RemotePeers, storedPeers) {
		routesChanged = routesChanged || (sp.AllowSpokeToSpoke && !samePeerRoutes(sp.RemotePeers, storedPeers))
		sp.RemotePeers = storedPeers
		metaChanged = true
	}
	needTransportAck := false
	if resp.PendingTransport != nil {
		if sp.PendingTransport == nil || sp.PendingTransport.Version != resp.PendingTransport.Version {
			sp.PendingTransport = resp.PendingTransport
			metaChanged = true
			needTransportAck = true
			m.logf("Получен подготовленный переход транспорта от Хаба (ver=%s, port=%d, asc=%v)",
				resp.PendingTransport.Version, resp.PendingTransport.ListenPort, resp.PendingTransport.ASCEnabled)
		}
	} else if sp.PendingTransport != nil || sp.PrevPort != 0 || sp.PrevASC != nil {
		sp.PendingTransport = nil
		sp.PrevPort = 0
		sp.PrevASC = nil
		metaChanged = true
		m.logf("Миграция транспорта с Хабом завершена (port=%d, asc=%v)", sp.Port, sp.ASC.IsSet())
	}
	if routesChanged || metaChanged {
		if err := m.store.Save(cfg); err == nil && routesChanged {
			_ = m.applySpokeRuntime(ctx)
		}
		if !wasErr {
			m.publish("hub.updated", map[string]any{"role": RoleSpoke})
		}
	}
	if needTransportAck && sp.PendingTransport != nil {
		// Сразу отправляем подтверждение готовности на Хаб, не дожидаясь следующего 60s heartbeat.
		req.SyncedTransportVer = sp.PendingTransport.Version
		_, _ = SendCheckin(ctx, sp.HubTunIP, sp.CtrlPort, sp.CtrlPin, sp.NodeToken, req)
	}
	return nil
}

// handleCheckin обрабатывает входящий check-in от узла на стороне Хаба.
// Временная метка LastCheckin хранится в памяти (nodeRT); запись config.json на flash
// выполняется только при реальном изменении персистентных полей узла.
func (m *Manager) handleCheckin(ctx context.Context, token string, req CheckinRequest) (*CheckinResponse, int, error) {
	var (
		statusCode    = http.StatusOK
		respErr       error
		routesChanged bool
		safeReported  []string
		snapCfg       Config
		snapNode      HubNode
	)
	now := time.Now()
	_ = m.store.Update(func(cfg *Config) (bool, error) {
		if cfg.Role != RoleHub || cfg.Hub == nil {
			statusCode = http.StatusServiceUnavailable
			respErr = ErrNotConfigured
			return false, nil
		}
		idx := -1
		for i := range cfg.Hub.Nodes {
			if constantTimeEqual(cfg.Hub.Nodes[i].Token, token) {
				idx = i
				break
			}
		}
		if idx < 0 {
			statusCode = http.StatusUnauthorized
			respErr = errors.New("invalid node token")
			return false, nil
		}
		n := &cfg.Hub.Nodes[idx]
		if !n.Enabled {
			statusCode = http.StatusForbidden
			respErr = errors.New("node disabled")
			return false, nil
		}

		dirty := false
		nextMeta := NodeMeta{
			Model:        strings.TrimSpace(req.Model),
			DisplayModel: strings.TrimSpace(req.DisplayModel),
			OSVersion:    strings.TrimSpace(req.OSVersion),
			KeenloomVer:  strings.TrimSpace(req.KeenloomVer),
			KeenloomPort: req.KeenloomPort,
			NDMSHTTPPort: req.NDMSHTTPPort,
			RemoteAdmin:  req.RemoteAdmin,
		}
		if n.Meta == nil ||
			n.Meta.Model != nextMeta.Model ||
			n.Meta.DisplayModel != nextMeta.DisplayModel ||
			n.Meta.OSVersion != nextMeta.OSVersion ||
			n.Meta.KeenloomVer != nextMeta.KeenloomVer ||
			n.Meta.KeenloomPort != nextMeta.KeenloomPort ||
			n.Meta.NDMSHTTPPort != nextMeta.NDMSHTTPPort ||
			n.Meta.RemoteAdmin != nextMeta.RemoteAdmin {
			n.Meta = &nextMeta
			dirty = true
		}
		if len(req.SubnetNames) > 0 && !equalStringMap(n.SubnetNames, req.SubnetNames) {
			n.SubnetNames = req.SubnetNames
			dirty = true
		}
		if br := strings.TrimSpace(req.VirtualSourceBridge); br != "" && n.VirtualSourceBridge != br {
			n.VirtualSourceBridge = br
			dirty = true
		}

		safeReported = filterSafeSubnets(req.ReportedSubnets, cfg.Hub.LocalSubnets)
		if cfg.Hub.AutoApproveSubnets {
			if !equalStringSlices(n.ApprovedSubnets, safeReported) {
				n.ApprovedSubnets = safeReported
				routesChanged = true
				dirty = true
			}
			if len(n.PendingSubnets) > 0 {
				n.PendingSubnets = nil
				dirty = true
			}
		} else {
			approvedSet := toSet(n.ApprovedSubnets)
			var pending []string
			for _, s := range safeReported {
				if !approvedSet[s] {
					pending = append(pending, s)
				}
			}
			if !equalStringSlices(n.PendingSubnets, pending) {
				n.PendingSubnets = pending
				dirty = true
			}
		}

		if vs := strings.TrimSpace(req.VirtualSubnet); vs != "" {
			if canon, _, _, err := ndms.NormalizeNetworkCIDR(vs); err == nil && n.VirtualSubnet != canon {
				n.VirtualSubnet = canon
				routesChanged = true
				dirty = true
			}
		}
		if vsc := strings.TrimSpace(req.VirtualSourceCIDR); vsc != "" && n.VirtualSourceCIDR != vsc {
			n.VirtualSourceCIDR = vsc
			dirty = true
		}
		if cfg.Hub.WG != nil && cfg.Hub.WG.Pending != nil &&
			req.SyncedTransportVer == cfg.Hub.WG.Pending.Version &&
			n.SyncedTransportVer != req.SyncedTransportVer {
			n.SyncedTransportVer = req.SyncedTransportVer
			dirty = true
		}

		snapCfg = *cfg
		snapNode = *n
		return dirty, nil
	})
	if respErr != nil {
		return nil, statusCode, respErr
	}

	m.setNodeRuntime(snapNode.ID, nodeRuntimeState{lastCheckin: now})
	m.recordUptime(snapNode.ID, true, now)
	m.logf("входящий check-in от узла %s (%s): model=%s reported=%v virt=%s", snapNode.Name, snapNode.TunnelIP, req.Model, safeReported, snapNode.VirtualSubnet)
	if routesChanged {
		if err := m.applyHubRuntime(ctx); err != nil {
			log.Printf("[hub] applyHubRuntime after checkin(%s): %v", snapNode.ID, err)
		}
	}
	m.publish("hub.node.changed", map[string]any{"nodeId": snapNode.ID})

	cfg := snapCfg
	n := &snapNode
	var remoteNodeSubnets []string
	var remotePeers []RemotePeerInfo
	if cfg.Hub.AllowSpokeToSpoke && n.AllowSpokeToSpoke && n.Profile == ProfileBidirectional {
		for _, other := range cfg.Hub.Nodes {
			if other.ID == n.ID || !other.Enabled || other.IsDevice() || !other.AllowSpokeToSpoke || other.Profile != ProfileBidirectional {
				continue
			}
			otherRT := m.nodeWithRuntime(other)
			remoteNodeSubnets = append(remoteNodeSubnets, effectiveNodeSubnets(otherRT)...)
			var upSlice, obsSlice []*int
			if otherRT.IsManaged() {
				upSlice, obsSlice = m.uptimeSlices(otherRT.ID, now)
			}
			rp := RemotePeerInfo{
				ID:                  otherRT.ID,
				Name:                otherRT.Name,
				TunnelIP:            otherRT.TunnelIP,
				Online:              isNodeMetaOnline(otherRT),
				Services:            otherRT.Services,
				Subnets:             otherRT.ApprovedSubnets,
				SubnetNames:         otherRT.SubnetNames,
				VirtualSubnet:       otherRT.VirtualSubnet,
				VirtualSourceBridge: otherRT.VirtualSourceBridge,
				VirtualSourceCIDR:   otherRT.VirtualSourceCIDR,
				MinutesUp:           upSlice,
				ObservedMin:         obsSlice,
			}
			if otherRT.Meta != nil {
				rp.Model = otherRT.Meta.Model
				rp.DisplayModel = otherRT.Meta.DisplayModel
				rp.OSVersion = otherRT.Meta.OSVersion
				rp.KeenloomVer = otherRT.Meta.KeenloomVer
				rp.RemoteAdmin = otherRT.Meta.RemoteAdmin
				rp.KeenloomPort = otherRT.Meta.KeenloomPort
				rp.NDMSHTTPPort = otherRT.Meta.NDMSHTTPPort
			}
			rp.ModelOverride = other.ModelOverride
			remotePeers = append(remotePeers, rp)
		}
	}

	var hubModel, hubDisplayModel, hubOS string
	if info := m.cachedRouterInfo(ctx); info.Model != "" || info.DisplayModel != "" || info.Release != "" {
		hubModel = info.Model
		hubDisplayModel = info.DisplayModel
		hubOS = info.Release
	}
	var hubKLPort, hubNDMSPort int
	if m.pctx.Settings != nil {
		hubKLPort = m.pctx.Settings.Get().ListenPort
	}
	hubNDMSPort = m.cachedNDMSHTTPPort(ctx)
	hubVirt := ""
	if m.resolvePrimaryHubLAN(ctx, cfg.Hub) != "" {
		hubVirt = DeriveHubVirtualSubnet(cfg.Hub.HubSubnet)
	}

	var pendingTr *PendingTransport
	if cfg.Hub.WG != nil && cfg.Hub.WG.Pending != nil {
		pendingTr = cfg.Hub.WG.Pending
	}
	var hubServices []NodeService
	if n.Profile == ProfileBidirectional {
		hubServices = cfg.Hub.Services
	}
	return &CheckinResponse{
		OK:                true,
		HubName:           cfg.Hub.Name,
		HubModel:          hubModel,
		HubDisplayModel:   hubDisplayModel,
		HubModelOverride:  cfg.Hub.ModelOverride,
		HubOSVersion:      hubOS,
		HubKeenloomVer:    version.Version,
		HubKeenloomPort:   hubKLPort,
		HubNDMSHTTPPort:   hubNDMSPort,
		Profile:           n.Profile,
		AllowSpokeToSpoke: cfg.Hub.AllowSpokeToSpoke && n.AllowSpokeToSpoke,
		HubSubnets:        cfg.Hub.LocalSubnets,
		HubServices:       hubServices,
		HubSubnetNames:    m.collectLANSubnetNames(ctx),
		HubVirtualSubnet:  hubVirt,
		RemoteNodeSubnets: remoteNodeSubnets,
		RemotePeers:       remotePeers,
		ApprovedSubnets:   n.ApprovedSubnets,
		PendingSubnets:    n.PendingSubnets,
		VirtualSubnet:     n.VirtualSubnet,
		PendingTransport:  pendingTr,
	}, http.StatusOK, nil
}

// handleGoodbye обрабатывает штатное отключение/паузу узла — мгновенно переводит узел в «Оффлайн»
// в памяти без записи на flash.
func (m *Manager) handleGoodbye(_ context.Context, token string) (int, error) {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return http.StatusServiceUnavailable, ErrNotConfigured
	}
	idx := -1
	for i := range cfg.Hub.Nodes {
		if constantTimeEqual(cfg.Hub.Nodes[i].Token, token) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return http.StatusUnauthorized, errors.New("invalid node token")
	}
	n := cfg.Hub.Nodes[idx]
	now := time.Now()
	m.markNodeDisconnected(n.ID, now)
	m.recordUptime(n.ID, false, now)
	m.logf("узел %s (%s) отключился (goodbye)", n.Name, n.TunnelIP)
	m.publish("hub.node.changed", map[string]any{"nodeId": n.ID})
	return http.StatusOK, nil
}
