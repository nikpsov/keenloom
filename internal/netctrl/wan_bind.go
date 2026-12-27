package netctrl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

const (
	// Диапазон таблиц и приоритетов ip rule для привязки клиентских туннелей к WAN.
	// Следует сразу за keendnscloud (1096) и не пересекается с awg-manager (1095) и политиками NDMS.
	WANBindTableStart = 1097
	WANBindTableEnd   = 1112
	wanRouteProto     = "242" // локальная метка маршрутов привязки Keenloom
)

var validLinuxIfaceRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,15}$`)

// ValidLinuxIface проверяет, что строка является безопасным Linux-именем сетевого интерфейса.
func ValidLinuxIface(name string) bool {
	return validLinuxIfaceRe.MatchString(name)
}

type wanBindSlot struct {
	table               int
	ndmsID              string
	wan                 ndms.WANInfo
	refs                map[string]struct{}
	refreshing, pending bool
}

// WANBindManager поддерживает выделенные таблицы маршрутизации и правила `ip rule oif <iface> lookup <T>`
// для клиентских туннелей (qwdtt/mrtt), привязанных к конкретному WAN/модему.
// Это предотвращает петлю маршрутизации, когда OpkgTunN становится маршрутом по умолчанию в таблице main.
type WANBindManager struct {
	mu             sync.Mutex
	run            func(ctx context.Context, name string, args ...string) error
	output         func(ctx context.Context, name string, args ...string) (string, error)
	ensureRPFilter func(iface string)
	resolveIface   func(sysName, ipAddr string) string
	isLinux        bool

	slots     map[string]*wanBindSlot // sysName -> slot
	instToSys map[string]string       // refID -> sysName
}

// WANBindDeps позволяет подменить системные вызовы в тестах.
type WANBindDeps struct {
	Run            func(ctx context.Context, name string, args ...string) error
	Output         func(ctx context.Context, name string, args ...string) (string, error)
	EnsureRPFilter func(iface string)
	ResolveIface   func(sysName, ipAddr string) string
	ForceLinux     bool
}

func NewWANBindManager(deps WANBindDeps) *WANBindManager {
	run := deps.Run
	if run == nil {
		run = defaultIPRun
	}
	out := deps.Output
	if out == nil {
		out = defaultIPOutput
	}
	rpf := deps.EnsureRPFilter
	if rpf == nil {
		rpf = defaultEnsureRPFilter
	}
	resolve := deps.ResolveIface
	if resolve == nil {
		resolve = defaultResolveLinuxIface
	}
	return &WANBindManager{
		run:            run,
		output:         out,
		ensureRPFilter: rpf,
		resolveIface:   resolve,
		isLinux:        deps.ForceLinux || isLinuxOS(),
		slots:          make(map[string]*wanBindSlot),
		instToSys:      make(map[string]string),
	}
}

// Acquire регистрирует привязку refID (например, ID клиентского инстанса) к WAN-интерфейсу
// и гарантирует наличие таблицы маршрутизации + правила `ip rule oif <sysName> lookup <T>`.
func (m *WANBindManager) Acquire(ctx context.Context, refID string, wan ndms.WANInfo) (string, error) {
	if m == nil {
		return "", nil
	}
	refID = strings.TrimSpace(refID)
	sysName := strings.TrimSpace(wan.SystemName)
	if m.resolveIface != nil {
		if resolved := strings.TrimSpace(m.resolveIface(sysName, wan.Address)); resolved != "" {
			sysName = resolved
		}
	}
	if refID == "" {
		return "", errors.New("wan bind: пустой refID")
	}
	if !ValidLinuxIface(sysName) {
		return "", fmt.Errorf("wan bind: недопустимое имя интерфейса %q", sysName)
	}
	if !wan.Connected {
		return "", fmt.Errorf("подключение %s (%s) сейчас не активно", wan.ID, sysName)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if prevSys, ok := m.instToSys[refID]; ok && prevSys != sysName {
		m.releaseLocked(ctx, refID)
	}

	slot := m.slots[sysName]
	if slot == nil {
		tbl, err := m.allocTableLocked(ctx)
		if err != nil {
			return "", err
		}
		slot = &wanBindSlot{
			table:  tbl,
			ndmsID: wan.ID,
			wan:    wan,
			refs:   make(map[string]struct{}),
		}
		m.slots[sysName] = slot
	} else {
		slot.ndmsID = wan.ID
		slot.wan = wan
	}

	if m.isLinux {
		if err := m.applySlotLocked(ctx, sysName, slot); err != nil {
			if len(slot.refs) == 0 {
				delete(m.slots, sysName)
			}
			return "", err
		}
	}

	slot.refs[refID] = struct{}{}
	m.instToSys[refID] = sysName
	return sysName, nil
}

// Release снимает ссылку refID; когда ссылок на WAN не остаётся, удаляет ip rule и таблицу маршрутизации.
func (m *WANBindManager) Release(ctx context.Context, refID string) {
	if m == nil || strings.TrimSpace(refID) == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releaseLocked(ctx, strings.TrimSpace(refID))
}

func (m *WANBindManager) releaseLocked(ctx context.Context, refID string) {
	sysName, ok := m.instToSys[refID]
	if !ok {
		return
	}
	delete(m.instToSys, refID)
	slot := m.slots[sysName]
	if slot == nil {
		return
	}
	delete(slot.refs, refID)
	if len(slot.refs) > 0 {
		return
	}
	delete(m.slots, sysName)
	if m.isLinux {
		m.removeSlotLocked(ctx, sysName, slot.table)
	}
}

// RefreshEvents объединяет всплески хуков одного WAN. Пока читается RCI,
// оставляем максимум один запрос на повторную сверку.
func (m *WANBindManager) RefreshEvents(ctx context.Context, events []ndms.Event, fetch func(context.Context, string) (ndms.WANInfo, bool, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for sys, slot := range m.slots {
		for _, ev := range events {
			if ev.ID == "" || !strings.EqualFold(ev.ID, slot.ndmsID) || (ev.Type != "ifipchanged" && ev.Type != "iflayerchanged") {
				continue
			}
			if slot.refreshing {
				slot.pending = true
				break
			}
			slot.refreshing = true
			id := slot.ndmsID
			go func() {
				for {
					rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
					m.RefreshByNDMSID(rctx, id, fetch)
					cancel()
					m.mu.Lock()
					again := slot.pending && m.slots[sys] == slot && ctx.Err() == nil
					slot.refreshing, slot.pending = again, false
					m.mu.Unlock()
					if !again {
						return
					}
				}
			}()
			break
		}
	}
}

// RefreshByNDMSID обновляет маршрут в таблице привязки, если у отслеживаемого WAN сменился IP или шлюз
// (вызывается по событиям NDMS ifipchanged / iflayerchanged).
func (m *WANBindManager) RefreshByNDMSID(ctx context.Context, ndmsID string, fetchWAN func(context.Context, string) (ndms.WANInfo, bool, error)) {
	if m == nil || fetchWAN == nil {
		return
	}
	ndmsID = strings.TrimSpace(ndmsID)
	if ndmsID == "" {
		return
	}

	m.mu.Lock()
	var matchedSys string
	var original *wanBindSlot
	for sysName, slot := range m.slots {
		if strings.EqualFold(slot.ndmsID, ndmsID) {
			matchedSys = sysName
			original = slot
			break
		}
	}
	m.mu.Unlock()
	if matchedSys == "" {
		return
	}

	wan, ok, err := fetchWAN(ctx, ndmsID)
	if err != nil || !ok || !wan.Connected {
		return
	}
	resolvedSys := strings.TrimSpace(wan.SystemName)
	if m.resolveIface != nil {
		if r := strings.TrimSpace(m.resolveIface(resolvedSys, wan.Address)); r != "" {
			resolvedSys = r
		}
	}
	if !ValidLinuxIface(resolvedSys) {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	slot := m.slots[matchedSys]
	if slot != original || !strings.EqualFold(slot.ndmsID, ndmsID) || ctx.Err() != nil {
		return
	}
	slot.wan = wan
	if m.isLinux && resolvedSys == matchedSys {
		if err := m.applySlotLocked(ctx, matchedSys, slot); err != nil {
			log.Printf("[wan-bind] refresh %s (%s): %v", ndmsID, matchedSys, err)
		}
	}
}

// Shutdown удаляет все активные правила и таблицы, созданные этим менеджером.
func (m *WANBindManager) Shutdown(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isLinux {
		for sysName, slot := range m.slots {
			m.removeSlotLocked(ctx, sysName, slot.table)
		}
	}
	m.slots = make(map[string]*wanBindSlot)
	m.instToSys = make(map[string]string)
}

// CleanupAll после остановки демона признаёт привязку только по паре
// помеченного маршрута и точного правила для того же интерфейса и таблицы.
func (m *WANBindManager) CleanupAll(ctx context.Context) {
	if m == nil || !m.isLinux {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rules, err := m.output(ctx, "ip", "rule", "show")
	if err != nil {
		return
	}
	routes, err := m.output(ctx, "ip", "route", "show", "table", "all")
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(rules, "\n") {
		f := strings.Fields(line)
		if len(f) != 7 || !ValidLinuxIface(f[4]) {
			continue
		}
		table, err := strconv.Atoi(f[6])
		if err != nil || table < WANBindTableStart || table > WANBindTableEnd || !hasWANRule(line, f[4], table) {
			continue
		}
		for route := range strings.SplitSeq(routes, "\n") {
			r := strings.Fields(route)
			if len(r) > 0 && r[0] == "default" && hasField(r, "table", f[6]) && hasField(r, "dev", f[4]) && hasField(r, "proto", wanRouteProto) {
				m.removeSlotLocked(ctx, f[4], table)
				break
			}
		}
	}
}

// CleanupWANBinds — удобная обёртка для вызова из `keenloom -cleanup`.
func CleanupWANBinds(ctx context.Context) {
	NewWANBindManager(WANBindDeps{}).CleanupAll(ctx)
}

func (m *WANBindManager) allocTableLocked(ctx context.Context) (int, error) {
	used := make(map[int]bool, len(m.slots))
	if m.isLinux {
		rules, err := m.output(ctx, "ip", "rule", "show")
		if err != nil {
			return 0, fmt.Errorf("ip rule show: %w", err)
		}
		routes, err := m.output(ctx, "ip", "route", "show", "table", "all")
		if err != nil {
			return 0, fmt.Errorf("ip route show table all: %w", err)
		}
		for line := range strings.SplitSeq(rules+"\n"+routes, "\n") {
			f := strings.Fields(line)
			for i, word := range f {
				if i == 0 && strings.HasSuffix(word, ":") || i > 0 && (f[i-1] == "lookup" || f[i-1] == "table") {
					if n, err := strconv.Atoi(strings.TrimSuffix(word, ":")); err == nil {
						used[n] = true
					}
				}
			}
		}
	}
	for _, s := range m.slots {
		used[s.table] = true
	}
	for t := WANBindTableStart; t <= WANBindTableEnd; t++ {
		if !used[t] {
			return t, nil
		}
	}
	return 0, fmt.Errorf("wan bind: исчерпан диапазон таблиц маршрутизации (%d..%d)", WANBindTableStart, WANBindTableEnd)
}

func (m *WANBindManager) applySlotLocked(ctx context.Context, sysName string, slot *wanBindSlot) error {
	tStr := strconv.Itoa(slot.table)
	routeArgs := []string{"route", "replace", "default"}
	if gw := strings.TrimSpace(slot.wan.Gateway); gw != "" && net.ParseIP(gw) != nil {
		routeArgs = append(routeArgs, "via", gw)
	}
	routeArgs = append(routeArgs, "dev", sysName)
	if ip := strings.TrimSpace(slot.wan.Address); ip != "" && net.ParseIP(ip) != nil {
		routeArgs = append(routeArgs, "src", ip)
	}
	routeArgs = append(routeArgs, "table", tStr, "proto", wanRouteProto)

	if err := m.run(ctx, "ip", routeArgs...); err != nil {
		return fmt.Errorf("ip %s: %w", strings.Join(routeArgs, " "), err)
	}

	if !m.hasRuleLocked(ctx, sysName, slot.table) {
		if err := m.run(ctx, "ip", "rule", "add", "oif", sysName, "lookup", tStr, "pref", tStr); err != nil {
			return fmt.Errorf("ip rule add oif %s lookup %s: %w", sysName, tStr, err)
		}
	}

	if m.ensureRPFilter != nil {
		m.ensureRPFilter(sysName)
	}
	return nil
}

func (m *WANBindManager) hasRuleLocked(ctx context.Context, sysName string, table int) bool {
	out, err := m.output(ctx, "ip", "rule", "show")
	if err != nil {
		return false
	}
	return hasWANRule(out, sysName, table)
}

func hasWANRule(out, sysName string, table int) bool {
	id := strconv.Itoa(table)
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 7 && f[0] == id+":" && f[1] == "from" && f[2] == "all" && f[3] == "oif" && f[4] == sysName && f[5] == "lookup" && f[6] == id {
			return true
		}
	}
	return false
}

func hasField(fields []string, key, value string) bool {
	for i := 1; i < len(fields); i++ {
		if fields[i-1] == key && fields[i] == value {
			return true
		}
	}
	return false
}

// Diagnostics сверяет только активные привязки. Не удерживаем блокировку при запуске ip.
func (m *WANBindManager) Diagnostics() string {
	if !m.mu.TryLock() {
		return "wan_bind status=busy"
	}
	slots := make(map[int]string, len(m.slots))
	for name, s := range m.slots {
		slots[s.table] = name
	}
	m.mu.Unlock()
	if len(slots) == 0 {
		return "wan_bind active=0"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rules, err := m.output(ctx, "ip", "rule", "show")
	if err != nil {
		return "wan_bind status=unavailable"
	}
	var ruleCount, routeCount, unknown int
	for table, name := range slots {
		if hasWANRule(rules, name, table) {
			ruleCount++
		}
		routes, err := m.output(ctx, "ip", "route", "show", "table", strconv.Itoa(table), "default")
		if err != nil {
			unknown++
			continue
		}
		for line := range strings.SplitSeq(routes, "\n") {
			f := strings.Fields(line)
			if len(f) > 0 && f[0] == "default" && hasField(f, "dev", name) {
				routeCount++
				break
			}
		}
	}
	return fmt.Sprintf("wan_bind active=%d matching_rules=%d matching_defaults=%d unknown_defaults=%d", len(slots), ruleCount, routeCount, unknown)
}

func (m *WANBindManager) removeSlotLocked(ctx context.Context, sysName string, table int) {
	tStr := strconv.Itoa(table)
	if err := m.run(ctx, "ip", "rule", "del", "oif", sysName, "lookup", tStr, "pref", tStr); err != nil {
		log.Printf("[wan-bind] remove rule %d: %v", table, err)
	}
	if err := m.run(ctx, "ip", "route", "del", "default", "dev", sysName, "table", tStr, "proto", wanRouteProto); err != nil {
		log.Printf("[wan-bind] remove default in table %d: %v", table, err)
	}
}
