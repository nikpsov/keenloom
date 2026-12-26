package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

// --- Создание / обновление / удаление Хаба ---

type CreateHubRequest struct {
	Name               string             `json:"name"`
	ExternalHost       string             `json:"externalHost"`
	PortalHost         *string            `json:"portalHost,omitempty"`
	HubSubnet          string             `json:"hubSubnet,omitempty"`
	ControlPort        int                `json:"controlPort,omitempty"`
	LocalSubnets       []string           `json:"localSubnets,omitempty"`
	AutoApproveSubnets *bool              `json:"autoApproveSubnets,omitempty"`
	AllowSpokeToSpoke  bool               `json:"allowSpokeToSpoke"`
	ModelOverride      string             `json:"modelOverride,omitempty"`
	WGListenPort       int                `json:"wgListenPort,omitempty"`
	EnableASC          bool               `json:"enableAsc"`
	WGASC              *ndms.WireGuardASC `json:"wgAsc,omitempty"`
}

func (m *Manager) CreateHub(ctx context.Context, req CreateHubRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Основной хаб"
	}
	host := strings.TrimSpace(req.ExternalHost)
	if host == "" {
		return errors.New("укажите внешний хост (IP или KeenDNS / Netcraze) для Хаба")
	}
	if m.pctx.OpkgTun != nil && !m.pctx.OpkgTun.HasWireGuardComponent(ctx) {
		return errors.New("в прошивке KeeneticOS не установлен системный компонент «WireGuard VPN» — установите его в веб-интерфейсе Keenetic")
	}

	subnet := strings.TrimSpace(req.HubSubnet)
	if subnet == "" {
		subnet = DefaultHubSubnet
	}
	if _, _, err := ndms.CIDRToIPMask(subnet); err != nil {
		return fmt.Errorf("некорректная подсеть туннеля: %w", err)
	}
	ctrlPort := req.ControlPort
	if ctrlPort <= 0 {
		ctrlPort = pickFreeTCPPort(DefaultControlPort)
	}
	autoApprove := true
	if req.AutoApproveSubnets != nil {
		autoApprove = *req.AutoApproveSubnets
	}

	priv, pub, err := GenerateWGKeyPair()
	if err != nil {
		return fmt.Errorf("генерация ключей WireGuard: %w", err)
	}
	wgPort := req.WGListenPort
	if wgPort <= 0 {
		wgPort = pickFreeUDPPort(DefaultWGPort)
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
	ascCfg := req.WGASC
	if req.EnableASC && !ascCfg.IsSet() {
		ascCfg = generateDefaultASC()
	}
	ascEn := req.EnableASC
	wgCfg := &HubWGConfig{
		Enabled:     true,
		NDMSIface:   ndmsIface,
		KernelIface: kernelIface,
		ListenPort:  wgPort,
		PrivateKey:  priv,
		PublicKey:   pub,
		ASCEnabled:  &ascEn,
		ASC:         ascCfg,
	}

	portalHost := DefaultPortalHost
	if req.PortalHost != nil {
		ph, err := normalizePortalHost(*req.PortalHost)
		if err != nil {
			return err
		}
		portalHost = ph
	}

	// Очищаем старую конфигурацию, если была.
	if err := m.PurgeAll(ctx); err != nil {
		return err
	}

	cfg := Config{
		Role: RoleHub,
		Hub: &HubConfig{
			Name:               name,
			ExternalHost:       host,
			PortalHost:         portalHost,
			HubSubnet:          subnet,
			ControlPort:        ctrlPort,
			LocalSubnets:       normalizeCIDRList(req.LocalSubnets),
			AutoApproveSubnets: autoApprove,
			AllowSpokeToSpoke:  req.AllowSpokeToSpoke,
			ModelOverride:      strings.TrimSpace(req.ModelOverride),
			WG:                 wgCfg,
			AppliedRoutes:      map[string][]string{},
		},
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleHub})
	return nil
}

type UpdateHubRequest struct {
	Name               *string            `json:"name,omitempty"`
	ExternalHost       *string            `json:"externalHost,omitempty"`
	PortalHost         *string            `json:"portalHost,omitempty"`
	LocalSubnets       []string           `json:"localSubnets,omitempty"`
	HasLocalSubnets    bool               `json:"hasLocalSubnets,omitempty"`
	Services           []NodeService      `json:"services,omitempty"`
	HasServices        bool               `json:"hasServices,omitempty"`
	AutoApproveSubnets *bool              `json:"autoApproveSubnets,omitempty"`
	AllowSpokeToSpoke  *bool              `json:"allowSpokeToSpoke,omitempty"`
	ModelOverride      *string            `json:"modelOverride,omitempty"`
	WGListenPort       *int               `json:"wgListenPort,omitempty"`
	EnableASC          *bool              `json:"enableAsc,omitempty"`
	WGASC              *ndms.WireGuardASC `json:"wgAsc,omitempty"`
	RegenerateASC      bool               `json:"regenerateAsc,omitempty"`
	StageTransport     bool               `json:"stageTransport,omitempty"`
}

