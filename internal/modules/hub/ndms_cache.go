package hub

import (
	"context"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

func (m *Manager) cachedRouterInfo(ctx context.Context) ndms.RouterInfo {
	if m.pctx.NDMS == nil {
		return ndms.RouterInfo{}
	}
	if cached, ok := m.pctx.NDMS.CachedInfo(); ok {
		return cached
	}
	return m.pctx.NDMS.DetectRouter(ctx)
}

func (m *Manager) cachedLAN(ctx context.Context) []ndms.IfaceSubnet {
	m.mu.Lock()
	if !m.cachedLANAt.IsZero() && time.Since(m.cachedLANAt) < ndmsCacheTTL {
		out := append([]ndms.IfaceSubnet(nil), m.cachedLANSubnets...)
		m.mu.Unlock()
		return out
	}
	m.mu.Unlock()

	lan, err := m.refreshLAN(ctx)
	if err == nil {
		return lan
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ndms.IfaceSubnet(nil), m.cachedLANSubnets...)
}

// Для применения маршрутов всегда читаем актуальные сети. Снимок можно
// использовать повторно в статусе и ближайшей отправке данных узла.
func (m *Manager) refreshLAN(ctx context.Context) ([]ndms.IfaceSubnet, error) {
	if m.pctx.OpkgTun == nil {
		return nil, nil
	}
	subs, err := m.pctx.OpkgTun.ListInterfaceSubnets(ctx)
	if err != nil {
		return nil, err
	}
	var lan []ndms.IfaceSubnet
	for _, s := range subs {
		if isLANInterface(s.Name) {
			lan = append(lan, s)
		}
	}
	m.mu.Lock()
	m.cachedLANSubnets = lan
	m.cachedLANAt = time.Now()
	m.mu.Unlock()
	return append([]ndms.IfaceSubnet(nil), lan...), nil
}

func (m *Manager) cachedNDMSHTTPPort(ctx context.Context) int {
	m.mu.Lock()
	if !m.cachedHTTPPortAt.IsZero() && time.Since(m.cachedHTTPPortAt) < ndmsCacheTTL {
		p := m.cachedHTTPPort
		m.mu.Unlock()
		return p
	}
	m.mu.Unlock()

	if m.pctx.OpkgTun == nil {
		return 0
	}
	return m.refreshHTTPPort(ctx)
}

func (m *Manager) refreshHTTPPort(ctx context.Context) int {
	if hp, ok := m.pctx.OpkgTun.GetHTTPPort(ctx); ok && hp > 0 {
		m.mu.Lock()
		m.cachedHTTPPort = hp
		m.cachedHTTPPortAt = time.Now()
		m.mu.Unlock()
		return hp
	}
	return 0
}

func subnetLabel(s ndms.IfaceSubnet) string {
	if desc := strings.TrimSpace(s.Description); desc != "" {
		return desc
	}
	return s.Name
}

func (m *Manager) collectLANSubnetNames(ctx context.Context) map[string]string {
	subs := m.cachedLAN(ctx)
	if len(subs) == 0 {
		return nil
	}
	out := make(map[string]string, len(subs))
	for _, s := range subs {
		out[s.CIDR] = subnetLabel(s)
	}
	return out
}

func (m *Manager) resolvePrimaryHubLAN(ctx context.Context, h *HubConfig) string {
	if h == nil || len(h.LocalSubnets) == 0 {
		return ""
	}
	locSet := toSet(h.LocalSubnets)
	for _, s := range m.cachedLAN(ctx) {
		if s.Name == "Bridge0" && locSet[s.CIDR] {
			return s.CIDR
		}
	}
	return h.LocalSubnets[0]
}
