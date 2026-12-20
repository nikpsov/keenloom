package routing

import (
	"context"

	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/sysmon"
)

// The active snapshot is independent of unconfirmed draft edits. Persist only
// encrypted profiles and the selection. LX receives a private file in tmpfs.
type selection struct {
	Saved savedDraft `json:"saved"`
	MAC   string     `json:"mac"`
}
type session struct {
	selection
	policy
	guard, paths network
	cmd          *exec.Cmd
	done         chan struct{}
	file         string
	hooked       bool
	started      time.Time
	retries      int
}
type router struct {
	dir              string
	enabled          bool
	active, previous *session
	timer            *time.Timer
	until            time.Time
	warning          string
}

func (m *Module) binary() string {
	if hasBundle() {
		return bundledCore
	}
	if mgr := m.manager.Load(); mgr != nil && mgr.HasBinary(CoreID, CoreID) {
		return mgr.BinaryPath(CoreID, CoreID)
	}
	return bundledCore
}
func (m *Module) hasCore() bool {
	info, e := os.Stat(m.binary())
	return e == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

func (m *Module) prepareSession(sel selection) (*session, error) {
	if !m.hasCore() {
		return nil, errors.New("установите ядро sing-box-lx в настройках компонентов")
	}
	if free := sysmon.AvailableMemoryKB(); free < 64*1024 {
		return nil, errors.New("для запуска освободите не менее 64 МиБ оперативной памяти")
	}
	if sel.MAC == "" || mac(sel.MAC) != sel.MAC {
		return nil, errors.New("выберите устройство домашней сети")
	}
	p, e := Compile(sel.Saved.Draft)
	if e != nil {
		return nil, e
	}
	in, e := m.runtimeSnapshotLocked(sel.Saved, p)
	if e != nil {
		return nil, e
	}
	if e = os.MkdirAll(m.dir, 0700); e != nil {
		return nil, e
	}
	var pool struct {
		Next    int
		Started time.Time
	}
	if _, e := config.ReadJSONFile(m.path+".pool", &pool); e != nil || pool.Next < 0 || pool.Next > 512 {
		return nil, errors.New("не удалось прочитать состояние временных адресов")
	}
	if pool.Next == 512 {
		if time.Since(pool.Started) < 24*time.Hour {
			return nil, errors.New("слишком много изменений за сутки. Повторите позже")
		}
		pool.Next = 0
	}
	if pool.Next == 0 {
		pool.Started = time.Now()
	}
	gen := pool.Next
	pool.Next++
	file := filepath.Join(m.dir, fmt.Sprintf("lx-%d.json", gen))
	pol, e := in.render(sel.MAC, ipv6Enabled(), gen, file+".db")
	if e != nil {
		return nil, e
	}
	os.Remove(file + ".db")
	if e = config.WriteFileAtomic(file, pol.config, 0600); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, m.binary(), "check", "-c", file).Run() != nil {
		os.Remove(file)
		return nil, errors.New("ядро отклонило настройки. Проверьте параметры сервера и версию ядра")
	}
	pol.config = nil
	if e = config.WriteJSONAtomic(m.path+".pool", pool, 0600); e != nil {
		os.Remove(file)
		return nil, e
	}
	return &session{selection: sel, policy: pol, file: file}, nil
}

func (s *session) cleanup() {
	if s != nil {
		os.Remove(s.file)
		os.Remove(s.file + ".db")
	}
}
func (s *session) running() bool {
	if s == nil || s.cmd == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}
