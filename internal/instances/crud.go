package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/ndms"
)

func (m *Manager) Create(ctx context.Context, inst engines.Instance) (engines.Instance, error) {
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return engines.Instance{}, fmt.Errorf("неизвестный движок: %q", inst.Engine)
	}
	if inst.Role != engines.RoleClient && inst.Role != engines.RoleServer {
		return engines.Instance{}, fmt.Errorf("некорректная роль: %q", inst.Role)
	}
	inst.IfaceMode = "rawtun"

	// Если при создании сервера не передана подсеть — подбираем свободную автоматически.
	if inst.Role == engines.RoleServer {
		var cfgMap map[string]any
		if len(inst.Config) == 0 || json.Unmarshal(inst.Config, &cfgMap) != nil || cfgMap == nil {
			cfgMap = map[string]any{}
		}
		if sub, _ := cfgMap["subnet"].(string); strings.TrimSpace(sub) == "" {
			sug := m.Suggest(ctx, inst.Engine)
			cfgMap["subnet"] = sug.Subnet
			if raw, err := json.Marshal(cfgMap); err == nil {
				inst.Config = raw
			}
		}
	}

	if err := m.validateInstance(ctx, inst, ""); err != nil {
		return engines.Instance{}, err
	}

	// Выделяем свободный OpkgTun, если RCI доступен.
	if inst.NDMSIface == "" && m.opkgTun != nil {
		if allocated, err := m.opkgTun.AllocateFree(ctx, m.cores.Arch(), m.store.ReservedIfaces()); err == nil {
			inst.NDMSIface = allocated
			inst.KernelIface = ndms.OpkgTunKernelName(allocated)
		}
	}
	if inst.NDMSIface != "" && inst.KernelIface == "" {
		inst.KernelIface = ndms.OpkgTunKernelName(inst.NDMSIface)
	}
	// Если запрошен автозапуск, но ядро не установлено — сохраняем выключенным,
	// чтобы инстанс не оставался в состоянии enabled=true без бинарников.
	if inst.Enabled && m.cores != nil {
		for _, bin := range adapter.RequiredBinaries(inst.Role, inst.Config) {
			if !m.cores.HasBinary(inst.Engine, bin) {
				inst.Enabled = false
				break
			}
		}
	}

	saved, err := m.store.Save(inst)
	if err != nil {
		return engines.Instance{}, err
	}
	if saved.Enabled && saved.EffectiveActivationMode() == engines.ActivationAlways {
		defer m.lockOperation(saved.ID)()
		current, ok := m.store.Get(saved.ID)
		if !ok {
			return engines.Instance{}, ErrNotFound
		}
		saved = current
		if !saved.Enabled {
			return saved, nil
		}
		if serr := m.startLocked(ctx, saved.ID, nil, false); serr != nil {
			saved.Enabled = false
			if _, err = m.store.Save(saved); err != nil {
				return saved, err
			}
		}
	}
	return saved, nil
}

type InstancePatch struct {
	Name           *string         `json:"name,omitempty"`
	ExposeInNDMS   *bool           `json:"exposeInNdms,omitempty"`
	BindWAN        *string         `json:"bindWan,omitempty"`
	HealthCheck    *bool           `json:"healthCheck,omitempty"`
	ActivationMode *string         `json:"activationMode,omitempty"`
	Policies       *[]string       `json:"policies,omitempty"`
	AccountIDs     *[]string       `json:"accountIds,omitempty"`
	Provider       *string         `json:"provider,omitempty"`
	AuthMode       *string         `json:"authMode,omitempty"`
	Config         json.RawMessage `json:"config,omitempty"`
}

