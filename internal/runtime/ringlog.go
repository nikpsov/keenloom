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

func (l *RingLog) Append(line string) {
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	ts := time.Now().Format("15:04:05")
	formatted := ts + " " + line + "\n"

	l.mu.Lock()
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700)
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString(formatted)
		info, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && info.Size() > l.maxBytes {
			l.trimLocked()
		}
	}
	cb := l.onLine
	l.mu.Unlock()

	if cb != nil {
		cb(ts, line)
	}
}

func (l *RingLog) trimLocked() {
	raw, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	keep := int(l.maxBytes / 2)
	if len(raw) <= keep {
		return
	}
	tail := raw[len(raw)-keep:]
	if idx := strings.IndexByte(string(tail), '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	_ = os.WriteFile(l.path, tail, 0o600)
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
