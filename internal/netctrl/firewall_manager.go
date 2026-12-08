package netctrl

import (
	"sort"
	"sync"
)

// FirewallManager координирует правила netfilter.d/65-keenloom.sh между независимыми модулями.
// Каждый модуль регистрирует свой набор правил под уникальным ownerID (например "vk-turn", "sing-box").
type FirewallManager struct {
	mu       sync.Mutex
	hookPath string
	lockFile string
	owners   map[string][]ServerFirewallRule
	applyFn  func(hookPath, lockFile string, rules []ServerFirewallRule) error
}

func NewFirewallManager(hookPath, lockFile string) *FirewallManager {
	if hookPath == "" {
		hookPath = DefaultNetfilterHook
	}
	if lockFile == "" {
		lockFile = DefaultNetfilterLock
	}
	return &FirewallManager{
		hookPath: hookPath,
		lockFile: lockFile,
		owners:   make(map[string][]ServerFirewallRule),
		applyFn:  ApplyNetfilterHook,
	}
}

// SetRules заменяет правила указанного модуля и пересобирает общий netfilter-хук.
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

// ClearOwner удаляет все правила указанного модуля (вызывается при остановке/удалении компонента).
func (fm *FirewallManager) ClearOwner(ownerID string) error {
	return fm.SetRules(ownerID, nil)
}

// AllRules возвращает детерминированный список всех активных правил всех модулей.
func (fm *FirewallManager) AllRules() []ServerFirewallRule {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return fm.flattenLocked()
}

func (fm *FirewallManager) flattenLocked() []ServerFirewallRule {
	keys := make([]string, 0, len(fm.owners))
	for k := range fm.owners {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var all []ServerFirewallRule
	for _, k := range keys {
		all = append(all, fm.owners[k]...)
	}
	return all
}

func (fm *FirewallManager) applyLocked() error {
	if fm.applyFn == nil {
		return nil
	}
	return fm.applyFn(fm.hookPath, fm.lockFile, fm.flattenLocked())
}