func (m *Manager) Update(ctx context.Context, id string, patch InstancePatch) (engines.Instance, error) {
	unlock := m.lockOperation(id)
	defer unlock()

	inst, ok := m.store.Get(id)
	if !ok {
		return engines.Instance{}, ErrNotFound
	}
	prevPolicies := append([]string(nil), inst.Policies...)
	prevExpose := inst.IsExposedInNDMS()

	if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
		inst.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.ExposeInNDMS != nil {
		inst.ExposeInNDMS = patch.ExposeInNDMS
	}
	if patch.BindWAN != nil {
		inst.BindWAN = strings.TrimSpace(*patch.BindWAN)
	}
	if patch.HealthCheck != nil {
		inst.HealthCheck = *patch.HealthCheck
	}
	if patch.ActivationMode != nil {
		inst.ActivationMode = strings.TrimSpace(*patch.ActivationMode)
	}
	if patch.Policies != nil {
		inst.Policies = *patch.Policies
	}
	if patch.AccountIDs != nil {
		inst.AccountIDs = *patch.AccountIDs
	}
	if patch.Provider != nil && strings.TrimSpace(*patch.Provider) != "" {
		inst.Provider = strings.TrimSpace(*patch.Provider)
	}
	if patch.AuthMode != nil && strings.TrimSpace(*patch.AuthMode) != "" {
		inst.AuthMode = strings.TrimSpace(*patch.AuthMode)
	}
	if len(patch.Config) > 0 && string(patch.Config) != "null" {
		// Объединяем поля JSON-конфига (включая вложенный объект sa), чтобы не затирать неизменённые поля (pin/dns).
		var curMap, patchMap map[string]any
		if json.Unmarshal(inst.Config, &curMap) == nil && json.Unmarshal(patch.Config, &patchMap) == nil && curMap != nil && patchMap != nil {
			for k, v := range patchMap {
				if k == "sa" {
					if curSA, ok1 := curMap["sa"].(map[string]any); ok1 {
						if patchSA, ok2 := v.(map[string]any); ok2 {
							for sk, sv := range patchSA {
								curSA[sk] = sv
							}
							curMap["sa"] = curSA
							continue
						}
					}
				}
				curMap[k] = v
			}
			if merged, err := json.Marshal(curMap); err == nil {
				inst.Config = merged
			}
		} else {
			inst.Config = patch.Config
		}
	}
	if err := m.validateInstance(ctx, inst, id); err != nil {
		return engines.Instance{}, err
	}
	saved, err := m.store.Save(inst)
	if err != nil {
		return engines.Instance{}, err
	}

	// Снимаем интерфейс из политик Keenetic, которые были убраны при редактировании.
	if saved.NDMSIface != "" && m.opkgTun != nil {
		if len(prevPolicies) > 0 {
			newSet := map[string]bool{}
			if saved.IsExposedInNDMS() {
				for _, p := range saved.Policies {
					newSet[p] = true
				}
			}
			var removed []string
			for _, p := range prevPolicies {
				if !newSet[p] || (prevExpose && !saved.IsExposedInNDMS()) {
					removed = append(removed, p)
				}
			}
			if len(removed) > 0 {
				m.opkgTun.RemoveFromPolicies(ctx, saved.NDMSIface, removed)
			}
		}
		if saved.Role == engines.RoleClient && prevExpose && !saved.IsExposedInNDMS() {
			if err := m.opkgTun.ClearIPGlobal(ctx, saved.NDMSIface); err != nil {
				log.Printf("[keenloom] ClearIPGlobal(%s): %v", saved.NDMSIface, err)
			}
		}
	}

	if saved.Enabled {
		if saved.EffectiveActivationMode() == engines.ActivationAuto {
			m.stopUnlocked(ctx, saved.ID, "configuration")
		} else {
			if err := m.startLocked(ctx, saved.ID, nil, false); err != nil {
				m.queueRetry(saved.ID, err, nil)
				return saved, fmt.Errorf("Настройки сохранены, но запустить подключение не удалось. %w", err)
			}
		}
	}
	return saved, nil
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	unlock := m.lockOperation(id)
	defer unlock()

	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	m.stopUnlocked(ctx, id, "delete")
	if inst.NDMSIface != "" && m.opkgTun != nil {
		_ = m.opkgTun.SafeDelete(ctx, inst.NDMSIface)
	}
	_ = os.RemoveAll(filepath.Join(m.stateDir, id))
	_ = os.Remove(engines.ClientCredsPath(m.paths.RunDir, id))
	_ = os.Remove(engines.TeamsCachePath(m.paths.RunDir, id))
	_ = os.Remove(filepath.Join(m.paths.LogsDir(), id+".log"))
	m.mu.Lock()
	if rl := m.logs[id]; rl != nil {
		rl.Close()
		delete(m.logs, id)
	}
	delete(m.launches, id)

	m.mu.Unlock()
	if err := m.store.Delete(id); err != nil {
		return err
	}
	m.syncFirewall()
	return nil
}