func (m *Manager) UpdateHub(ctx context.Context, req UpdateHubRequest) error {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil {
		return ErrNotConfigured
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		cfg.Hub.Name = strings.TrimSpace(*req.Name)
	}
	if req.ExternalHost != nil && strings.TrimSpace(*req.ExternalHost) != "" {
		cfg.Hub.ExternalHost = strings.TrimSpace(*req.ExternalHost)
	}
	if req.PortalHost != nil {
		ph, err := normalizePortalHost(*req.PortalHost)
		if err != nil {
			return err
		}
		cfg.Hub.PortalHost = ph
	}
	if req.HasLocalSubnets || req.LocalSubnets != nil {
		cfg.Hub.LocalSubnets = normalizeCIDRList(req.LocalSubnets)
	}
	if req.HasServices || req.Services != nil {
		if err := validateServices(req.Services); err != nil {
			return err
		}
		cfg.Hub.Services = slices.Clone(req.Services)
	}
	if req.AutoApproveSubnets != nil {
		cfg.Hub.AutoApproveSubnets = *req.AutoApproveSubnets
	}
	if req.AllowSpokeToSpoke != nil {
		cfg.Hub.AllowSpokeToSpoke = *req.AllowSpokeToSpoke
	}
	if req.ModelOverride != nil {
		cfg.Hub.ModelOverride = strings.TrimSpace(*req.ModelOverride)
	}
	if cfg.Hub.WG != nil {
		targetPort := cfg.Hub.WG.ListenPort
		if req.WGListenPort != nil && *req.WGListenPort > 0 {
			targetPort = *req.WGListenPort
		}
		currentASCEnabled := cfg.Hub.WG.IsASCEnabled()
		targetASCEnabled := currentASCEnabled
		if req.EnableASC != nil {
			targetASCEnabled = *req.EnableASC
		}
		customASCProvided := req.WGASC != nil && req.WGASC.IsSet()
		transportChanged := targetPort != cfg.Hub.WG.ListenPort ||
			targetASCEnabled != currentASCEnabled ||
			req.RegenerateASC ||
			customASCProvided

		if transportChanged {
			var targetASC *ndms.WireGuardASC
			if targetASCEnabled {
				switch {
				case customASCProvided:
					targetASC = req.WGASC
				case req.RegenerateASC || !cfg.Hub.WG.ASC.IsSet():
					targetASC = generateDefaultASC()
				default:
					// Переиспользуем ранее сохранённые параметры ASC, чтобы повторное включение AWG
					// не меняло ссылку и не ломало уже подключённые AWG-узлы.
					targetASC = cfg.Hub.WG.ASC
				}
			}

			hasManaged := false
			for _, n := range cfg.Hub.Nodes {
				if n.IsManaged() {
					hasManaged = true
					break
				}
			}
			if req.StageTransport && hasManaged {
				cfg.Hub.WG.Pending = &PendingTransport{
					Version:    randomHex(6),
					ListenPort: targetPort,
					ASCEnabled: targetASCEnabled,
					ASC:        targetASC,
					CreatedAt:  time.Now(),
				}
				for i := range cfg.Hub.Nodes {
					cfg.Hub.Nodes[i].SyncedTransportVer = ""
				}
				m.logf("Подготовлен переход транспорта Хаба (ver=%s, port=%d, asc=%v): ожидаем синхронизацию узлов",
					cfg.Hub.WG.Pending.Version, targetPort, targetASCEnabled)
			} else {
				cfg.Hub.WG.ListenPort = targetPort
				en := targetASCEnabled
				cfg.Hub.WG.ASCEnabled = &en
				if targetASCEnabled && targetASC.IsSet() {
					cfg.Hub.WG.ASC = targetASC
				}
				// При выключении ASC намеренно НЕ затираем cfg.Hub.WG.ASC, чтобы его можно было вернуть без смены ссылки.
				cfg.Hub.WG.Pending = nil
				for i := range cfg.Hub.Nodes {
					cfg.Hub.Nodes[i].SyncedTransportVer = ""
				}
			}
		}
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleHub})
	return nil
}

// ApplyPendingTransport завершает двухфазную миграцию транспорта на стороне Хаба.
func (m *Manager) ApplyPendingTransport(ctx context.Context) error {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil || cfg.Hub.WG == nil {
		return ErrNotConfigured
	}
	p := cfg.Hub.WG.Pending
	if p == nil {
		return errors.New("нет подготовленного перехода транспорта")
	}
	cfg.Hub.WG.ListenPort = p.ListenPort
	en := p.ASCEnabled
	cfg.Hub.WG.ASCEnabled = &en
	if p.ASCEnabled && p.ASC.IsSet() {
		cfg.Hub.WG.ASC = p.ASC
	}
	cfg.Hub.WG.Pending = nil
	for i := range cfg.Hub.Nodes {
		cfg.Hub.Nodes[i].SyncedTransportVer = ""
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	if err := m.applyHubRuntime(ctx); err != nil {
		return err
	}
	m.logf("Переход транспорта Хаба применён (port=%d, asc=%v)", cfg.Hub.WG.ListenPort, cfg.Hub.WG.IsASCEnabled())
	m.publish("hub.updated", map[string]any{"role": RoleHub})
	return nil
}

// CancelPendingTransport отменяет подготовленный переход транспорта.
func (m *Manager) CancelPendingTransport(_ context.Context) error {
	cfg := m.store.Get()
	if cfg.Role != RoleHub || cfg.Hub == nil || cfg.Hub.WG == nil {
		return ErrNotConfigured
	}
	if cfg.Hub.WG.Pending == nil {
		return nil
	}
	cfg.Hub.WG.Pending = nil
	for i := range cfg.Hub.Nodes {
		cfg.Hub.Nodes[i].SyncedTransportVer = ""
	}
	if err := m.store.Save(cfg); err != nil {
		return err
	}
	m.logf("Подготовленный переход транспорта Хаба отменён")
	m.publish("hub.updated", map[string]any{"role": RoleHub})
	return nil
}

func (m *Manager) DeleteHub(ctx context.Context) error {
	if err := m.PurgeAll(ctx); err != nil {
		return err
	}
	m.publish("hub.updated", map[string]any{"role": RoleNone})
	return nil
}
