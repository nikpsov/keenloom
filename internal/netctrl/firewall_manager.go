package netctrl

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// FirewallManager координирует правила netfilter.d/85-keenloom.sh между независимыми модулями.
// Каждый модуль регистрирует свой набор правил под уникальным ownerID (например "vk-turn", "hub").
type FirewallManager struct {
	mu                        sync.Mutex
	lastApply                 string
	firstFailure, lastFailure time.Time
	failures                  uint64
	hookPath                  string
	lockFile                  string
	owners                    map[string][]ServerFirewallRule
	hubOwners                 map[string][]HubFirewallRule
	applyFn                   func(hookPath, lockFile string, rules []ServerFirewallRule) error
	applyAllFn                func(hookPath, lockFile string, rules []ServerFirewallRule, hubRules []HubFirewallRule) error
}

func NewFirewallManager(hookPath, lockFile string) *FirewallManager {
	if hookPath == "" {
		hookPath = DefaultNetfilterHook
	}
	if lockFile == "" {
		lockFile = DefaultNetfilterLock
	}
	return &FirewallManager{
		hookPath:   hookPath,
		lockFile:   lockFile,
		owners:     make(map[string][]ServerFirewallRule),
		hubOwners:  make(map[string][]HubFirewallRule),
		applyAllFn: ApplyNetfilterHookAll,
	}
}

// SetRules заменяет серверные правила указанного модуля и пересобирает общий netfilter-хук.
func (fm *FirewallManager) SetRules(ownerID string, rules []ServerFirewallRule) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	if len(rules) == 0 {
		delete(fm.owners, ownerID)
	} else {
		cp := make([]ServerFirewallRule, len(rules))
		copy(cp, rules)
		fm.owners[ownerID] = cp
	}
	return fm.applyLocked()
}

// SetHubRules заменяет правила Хаба указанного модуля и пересобирает общий netfilter-хук.
func (fm *FirewallManager) SetHubRules(ownerID string, rules []HubFirewallRule) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	if len(rules) == 0 {
		delete(fm.hubOwners, ownerID)
	} else {
		cp := make([]HubFirewallRule, len(rules))
		copy(cp, rules)
		fm.hubOwners[ownerID] = cp
	}
	return fm.applyLocked()
}

// ClearOwner удаляет все правила указанного модуля (вызывается при остановке/удалении компонента).
func (fm *FirewallManager) ClearOwner(ownerID string) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	delete(fm.owners, ownerID)
	delete(fm.hubOwners, ownerID)
	return fm.applyLocked()
}

// AllRules возвращает детерминированный список всех активных серверных правил всех модулей.
func (fm *FirewallManager) AllRules() []ServerFirewallRule {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return flattenMap(fm.owners)
}

// AllHubRules возвращает детерминированный список всех активных правил Хаба.
func (fm *FirewallManager) AllHubRules() []HubFirewallRule {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return flattenMap(fm.hubOwners)
}

func flattenMap[T any](m map[string][]T) []T {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var all []T
	for _, k := range keys {
		all = append(all, m[k]...)
	}
	return all
}

func (fm *FirewallManager) Diagnostics() string {
	if !fm.mu.TryLock() {
		return "firewall last_apply=busy"
	}
	defer fm.mu.Unlock()
	if fm.lastApply == "" {
		return "firewall last_apply=unknown"
	}
	if fm.failures == 0 {
		return "firewall last_apply=" + fm.lastApply
	}
	return fmt.Sprintf("firewall last_apply=%s count=%d first=%s last=%s recovered=%t", fm.lastApply, fm.failures, fm.firstFailure.Format(time.RFC3339), fm.lastFailure.Format(time.RFC3339), fm.lastApply == "ok")
}

func (fm *FirewallManager) applyLocked() (err error) {
	defer func() {
		if err == nil {
			fm.lastApply = "ok"
			return
		}
		fm.lastApply = "failed"
		fm.failures++
		fm.lastFailure = time.Now().UTC()
		if fm.failures == 1 {
			fm.firstFailure = fm.lastFailure
		}
	}()
	if fm.applyFn != nil {
		return fm.applyFn(fm.hookPath, fm.lockFile, flattenMap(fm.owners))
	}
	if fm.applyAllFn == nil {
		return nil
	}
	return fm.applyAllFn(fm.hookPath, fm.lockFile, flattenMap(fm.owners), flattenMap(fm.hubOwners))
}