func (s *session) halt() {
	if s.running() {
		s.cmd.Process.Signal(os.Interrupt)
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
			s.cmd.Process.Kill()
			<-s.done
		}
	}
	s.cmd = nil
}
func (s *session) stop() error {
	if s == nil {
		return nil
	}
	var e error
	if s.hooked {
		if err := os.Remove(hook); err != nil && !os.IsNotExist(err) {
			e = err
		}
		s.hooked = false
	}
	e = errors.Join(e, s.paths.remove())
	s.paths = nil
	s.halt()
	e = errors.Join(e, s.guard.remove())
	s.guard = nil
	return e
}
func (m *Module) launch(s *session) error {
	cmd := exec.Command(m.binary(), "run", "-c", s.file)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=48MiB")
	if e := cmd.Start(); e != nil {
		return errors.New("не удалось запустить sing-box-lx")
	}
	done := make(chan struct{})
	s.done = done
	s.cmd = cmd
	s.started = time.Now()
	go func() {
		cmd.Wait()
		close(done)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active != s || s.cmd != cmd {
			return
		}
		if m.timer != nil {
			m.rollback()
			m.warning = "Ядро остановилось. Новые настройки отменены."
			return
		}
		if time.Since(s.started) > time.Minute {
			s.retries = 0
		}
		m.warning = "Ядро остановилось. Проверьте доступность сервера и память роутера."
		if s.retries < 2 {
			s.retries++
			time.AfterFunc(3*time.Second, func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				if m.active == s && s.cmd == cmd && m.enabled {
					if m.launch(s) == nil {
						m.warning = ""
					}
				}
			})
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for s.running() && time.Now().Before(deadline) {
		conn, e := net.DialTimeout("tcp4", "127.0.0.1:36530", 200*time.Millisecond)
		if e == nil {
			conn.Close()
			time.Sleep(250 * time.Millisecond)
			if s.running() {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	s.halt()
	return errors.New("ядро не открыло порты 36530–36535. Проверьте занятые порты и память")
}

func (m *Module) activate(s *session) error {
	if s == nil {
		return nil
	}
	if e := preflight(s.dual); e != nil {
		return e
	}
	guard, paths := s.rules()
	if e := guard.install(); e != nil {
		return e
	}
	s.guard = guard
	if e := m.launch(s); e != nil {
		return errors.Join(e, s.stop())
	}
	if e := paths.install(); e != nil {
		return errors.Join(e, s.stop())
	}
	s.paths = paths
	if e := s.armHook(); e != nil {
		return errors.Join(e, s.stop())
	}
	s.hooked = strings.HasPrefix(s.file, "/var/run/keenloom/routing/")
	m.active = s
	return nil
}
func (m *Module) rollback() {
	if m.timer == nil {
		return
	}
	m.timer.Stop()
	m.timer = nil
	trial, old := m.active, m.previous
	barrier, err := protectSwitch(trial)
	if err == nil {
		defer barrier.remove()
	}
	m.active = nil
	m.previous = nil
	e := trial.stop()
	trial.cleanup()
	if e = errors.Join(e, m.activate(old)); e != nil {
		m.warning = "Проверьте восстановление сети. " + e.Error()
	}
}
func (m *Module) shutdown() error {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	e := m.active.stop()
	m.active.cleanup()
	m.previous.cleanup()
	m.active = nil
	m.previous = nil
	return e
}
func (m *Module) Start(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.enabled {
		return nil
	}
	m.enabled = true
	var sel selection
	found, e := config.ReadJSONFile(m.path+".active", &sel)
	if e == nil && found {
		var s *session
		s, e = m.prepareSession(sel)
		if e == nil {
			e = m.activate(s)
			if e != nil {
				s.cleanup()
			}
		}
	}
	if e != nil {
		m.warning = "Не удалось восстановить маршрут. " + e.Error()
	}
	return nil
}
func (m *Module) revision() uint64 {
	if m.active != nil {
		return m.active.Saved.Revision
	}
	return 0
}
func (m *Module) runtime(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.enabled {
		problem(w, 409, "Включите компонент маршрутизации.")
		return
	}
	if r.Method == "POST" {
		var req struct {
			Mode, MAC        string
			Revision, Active uint64
		}
		if decode(http.MaxBytesReader(w, r.Body, 1024), &req) != nil {
			problem(w, 400, "Проверьте запрос.")
			return
		}
		if req.Active != m.revision() {
			problem(w, 409, "Состояние изменилось. Обновите страницу.")
			return
		}
		if e := m.execute(req.Mode, req.MAC, req.Revision); e != nil {
			problem(w, 422, e.Error())
			return
		}
	}
	state := object{"active": m.revision(), "running": m.active.running(), "clients": clients(), "installed": m.hasCore(), "warning": m.warning}
	if m.active != nil {
		state["mac"] = m.active.mac
		state["strict"] = m.active.strict
		state["dual"] = m.active.dual
	}
	if m.timer != nil {
		state["remaining"] = max(1, int(time.Until(m.until).Seconds()))
	}
	send(w, 200, state)
}
func (m *Module) execute(mode, hw string, revision uint64) error {
	switch mode {
	case "apply":
		if m.timer != nil {
			return errors.New("сначала подтвердите или отмените текущее изменение")
		}
		saved, _, e := m.readLocked()
		if e != nil {
			return e
		}
		if saved.Revision != revision {
			return errors.New("черновик изменился. Обновите страницу")
		}
		hw = mac(strings.TrimSpace(hw))
		found := false
		for _, v := range clients() {
			if v.MAC == hw {
				found = true
			}
		}
		if !found {
			return errors.New("устройство не найдено. Подключите его к домашней сети")
		}
		s, e := m.prepareSession(selection{saved, hw})
		if e != nil {
			return e
		}
		old := m.active
		barrier, err := protectSwitch(old)
		if err != nil {
			s.cleanup()
			return err
		}
		defer barrier.remove()
		if e = old.stop(); e != nil {
			s.cleanup()
			m.active = nil
			return errors.Join(e, m.activate(old))
		}
		m.active = nil
		if e = m.activate(s); e != nil {
			s.cleanup()
			return errors.Join(e, m.activate(old))
		}
		m.previous = old
		m.warning = ""
		m.until = time.Now().Add(90 * time.Second)
		m.timer = time.AfterFunc(90*time.Second, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.active == s {
				m.rollback()
			}
		})
	case "confirm":
		if m.timer == nil || !m.active.running() || time.Now().After(m.until) {
			return errors.New("срок подтверждения истёк")
		}
		if e := config.WriteJSONAtomic(m.path+".active", m.active.selection, 0600); e != nil {
			return e
		}
		m.timer.Stop()
		m.timer = nil
		m.previous.cleanup()
		m.previous = nil
	case "cancel":
		m.rollback()
	case "stop":
		if e := os.Remove(m.path + ".active"); e != nil && !os.IsNotExist(e) {
			return e
		}
		m.warning = ""
		return m.shutdown()
	default:
		return errors.New("неизвестная команда")
	}
	return nil
}
