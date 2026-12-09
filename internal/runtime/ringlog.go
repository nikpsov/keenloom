package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultRingLogCap = 512 * 1024

// RingLog хранит ограниченный лог процесса в tmpfs (<= 512 КБ) и отдаёт хвост строк.
type RingLog struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	onLine   func(ts, line string)
	f        *os.File
	size     int64
}

func NewRingLog(path string, maxBytes int64, onLine func(ts, line string)) *RingLog {
	if maxBytes <= 0 {
		maxBytes = DefaultRingLogCap
	}
	return &RingLog{
		path:     path,
		maxBytes: maxBytes,
		onLine:   onLine,
	}
}

func (l *RingLog) ensureOpenLocked() error {
	if l.f != nil {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	} else {
		l.size = 0
	}
	l.f = f
	return nil
}

func (l *RingLog) Path() string { return l.path }

// Write реализует io.Writer (удобно для log.SetOutput(io.MultiWriter(os.Stderr, ringLog))).
// Строки пишутся как есть без дублирования префикса времени.
func (l *RingLog) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	l.mu.Lock()
	if err := l.ensureOpenLocked(); err == nil {
		n, werr := l.f.Write(p)
		if werr != nil {
			_ = l.f.Close()
			l.f = nil
		} else {
			l.size += int64(n)
			if l.size > l.maxBytes {
				l.trimLocked()
			}
		}
	}
	l.mu.Unlock()
	return len(p), nil
}

func (l *RingLog) Append(line string) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	ts := time.Now().Format("15:04:05")
	formatted := ts + " " + line + "\n"

	l.mu.Lock()
	if err := l.ensureOpenLocked(); err == nil {
		n, werr := l.f.WriteString(formatted)
		if werr != nil {
			_ = l.f.Close()
			l.f = nil
		} else {
			l.size += int64(n)
			if l.size > l.maxBytes {
				l.trimLocked()
			}
		}
	}
	cb := l.onLine
	l.mu.Unlock()

	if cb != nil {
		cb(ts, line)
	}
}

func (l *RingLog) trimLocked() {
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	raw, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	keep := int(l.maxBytes / 2)
	if len(raw) <= keep {
		l.size = int64(len(raw))
		return
	}
	tail := raw[len(raw)-keep:]
	if idx := strings.IndexByte(string(tail), '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	if err := os.WriteFile(l.path, tail, 0o600); err == nil {
		l.size = int64(len(tail))
	}
}

func (l *RingLog) Close() {
	l.mu.Lock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	l.mu.Unlock()
}

func (l *RingLog) Tail(n int) []string {
	l.mu.Lock()
	raw, err := os.ReadFile(l.path)
	l.mu.Unlock()
	if err != nil || len(raw) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
