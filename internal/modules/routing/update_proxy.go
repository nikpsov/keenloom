package routing

import (
	"errors"
	"fmt"

	"github.com/nikpsov/keenloom/internal/updateproxy"
)

// UpdateProxyProvider интегрирует модуль маршрутизации с internal/updateproxy,
// чтобы обновления самого keenloom и ядер компонентов могли скачиваться через локальный mixed-in прокси.
type UpdateProxyProvider struct {
	mod *Module
}

func (m *Module) UpdateProxyProvider() updateproxy.Provider {
	return UpdateProxyProvider{mod: m}
}

func (UpdateProxyProvider) ID() string   { return "klroute" }
func (UpdateProxyProvider) Name() string { return "Маршрутизация Keenloom" }

func (p UpdateProxyProvider) List() ([]updateproxy.Option, error) {
	if p.mod == nil {
		return nil, nil
	}
	p.mod.mu.RLock()
	mgr := p.mod.mgr
	p.mod.mu.RUnlock()
	if mgr == nil {
		return nil, nil
	}
	cfg := mgr.Store().Get()
	if !cfg.Enabled && len(cfg.Subscriptions) == 0 && len(cfg.Connections) == 0 {
		return nil, nil
	}
	return []updateproxy.Option{{
		ID:        "local",
		Label:     "Прокси маршрутизации (127.0.0.1)",
		Available: mgr.updateAvailable(),
	}}, nil
}

func (p UpdateProxyProvider) Resolve(id string) (string, error) {
	if id != "local" || p.mod == nil {
		return "", errors.New("прокси маршрутизации Keenloom недоступен")
	}
	p.mod.mu.RLock()
	mgr := p.mod.mgr
	p.mod.mu.RUnlock()
	if mgr == nil || !mgr.updateAvailable() {
		return "", errors.New("маршрутизация Keenloom не запущена")
	}
	return fmt.Sprintf("http://127.0.0.1:%d", DefaultMixedPort), nil
}

func (m *Manager) updateAvailable() bool {
	m.stateMu.RLock()
	defer m.stateMu.RUnlock()
	return m.state == "running" && m.updateTag != ""
}
