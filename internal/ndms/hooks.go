package ndms

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
		if err := config.WriteFileAtomic(filepath.Join(dir, HookFileName), script, 0o755); err != nil {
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
		_ = os.Rename(s.path, s.path+".1")
		s.offset = 0
	}
	return events, nil
}

// Watch запускает фоновый цикл чтения спула до отмены контекста.
func (s *SpoolReader) Watch(ctx context.Context, onEvent func(Event)) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			events, err := s.Drain()
			if err != nil {
				continue
			}
			for _, ev := range events {
				onEvent(ev)
			}
		}
	}
}
