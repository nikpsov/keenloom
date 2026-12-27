package instances

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/ndms"
)

const (
	defaultAutoFailoverTick         = 15 * time.Second
	defaultAutoFailoverFailCount    = 3
	defaultAutoFailoverRecoverDelay = 5 * time.Minute
	defaultAutoFailoverOtherGWDelay = 60 * time.Second
)

type autoFailoverState struct {
	managed      bool      // true — процесс запущен автоматикой (ручной запуск не трогаем)
	failStreak   int       // сбоев прямой пробы подряд
	okSince      time.Time // момент начала стабильной работы прямого канала
	otherGWSince time.Time // момент переключения defaultgw на более приоритетный WAN
	reason       string    // понятное пояснение состояния для UI
	probeHeld    bool      // удерживается ли ссылка "probe:<id>" в WANBindManager
}

func (m *Manager) autoFailoverConfig() (tick time.Duration, failCount int, recoverDelay, otherGWDelay time.Duration) {
	tick = m.autoFailoverTick
	if tick <= 0 {
		tick = defaultAutoFailoverTick
	}
	failCount = m.autoFailoverFailCount
	if failCount <= 0 {
		failCount = defaultAutoFailoverFailCount
	}
	recoverDelay = m.autoFailoverRecoverDelay
	if recoverDelay <= 0 {
		recoverDelay = defaultAutoFailoverRecoverDelay
	}
	otherGWDelay = m.autoFailoverOtherGWDelay
	if otherGWDelay <= 0 {
		otherGWDelay = defaultAutoFailoverOtherGWDelay
	}
	return
}

// StartAutoFailover запускает фоновый цикл отслеживания ограничений для клиентов
// с режимом ActivationMode == "auto". Shutdown отменяет цикл и ждёт его завершения.
func (m *Manager) StartAutoFailover(_ context.Context) {
	m.mu.Lock()
	if m.autoCancel != nil {
		m.mu.Unlock()
		return
	}
	// Время жизни цикла ограничено Shutdown, а не HTTP-запросом включения.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.autoCancel, m.autoDone = cancel, done
	m.mu.Unlock()

	tick, _, _, _ := m.autoFailoverConfig()
	go func() {
		defer close(done)
		// Короткая пауза после старта демона, чтобы интерфейсы и RCI проинициализировались.
		firstWait := tick
		if firstWait > 5*time.Second {
			firstWait = 5 * time.Second
		}
		timer := time.NewTimer(firstWait)
		defer timer.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}

			stepCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			m.runAutoFailoverStep(stepCtx, time.Now())
			cancel()

			m.retryDue(ctx, time.Now())
			timer.Reset(tick)
		}
	}()
}

func (m *Manager) stopAutoFailoverLoop() {
	m.mu.Lock()
	cancel, done := m.autoCancel, m.autoDone
	m.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	m.mu.Lock()
	if m.autoDone == done {
		m.autoCancel, m.autoDone = nil, nil
	}
	m.mu.Unlock()
}

func (m *Manager) autoStateLocked(id string) *autoFailoverState {
	if m.autoStates == nil {
		m.autoStates = make(map[string]*autoFailoverState)
	}
	st := m.autoStates[id]
	if st == nil {
		st = &autoFailoverState{reason: "Ожидание: прямой доступ работает"}
		m.autoStates[id] = st
	}
	return st
}

func (m *Manager) setAutoReason(id, reason string) {
	m.mu.Lock()
	st := m.autoStateLocked(id)
	changed := st.reason != reason
	st.reason = reason
	curStatus := m.runtimeLocked(id)
	m.mu.Unlock()
	if changed {
		m.emitState(curStatus)
	}
}

func (m *Manager) listWANsForAuto(ctx context.Context) ([]ndms.WANInfo, error) {
	if m.listWANsFn != nil {
		return m.listWANsFn(ctx)
	}
	if m.opkgTun == nil {
		return nil, nil
	}
	return m.opkgTun.ListWANs(ctx)
}

func (m *Manager) startForAuto(ctx context.Context, id string) error {
	if m.autoStartFn != nil {
		return m.autoStartFn(ctx, id)
	}
	defer m.lockOperation(id)()
	return m.startLocked(ctx, id, nil, true)
}

func (m *Manager) stopForAuto(ctx context.Context, id string) {
	if m.autoStopFn != nil {
		m.autoStopFn(ctx, id)
		return
	}
	defer m.lockOperation(id)()
	m.stopUnlocked(ctx, id, "auto-failover")
}

