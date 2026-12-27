package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	goRuntime "runtime"
	"strings"

	"github.com/nikpsov/keenloom/internal/engines"
)

func (m *Manager) AddUser(ctx context.Context, id string, user engines.ServerUser) (engines.ServerUser, error) {
	unlock := m.lockOperation(id)
	defer unlock()

	inst, ok := m.store.Get(id)
	if !ok {
		return engines.ServerUser{}, ErrNotFound
	}
	if inst.Role != engines.RoleServer {
		return engines.ServerUser{}, errors.New("пользователи доступны только для серверов")
	}
	if user.ID == "" {
		user.ID = "u-" + NewRandomPassword(4)
	}
	if user.Password == "" {
		user.Password = NewRandomPassword(12)
	}
	if user.MaxWorkers <= 0 {
		var srvCfg struct {
			DefaultWorkers int `json:"defaultWorkers"`
		}
		_ = json.Unmarshal(inst.Config, &srvCfg)
		user.MaxWorkers = engines.NormalizeWorkers(srvCfg.DefaultWorkers, goRuntime.GOARCH)
	} else {
		user.MaxWorkers = engines.NormalizeWorkers(user.MaxWorkers, goRuntime.GOARCH)
	}
	user.Enabled = true
	inst.Users = append(inst.Users, user)
	if _, err := m.store.Save(inst); err != nil {
		return engines.ServerUser{}, err
	}
	if inst.Enabled {
		_ = m.startLocked(ctx, inst.ID, nil, false)
	}
	return user, nil
}

type UserPatch struct {
	Name       *string `json:"name,omitempty"`
	MaxWorkers *int    `json:"maxWorkers,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
}

func parseServerRoutingPolicy(raw json.RawMessage) string {
	var cfg struct {
		RoutingPolicy string `json:"routingPolicy"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ""
	}
	p := strings.TrimSpace(cfg.RoutingPolicy)
	if strings.EqualFold(p, "default") || strings.EqualFold(p, "none") {
		return ""
	}
	return p
}

func hasActiveUsers(inst engines.Instance) bool {
	for _, u := range inst.Users {
		if u.Enabled {
			return true
		}
	}
	return false
}

func (m *Manager) UpdateUser(ctx context.Context, id, uid string, patch UserPatch) (engines.ServerUser, error) {
	return m.changeUser(ctx, id, uid, func(u *engines.ServerUser) {
		if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" {
			u.Name = strings.TrimSpace(*patch.Name)
		}
		if patch.MaxWorkers != nil && *patch.MaxWorkers > 0 {
			u.MaxWorkers = engines.NormalizeWorkers(*patch.MaxWorkers, goRuntime.GOARCH)
		}
		if patch.Enabled != nil {
			u.Enabled = *patch.Enabled
		}
	})
}

func (m *Manager) RotateUserKey(ctx context.Context, id, uid string) (engines.ServerUser, error) {
	return m.changeUser(ctx, id, uid, func(u *engines.ServerUser) { u.Password = NewRandomPassword(12) })
}

func (m *Manager) DeleteUser(ctx context.Context, id, uid string) error {
	_, err := m.changeUser(ctx, id, uid, nil)
	return err
}

// nil удаляет пользователя. Решение об остановке принимаем по новому списку.
func (m *Manager) changeUser(ctx context.Context, id, uid string, change func(*engines.ServerUser)) (engines.ServerUser, error) {

	unlock := m.lockOperation(id)
	defer unlock()

	inst, ok := m.store.Get(id)
	if !ok {
		return engines.ServerUser{}, ErrNotFound
	}
	if inst.Role != engines.RoleServer {
		return engines.ServerUser{}, errors.New("пользователи доступны только для серверов")
	}
	for i, u := range inst.Users {
		if u.ID != uid {
			continue
		}
		if change == nil {
			inst.Users = append(inst.Users[:i], inst.Users[i+1:]...)
		} else {
			change(&u)
			inst.Users[i] = u
		}
		stop := inst.Enabled && !hasActiveUsers(inst)
		if stop {
			inst.Enabled = false
		}
		if _, err := m.store.Save(inst); err != nil {
			return engines.ServerUser{}, err
		}
		if stop {
			m.stopUnlocked(ctx, id, "users-changed")
			m.setStatus(id, engines.RuntimeStatus{ID: id, State: "stopped", LastError: "сервер остановлен: нет активных пользователей"})
		} else if inst.Enabled {
			_ = m.startLocked(ctx, id, nil, false)
		}
		return u, nil
	}
	return engines.ServerUser{}, errors.New("пользователь не найден")
}

func (m *Manager) UserLink(id, uid string) (string, error) {
	inst, ok := m.store.Get(id)
	if !ok {
		return "", ErrNotFound
	}
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return "", fmt.Errorf("движок %q не найден", inst.Engine)
	}
	var target *engines.ServerUser
	for i := range inst.Users {
		if inst.Users[i].ID == uid {
			target = &inst.Users[i]
			break
		}
	}
	if target == nil {
		return "", errors.New("пользователь не найден")
	}
	stateDir := filepath.Join(m.stateDir, inst.ID)
	return adapter.EncodeUserLink(&inst, target, stateDir)
}

// UserAltLink возвращает альтернативную ссылку (например, wdtt:// для qWDTT WG/Dual)
// и человекочитаемую подпись вкладки.
func (m *Manager) UserAltLink(id, uid string) (string, string, bool) {
	inst, ok := m.store.Get(id)
	if !ok {
		return "", "", false
	}
	adapter, ok := m.registry.Get(inst.Engine)
	if !ok {
		return "", "", false
	}
	var target *engines.ServerUser
	for i := range inst.Users {
		if inst.Users[i].ID == uid {
			target = &inst.Users[i]
			break
		}
	}
	if target == nil {
		return "", "", false
	}
	type wdttEncoder interface {
		EncodeWDTTUserLink(inst *engines.Instance, user *engines.ServerUser) (string, error)
	}
	if enc, ok := adapter.(wdttEncoder); ok {
		if link, err := enc.EncodeWDTTUserLink(&inst, target); err == nil && link != "" {
			return link, "WDTT", true
		}
	}
	return "", "", false
}
