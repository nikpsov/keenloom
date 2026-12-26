package instances

import (
	"context"
	"fmt"
	"log"
	"net"
	"time"
)

const (
	defaultWatchdogNormalInterval = 60 * time.Second
	defaultWatchdogFailInterval   = 15 * time.Second
	defaultWatchdogFailThreshold  = 4
	defaultWatchdogMaxRestarts    = 6
	defaultWatchdogCircuitPause   = 15 * time.Minute
	defaultProbeTimeout           = 5 * time.Second
)

var defaultProbeTargets = []string{
	"1.1.1.1:443",
	"1.0.0.1:443",
	"8.8.8.8:443",
}

// defaultProbeIface проверяет сквозную TCP-связность до внешних адресов строго через указанный Linux-интерфейс.
func defaultProbeIface(ctx context.Context, iface string, targets []string) bool {
	if iface == "" || len(targets) == 0 {
		return false
	}
	d := net.Dialer{
		Timeout: defaultProbeTimeout,
		Control: probeSocketControl(iface),
	}
	for _, target := range targets {
		pctx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
		conn, err := d.DialContext(pctx, "tcp4", target)
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
		if ctx.Err() != nil {
			return false
		}
	}
	return false
}

func (m *Manager) probeIface(ctx context.Context, iface string, targets []string) bool {
	if m.probeIfaceFn != nil {
		return m.probeIfaceFn(ctx, iface, targets)
	}
	return defaultProbeIface(ctx, iface, targets)
}

func (m *Manager) watchdogConfig() (normal, fail time.Duration, threshold, maxRestarts int, pause time.Duration) {
	normal = m.watchdogNormalInterval
	if normal <= 0 {
		normal = defaultWatchdogNormalInterval
	}
	fail = m.watchdogFailInterval
	if fail <= 0 {
		fail = defaultWatchdogFailInterval
	}
	threshold = m.watchdogFailThreshold
	if threshold <= 0 {
		threshold = defaultWatchdogFailThreshold
	}
	maxRestarts = m.watchdogMaxRestarts
	if maxRestarts <= 0 {
		maxRestarts = defaultWatchdogMaxRestarts
	}
	pause = m.watchdogCircuitPause
	if pause <= 0 {
		pause = defaultWatchdogCircuitPause
	}
	return
}

func (m *Manager) resetWatchdogRestarts(id string) {
	m.mu.Lock()
	delete(m.watchdogRestarts, id)
	m.mu.Unlock()
}

func (m *Manager) incWatchdogRestarts(id string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.watchdogRestarts == nil {
		m.watchdogRestarts = make(map[string]int)
	}
	m.watchdogRestarts[id]++
	return m.watchdogRestarts[id]
}

// startClientWatchdog запускает сквозную проверку трафика через opkgtunN для работающего клиента.
// При подтверждённом залипании инициирует мягкий перезапуск процесса через супервизор.
func (m *Manager) startClientWatchdog(id string, cur *runningEntry, kernelIface string) {
	if cur == nil || kernelIface == "" {
		return
	}
	cur.watchdogOnce.Do(func() {
		normalInt, failInt, failThreshold, maxRestarts, circuitPause := m.watchdogConfig()
		go func() {
			// Даём туннелю короткое время на стабилизацию маршрутов после RAWCONF.
			wait := normalInt
			if wait > 15*time.Second {
				wait = 15 * time.Second
			}
			failCount := 0
			for {
				timer := time.NewTimer(wait)
				select {
				case <-cur.stopCh:
					timer.Stop()
					return
				case <-timer.C:
				}

				m.mu.Lock()
				stillCurrent := m.running[id] == cur
				m.mu.Unlock()
				if !stillCurrent {
					return
				}

				probeCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				ok := m.probeIface(probeCtx, kernelIface, defaultProbeTargets)
				cancel()
				nowUnix := time.Now().Unix()

				if ok {
					wasDegraded := failCount > 0
					failCount = 0
					m.resetWatchdogRestarts(id)
					m.updateWatchdogHealth(id, cur, "ok", nowUnix)
					if wasDegraded && cur.ringLog != nil {
						cur.ringLog.Append(fmt.Sprintf("[health] %s: связность через %s восстановлена", id, kernelIface))
					}
					wait = normalInt
					continue
				}

				failCount++
				m.updateWatchdogHealth(id, cur, "degraded", nowUnix)
				msg := fmt.Sprintf("[health] %s: сквозная проба через %s не прошла (%d/%d)", id, kernelIface, failCount, failThreshold)
				if cur.ringLog != nil {
					cur.ringLog.Append(msg)
				}
				if failCount < failThreshold {
					wait = failInt
					continue
				}

				restarts := m.incWatchdogRestarts(id)
				if restarts > maxRestarts {
					pauseMsg := fmt.Sprintf("[health] %s: достигнут лимит перезапусков (%d) — пауза проверки на %s", id, maxRestarts, circuitPause)
					log.Print(pauseMsg)
					if cur.ringLog != nil {
						cur.ringLog.Append(pauseMsg)
					}
					m.updateWatchdogHealth(id, cur, "paused", nowUnix)
					failCount = 0
					wait = circuitPause
					m.resetWatchdogRestarts(id)
					continue
				}

				restartMsg := fmt.Sprintf("[health] %s: трафик через %s не проходит — перезапуск (%d/%d)", id, kernelIface, restarts, maxRestarts)
				log.Print(restartMsg)
				if cur.ringLog != nil {
					cur.ringLog.Append(restartMsg)
				}
				if err := cur.proc.SignalTerminate(); err != nil {
					log.Printf("[health] terminate %s: %v", id, err)
				}
				return
			}
		}()
	})
}

func (m *Manager) updateWatchdogHealth(id string, cur *runningEntry, health string, probeAt int64) {
	m.mu.Lock()
	if m.running[id] != cur {
		m.mu.Unlock()
		return
	}
	changed := cur.status.Health != health
	cur.status.Health = health
	cur.status.LastProbeAt = probeAt
	stCopy := cur.status
	m.mu.Unlock()
	if changed {
		m.emitState(stCopy)
	}
}