func (m *Manager) isRunningForAuto(id string) bool {
	if m.autoIsRunningFn != nil {
		return m.autoIsRunningFn(id)
	}
	m.mu.Lock()
	_, ok := m.running[id]
	m.mu.Unlock()
	return ok
}

type autoClient struct{ BindWAN, NDMSIface string }

// Не копируем серверные списки пользователей и JSON всех конфигураций на каждом тике.
func (s *Store) autoClients() map[string]autoClient {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out map[string]autoClient
	for id, inst := range s.items {
		if inst.Role == engines.RoleClient && inst.Enabled && inst.EffectiveActivationMode() == engines.ActivationAuto && strings.TrimSpace(inst.BindWAN) != "" {
			if out == nil {
				out = make(map[string]autoClient)
			}
			out[id] = autoClient{inst.BindWAN, inst.NDMSIface}
		}
	}
	return out
}

// runAutoFailoverStep выполняет один проход проверки для всех клиентов в режиме ActivationAuto.
func (m *Manager) runAutoFailoverStep(ctx context.Context, now time.Time) {
	_, failThreshold, recoverDelay, otherGWDelay := m.autoFailoverConfig()

	activeAuto := m.store.autoClients()

	// Освобождаем probe-ссылки для инстансов, которые больше не в режиме auto.
	m.mu.Lock()
	var staleIDs []string
	for id, st := range m.autoStates {
		if _, ok := activeAuto[id]; !ok {
			if st.probeHeld {
				staleIDs = append(staleIDs, id)
			}
			delete(m.autoStates, id)
		}
	}
	m.mu.Unlock()
	for _, id := range staleIDs {
		if m.wanBind != nil {
			m.wanBind.Release(ctx, "probe:"+id)
		}
	}

	if len(activeAuto) == 0 {
		return
	}

	wans, err := m.listWANsForAuto(ctx)
	if err != nil {
		return
	}
	wanByID := make(map[string]ndms.WANInfo, len(wans))
	for _, w := range wans {
		wanByID[w.ID] = w
	}

	for id, inst := range activeAuto {
		running := m.isRunningForAuto(id)
		m.mu.Lock()
		st := m.autoStateLocked(id)
		managed := st.managed
		m.mu.Unlock()

		// Если пользователь запустил клиент вручную — автоматика его не трогает.
		if running && !managed {
			m.setAutoReason(id, "Запущен вручную")
			continue
		}

		wan, found := wanByID[inst.BindWAN]
		if !found || !wan.Connected || strings.TrimSpace(wan.SystemName) == "" {
			m.releaseAutoProbe(ctx, id)
			m.mu.Lock()
			st := m.autoStateLocked(id)
			st.failStreak = 0
			st.okSince = time.Time{}
			st.otherGWSince = time.Time{}
			m.mu.Unlock()
			if running && managed {
				log.Printf("[auto] %s: подключение %s не активно — останавливаю резервный туннель", id, inst.BindWAN)
				m.stopForAuto(ctx, id)
			}
			m.setAutoReason(id, "Ожидание подключения "+inst.BindWAN)
			continue
		}

		// Проверка мульти-WAN: активен ли сейчас более приоритетный интерфейс (не BindWAN и не сам OpkgTunN).
		otherGW := hasOtherDefaultGW(wans, inst.BindWAN, inst.NDMSIface)
		if !running && (!wan.DefaultGW && otherGW) {
			m.mu.Lock()
			st := m.autoStateLocked(id)
			st.failStreak = 0
			st.okSince = time.Time{}
			m.mu.Unlock()
			m.setAutoReason(id, "Активно более приоритетное подключение")
			continue
		}
		if running && managed && otherGW {
			m.mu.Lock()
			st := m.autoStateLocked(id)
			if st.otherGWSince.IsZero() {
				st.otherGWSince = now
			}
			elapsed := now.Sub(st.otherGWSince)
			m.mu.Unlock()
			if elapsed >= otherGWDelay {
				log.Printf("[auto] %s: активно более приоритетное подключение (%s) — останавливаю резервный туннель", id, elapsed.Round(time.Second))
				m.stopForAuto(ctx, id)
				m.setAutoReason(id, "Активно более приоритетное подключение")
				continue
			}
			m.setAutoReason(id, "Восстановлено основное подключение — ожидание")
			continue
		}

		m.mu.Lock()
		m.autoStateLocked(id).otherGWSince = time.Time{}
		m.mu.Unlock()

		// Гарантируем таблицу ip rule oif <modem_if>, чтобы прямая проба шла строго через модем.
		sysName := wan.SystemName
		if m.wanBind != nil {
			acquiredSys, berr := m.wanBind.Acquire(ctx, "probe:"+id, wan)
			if berr != nil {
				m.setAutoReason(id, "Ошибка маршрута привязки: "+berr.Error())
				continue
			}
			sysName = acquiredSys
			m.mu.Lock()
			m.autoStateLocked(id).probeHeld = true
			m.mu.Unlock()
		}

		directOK := m.probeIface(ctx, sysName, defaultProbeTargets)
		if !directOK {
			m.mu.Lock()
			st := m.autoStateLocked(id)
			st.okSince = time.Time{}
			st.failStreak++
			streak := st.failStreak
			m.mu.Unlock()

			if !running {
				if streak >= failThreshold {
					log.Printf("[auto] %s: обнаружены ограничения на %s (%d/%d) — запускаю резервный туннель", id, inst.BindWAN, streak, failThreshold)
					if rl := m.getRingLog(id); rl != nil {
						rl.Append(fmt.Sprintf("[auto] ограничения на %s — автоматический запуск туннеля", inst.BindWAN))
					}
					m.mu.Lock()
					st := m.autoStateLocked(id)
					st.managed = true
					st.reason = "Включён из-за ограничений на " + inst.BindWAN
					m.mu.Unlock()
					if serr := m.startForAuto(ctx, id); serr != nil {
						log.Printf("[auto] %s: ошибка запуска: %v", id, serr)
						m.mu.Lock()
						m.autoStateLocked(id).managed = false
						m.mu.Unlock()
						m.setAutoReason(id, "Ошибка запуска: "+serr.Error())
					} else {
						m.setAutoReason(id, "Включён из-за ограничений на "+inst.BindWAN)
					}
				} else {
					m.setAutoReason(id, fmt.Sprintf("Проверка ограничений (%d/%d)", streak, failThreshold))
				}
			} else if managed {
				m.setAutoReason(id, "Активен из-за ограничений на "+inst.BindWAN)
			}
			continue
		}

		// Прямой доступ на BindWAN работает.
		m.mu.Lock()
		st = m.autoStateLocked(id)
		st.failStreak = 0
		if running && managed {
			justRecovered := st.okSince.IsZero()
			if justRecovered {
				st.okSince = now
			}
			elapsed := now.Sub(st.okSince)
			m.mu.Unlock()
			if justRecovered {
				log.Printf("[auto] %s: прямой доступ на %s восстановлен — жду стабильности %s", id, inst.BindWAN, recoverDelay)
				if rl := m.getRingLog(id); rl != nil {
					rl.Append(fmt.Sprintf("[auto] прямой доступ восстановлен — ожидание стабильности %s", recoverDelay))
				}
			}
			if elapsed >= recoverDelay {
				log.Printf("[auto] %s: прямой доступ стабилен (%s) — останавливаю резервный туннель", id, elapsed.Round(time.Second))
				if rl := m.getRingLog(id); rl != nil {
					rl.Append("[auto] прямой доступ стабилен — туннель переведён в режим ожидания")
				}
				m.stopForAuto(ctx, id)
				m.setAutoReason(id, "Ожидание: прямой доступ работает")
			} else {
				m.setAutoReason(id, "Прямой доступ восстановлен — ожидание стабильности")
			}
		} else {
			st.okSince = time.Time{}
			m.mu.Unlock()
			m.setAutoReason(id, "Ожидание: прямой доступ работает")
		}
	}
}

func (m *Manager) releaseAutoProbe(ctx context.Context, id string) {
	m.mu.Lock()
	st := m.autoStates[id]
	held := st != nil && st.probeHeld
	if st != nil {
		st.probeHeld = false
	}
	m.mu.Unlock()
	if held && m.wanBind != nil {
		m.wanBind.Release(ctx, "probe:"+id)
	}
}

func hasOtherDefaultGW(wans []ndms.WANInfo, bindWAN, ownNDMSIface string) bool {
	for _, w := range wans {
		if !w.DefaultGW || !w.Connected {
			continue
		}
		if strings.EqualFold(w.ID, bindWAN) {
			continue
		}
		if ownNDMSIface != "" && strings.EqualFold(w.ID, ownNDMSIface) {
			continue
		}
		return true
	}
	return false
}
