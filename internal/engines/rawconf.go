package engines

import (
	"strconv"
	"strings"
	"sync"
)

type rawConfDraft struct {
	ip  string
	dns string
	mtu int
}

// RawConfTracker извлекает параметры RAW-конфига (IP, DNS, MTU) из stdout
// клиентов qwdtt-client и mrtt-client. Поддерживает как однострочный протокол
// `KL_RAWCONF|<ip>|<dns>|<mtu>`, так и штатный блок `╔══ RAW Конфиг ══╗` из upstream.
type RawConfTracker struct {
	mu     sync.Mutex
	drafts map[string]*rawConfDraft
}

func NewRawConfTracker() *RawConfTracker {
	return &RawConfTracker{drafts: make(map[string]*rawConfDraft)}
}

// Feed обрабатывает очередную строку вывода инстанса instanceID.
// Возвращает (ip, dns, mtu, true), когда конфиг полностью получен.
func (t *RawConfTracker) Feed(instanceID, line string, defaultMTU int) (ip, dns string, mtu int, ok bool) {
	if defaultMTU <= 0 {
		defaultMTU = 1280
	}
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "KL_RAWCONF|") {
		parts := strings.Split(trimmed, "|")
		if len(parts) < 4 {
			return "", "", 0, false
		}
		ip = stripCIDR(strings.TrimSpace(parts[1]))
		if ip == "" {
			return "", "", 0, false
		}
		dns = strings.TrimSpace(parts[2])
		mtu, _ = strconv.Atoi(strings.TrimSpace(parts[3]))
		if mtu <= 0 {
			mtu = defaultMTU
		}
		return ip, dns, mtu, true
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.drafts == nil {
		t.drafts = make(map[string]*rawConfDraft)
	}

	if strings.Contains(trimmed, "RAW Конфиг") && strings.HasPrefix(trimmed, "╔") {
		t.drafts[instanceID] = &rawConfDraft{}
		return "", "", 0, false
	}

	draft, active := t.drafts[instanceID]
	if !active {
		return "", "", 0, false
	}

	if strings.HasPrefix(trimmed, "╚") {
		delete(t.drafts, instanceID)
		if draft.ip == "" {
			return "", "", 0, false
		}
		if draft.mtu <= 0 {
			draft.mtu = defaultMTU
		}
		return draft.ip, draft.dns, draft.mtu, true
	}

	if strings.HasPrefix(trimmed, "║") {
		inner := strings.TrimSpace(strings.Trim(trimmed, "║"))
		switch {
		case strings.HasPrefix(inner, "IP ="):
			draft.ip = stripCIDR(strings.TrimSpace(strings.TrimPrefix(inner, "IP =")))
		case strings.HasPrefix(inner, "DNS ="):
			draft.dns = strings.TrimSpace(strings.TrimPrefix(inner, "DNS ="))
		case strings.HasPrefix(inner, "MTU ="):
			draft.mtu, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(inner, "MTU =")))
		}
	}
	return "", "", 0, false
}

func stripCIDR(ip string) string {
	if i := strings.IndexByte(ip, '/'); i >= 0 {
		return ip[:i]
	}
	return ip
}
