package ndms

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// История ограничена последними 32 операциями со сбоями. Сырые ответы RCI не сохраняются.
type routeHistory struct {
	mu      sync.Mutex
	entries []routeFailure
}

type routeFailure struct {
	op, iface, cidr, reason string
	count                   uint64
	first, last             time.Time
	recovered               bool
}

func (h *routeHistory) record(op, iface, cidr string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var e routeFailure
	for i, v := range h.entries {
		if v.op == op && v.iface == iface && v.cidr == cidr {
			if err == nil {
				h.entries[i].recovered = true
				return
			}
			e = v
			h.entries = append(h.entries[:i], h.entries[i+1:]...)
			break
		}
	}
	if err == nil {
		return
	}
	now := time.Now().UTC()
	if e.count == 0 {
		e = routeFailure{op: op, iface: iface, cidr: cidr, first: now}
	}
	e.count++
	e.last = now
	e.recovered = false
	e.reason = "request_failed"
	var rci *RCIError
	if errors.As(err, &rci) {
		e.reason = "rci_error"
		if strings.Contains(strings.ToLower(rci.Message), "argument parse error") {
			e.reason = "argument_parse_error"
		}
	}
	if len(h.entries) == 32 {
		h.entries = append(h.entries[:0], h.entries[1:]...)
	}
	h.entries = append(h.entries, e)
}

func (m *OpkgTunManager) RouteFailures() []string {
	h := &m.routeErrors
	h.mu.Lock()
	defer h.mu.Unlock()
	var lines []string
	for i, e := range h.entries {
		lines = append(lines, fmt.Sprintf("route#%d operation=%s count=%d first=%s last=%s reason=%s recovered=%t", i+1, e.op, e.count, e.first.Format(time.RFC3339), e.last.Format(time.RFC3339), e.reason, e.recovered))
	}
	return lines
}
