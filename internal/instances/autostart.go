package instances

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/runtime"
)

var ErrDisabled = errors.New("Подключение выключено. Сначала включите его в списке.")

type launchStatus struct {
	initial                   string
	initialAt                 time.Time
	firstFailure, lastFailure time.Time
	failures                  uint64
	retry                     *launchRetry
}

type launchRetry struct {
	due     time.Time
	backoff *runtime.Backoff
}

// Restart проверяет сохранённый переключатель под той же блокировкой, что и Stop.
func (m *Manager) Restart(ctx context.Context, id string) error {
	defer m.lockOperation(id)()
	inst, ok := m.store.Get(id)
	if !ok {
		return ErrNotFound
	}
	if !inst.Enabled {
		return ErrDisabled
	}
	log.Printf("[vk-turn] restart %s reason=request", id)
	err := m.startLocked(ctx, id, nil, false)
	if err != nil {
		m.queueRetry(id, err, nil)
	}
	return err
}

func (m *Manager) Autostart(ctx context.Context) {
	for _, inst := range m.store.List() {
		m.autostartOne(ctx, inst.ID)
	}
}

func (m *Manager) autostartOne(ctx context.Context, id string) {
	defer m.lockOperation(id)()
	inst, ok := m.store.Get(id)
	if !ok {
		return
	}
	// Даже выключенный или ожидающий WAN клиент владеет своим OpkgTun.
	// Хаб должен дождаться готовности туннеля, прежде чем добавлять маршрут.
	if inst.Role == engines.RoleClient && m.exits != nil {
		m.exits.Expect(inst.NDMSIface)
	}
	result := "started"
	switch {
	case !inst.Enabled:
		result = "skipped-disabled"
	case inst.EffectiveActivationMode() == engines.ActivationAuto:
		result = "managed-auto"
	default:
		if err := m.startLocked(ctx, id, nil, false); err != nil {
			result = "failed"
			m.queueRetry(id, err, nil)
		}
	}
	m.mu.Lock()
	if m.launches == nil {
		m.launches = make(map[string]launchStatus)
	}
	s := m.launches[id]
	s.initial = result
	s.initialAt = time.Now().UTC()
	m.launches[id] = s
	m.mu.Unlock()
	log.Printf("[vk-turn] autostart %s: %s", id, result)
}

// Вызывается под блокировкой операции. Повторяем только запуск сохранённого
// постоянного подключения. Резервными клиентами управляет отдельная проверка WAN.
func (m *Manager) queueRetry(id string, err error, bo *runtime.Backoff) {
	inst, ok := m.store.Get(id)
	if !ok || !inst.Enabled || inst.EffectiveActivationMode() != engines.ActivationAlways || (inst.Role == engines.RoleServer && !hasActiveUsers(inst)) {
		log.Printf("[vk-turn] start %s failed: %v", id, err)
		return
	}
	if bo == nil {
		bo = runtime.NewBackoff()
	}
	delay := bo.Next()
	m.mu.Lock()
	if m.launches == nil {
		m.launches = make(map[string]launchStatus)
	}
	s := m.launches[id]
	s.failures++
	s.lastFailure = time.Now()
	if s.failures == 1 {
		s.firstFailure = s.lastFailure
	}
	s.retry = &launchRetry{s.lastFailure.Add(delay), bo}
	m.launches[id] = s
	m.mu.Unlock()
	log.Printf("[vk-turn] start %s failed, retry in >=%s: %v", id, delay, err)
}

func (m *Manager) clearRetryLocked(id string) {
	if s := m.launches[id]; s.retry != nil {
		s.retry = nil
		m.launches[id] = s
	}
}

// Использует существующий цикл, без отдельных таймеров для каждого туннеля.
func (m *Manager) retryDue(ctx context.Context, now time.Time) {
	m.mu.Lock()
	var due []string
	for id, s := range m.launches {
		if s.retry != nil && !now.Before(s.retry.due) {
			due = append(due, id)
		}
	}
	m.mu.Unlock()
	for _, id := range due {
		if ctx.Err() != nil {
			return
		}
		m.retryOne(ctx, id, now)
	}
}

func (m *Manager) retryOne(ctx context.Context, id string, now time.Time) {
	defer m.lockOperation(id)()
	m.mu.Lock()
	retry := m.launches[id].retry
	if retry == nil || now.Before(retry.due) || ctx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.clearRetryLocked(id)
	running := m.running[id] != nil && m.running[id].proc.Running()
	m.mu.Unlock()
	inst, ok := m.store.Get(id)
	if !ok || running || !inst.Enabled || inst.EffectiveActivationMode() != engines.ActivationAlways {
		return
	}
	attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := m.startLocked(attempt, id, nil, false); err != nil {
		m.queueRetry(id, err, retry.backoff)
		return
	}
	log.Printf("[vk-turn] retry %s: started", id)
}

// Diagnostics не экспортирует имя, конфигурацию, адреса или текст ошибок.
func (m *Manager) Diagnostics() []string {
	var lines []string
	ifaces, ifaceErr := net.Interfaces()
	states := make(map[string]string, len(ifaces))
	for _, iface := range ifaces {
		states[iface.Name] = "down"
		if iface.Flags&net.FlagUp != 0 {
			states[iface.Name] = "up"
		}
	}
	for _, v := range m.ListViews() {
		m.mu.Lock()
		s := m.launches[v.ID]
		running := m.running[v.ID] != nil && m.running[v.ID].proc.Running()
		m.mu.Unlock()
		if s.initial == "" {
			s.initial = "not-evaluated"
		}
		line := fmt.Sprintf("id=%q role=%q engine=%q enabled=%t mode=%s state=%s autostart=%s retry=%t process_running=%t", v.ID, v.Role, v.Engine, v.Enabled, v.EffectiveActivationMode(), v.Runtime.State, s.initial, s.retry != nil, running)
		if !s.initialAt.IsZero() {
			line += " autostart_at=" + s.initialAt.Format(time.RFC3339)
		}
		if v.KernelIface != "" {
			state := states[v.KernelIface]
			if ifaceErr != nil {
				state = "unknown"
			} else if state == "" {
				state = "missing"
			}
			line += " interface=" + state
		}
		if s.failures > 0 {
			line += fmt.Sprintf(" start_failures=%d first=%s last=%s", s.failures, s.firstFailure.UTC().Format(time.RFC3339), s.lastFailure.UTC().Format(time.RFC3339))
		}
		lines = append(lines, line)
	}
	if m.wanBind != nil {
		lines = append(lines, m.wanBind.Diagnostics())
	}
	return lines
}
