package netctrl

import (
	"errors"
	"sort"
	"sync"
)

// FirewallManager координирует правила netfilter.d/85-keenloom.sh между независимыми модулями.
// Каждый модуль регистрирует свой набор правил под уникальным ownerID (например "vk-turn", "hub").
type FirewallManager struct {
	mu              sync.Mutex
	hookPath        string
	lockFile        string
	owners          map[string][]ServerFirewallRule
	hubOwners       map[string][]HubFirewallRule
	routingPlan     *RoutingFirewallPlan
	applyFn         func(hookPath, lockFile string, rules []ServerFirewallRule) error
	applyAllFn      func(hookPath, lockFile string, rules []ServerFirewallRule, hubRules []HubFirewallRule) error
	applyCompleteFn func(hookPath, lockFile string, rules []ServerFirewallRule, hubRules []HubFirewallRule, routingPlan *RoutingFirewallPlan) error
}

func NewFirewallManager(hookPath, lockFile string) *FirewallManager {
	if hookPath == "" {
		hookPath = DefaultNetfilterHook
	}
	if lockFile == "" {
		lockFile = DefaultNetfilterLock
	}
	return &FirewallManager{
		hookPath:        hookPath,
		lockFile:        lockFile,
		owners:          make(map[string][]ServerFirewallRule),
		hubOwners:       make(map[string][]HubFirewallRule),
		applyCompleteFn: ApplyNetfilterHookComplete,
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

// SetRoutingPlan устанавливает или очищает правила модуля маршрутизации и пересобирает 85-keenloom.sh.
func (fm *FirewallManager) SetRoutingPlan(plan *RoutingFirewallPlan) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	prev := fm.routingPlan
	if plan == nil {
		fm.routingPlan = nil
	} else {
		cp := *plan
		fm.routingPlan = &cp
	}
	if err := fm.applyLocked(); err != nil {
		fm.routingPlan = prev
		return errors.Join(err, fm.applyLocked())
	}
	return nil
}

// ClearOwner удаляет все правила указанного модуля (вызывается при остановке/удалении компонента).
func (fm *FirewallManager) ClearOwner(ownerID string) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	delete(fm.owners, ownerID)
	delete(fm.hubOwners, ownerID)
	if ownerID == "routing" {
		fm.routingPlan = nil
	}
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

func (fm *FirewallManager) applyLocked() error {
	if fm.applyFn != nil {
		return fm.applyFn(fm.hookPath, fm.lockFile, flattenMap(fm.owners))
	}
	if fm.applyAllFn != nil {
		return fm.applyAllFn(fm.hookPath, fm.lockFile, flattenMap(fm.owners), flattenMap(fm.hubOwners))
	}
	if fm.applyCompleteFn == nil {
		return nil
	}
	return fm.applyCompleteFn(fm.hookPath, fm.lockFile, flattenMap(fm.owners), flattenMap(fm.hubOwners), fm.routingPlan)
}
