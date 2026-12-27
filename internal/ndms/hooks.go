package ndms

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	HookFileName = "55-keenloom.sh"
	spoolCap     = 256 * 1024
)

var hookDirs = []string{
	"/opt/etc/ndm/iflayerchanged.d",
	"/opt/etc/ndm/ifcreated.d",
	"/opt/etc/ndm/ifdestroyed.d",
	"/opt/etc/ndm/ifipchanged.d",
}

// Event описывает сетевое событие, записанное zero-fork хуком 55-keenloom.sh.
type Event struct {
	Type       string // iflayerchanged | ifcreated | ifdestroyed | ifipchanged
	ID         string // OpkgTun0, PPPoE0, ...
	SystemName string // opkgtun0, ppp1, ...
	Layer      string // conf | link | ipv4 | ipv6 | ctrl
	Level      string // running | disabled | pending
	Address    string
	Uptime     string
}

func RenderHookScript(spoolPath string) string {
	return fmt.Sprintf(`#!/bin/sh
d=${0%%/*}; d=${d%%.d}
up=; read up _ 2>/dev/null </proc/uptime
echo "type=${d##*/}&id=${id}&system_name=${system_name}&layer=${layer}&level=${level}&address=${address}&t=${up}" \
    2>/dev/null >> %s
exit 0
`, spoolPath)
}

// InstallHooks записывает zero-fork хук 55-keenloom.sh во все 4 каталога /opt/etc/ndm/*.d/.
func InstallHooks(spoolPath string) error {
	script := []byte(RenderHookScript(spoolPath))
	for _, dir := range hookDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
		if err := config.WriteFileAtomicIfChanged(filepath.Join(dir, HookFileName), script, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// RemoveHooks удаляет 55-keenloom.sh из всех каталогов /opt/etc/ndm/*.d/.
func RemoveHooks() {
	for _, dir := range hookDirs {
		_ = os.Remove(filepath.Join(dir, HookFileName))
	}
}

// ParseSpoolLine разбирает строку хука без url.ParseQuery (устойчиво к '%' в IPv6 zone ID).
func ParseSpoolLine(line string) (Event, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Event{}, false
	}
	var ev Event
	for _, part := range strings.Split(line, "&") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch k {
		case "type":
			ev.Type = v
		case "id":
			ev.ID = v
		case "system_name":
			ev.SystemName = v
		case "layer":
			ev.Layer = v
		case "level":
			ev.Level = v
		case "address":
			ev.Address = v
		case "t":
			ev.Uptime = v
		}
	}
	if ev.Type == "" {
		return Event{}, false
	}
	return ev, true
}

// SpoolReader читает события из tmpfs-спула с безопасной ротацией через rename (без ftruncate).
type SpoolReader struct {
	path   string
	offset int64
}

func NewSpoolReader(path string) *SpoolReader {
	return &SpoolReader{path: path}
}

// NewLiveSpoolReader пропускает события, записанные до запуска службы.
// Активное состояние восстанавливается из конфигурации, а не из истории хуков.
func NewLiveSpoolReader(path string) *SpoolReader {
	s := NewSpoolReader(path)
	if info, err := os.Stat(path); err == nil {
		s.offset = info.Size()
	}
	return s
}

// IPv4Gate хранит одно ожидание первого подключения узла. Повторная настройка
// заменяет ожидание, без фоновых задач и опроса RCI.
type IPv4Gate struct {
	mu    sync.Mutex
	iface string
	ready chan struct{}
}

func (g *IPv4Gate) Arm(iface string) <-chan struct{} {
	if g == nil || iface == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.iface = iface
	g.ready = make(chan struct{})
	return g.ready
}

func (g *IPv4Gate) Observe(events []Event) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready == nil {
		return
	}
	running := false
	for _, ev := range events {
		if ev.ID != g.iface {
			continue
		}
		switch ev.Type {
		case "ifcreated", "ifdestroyed":
			running = false
		case "iflayerchanged":
			if ev.Layer == "ipv4" {
				running = ev.Level == "running"
			}
		}
	}
	if running {
		close(g.ready)
		g.ready = nil
	}
}

// Drain считывает новые строки с последнего offset и ротирует файл при превышении 256 КБ.
func (s *SpoolReader) Drain() ([]Event, error) {
	f, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.offset = 0
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() < s.offset {
		s.offset = 0
	}
	if info.Size() == s.offset {
		return nil, nil
	}
	if _, err := f.Seek(s.offset, io.SeekStart); err != nil {
		return nil, err
	}

	var events []Event
	br := bufio.NewReader(f)
	for {
		line, readErr := br.ReadString('\n')
		if len(line) > 0 && strings.HasSuffix(line, "\n") {
			s.offset += int64(len(line))
			if ev, ok := ParseSpoolLine(line); ok {
				events = append(events, ev)
			}
		}
		if readErr != nil {
			break
		}
	}

	if s.offset >= spoolCap {
		_ = f.Close()
		if err := os.Rename(s.path, s.path+".1"); err == nil {
			s.offset = 0
		}
	}
	return events, nil
}

// Между сериями событий читаем спул реже.
func nextSpoolDelay(previous time.Duration, active bool) time.Duration {
	if active {
		return 500 * time.Millisecond
	}
	return min(previous*2, 5*time.Second)
}

// Watch запускает фоновый цикл чтения спула до отмены контекста.
func (s *SpoolReader) Watch(ctx context.Context, onBatch func([]Event)) {
	delay := 500 * time.Millisecond
	ticker := time.NewTimer(delay)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			events, err := s.Drain()
			delay = nextSpoolDelay(delay, err == nil && len(events) > 0)
			ticker.Reset(delay)
			if len(events) > 0 {
				onBatch(events)
			}
		}
	}
}
