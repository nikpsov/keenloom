package routing

import (
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/nikpsov/keenloom/internal/netctrl"
)

type CompileInput struct {
	Config     Config
	Snapshot   RouterSnapshot
	ActiveCore string // CoreFull | CoreLite
	RunDir     string // /var/run/keenloom/routing
	ListCache  *ListCache
	DNSPort    int
	TProxyPort int
	RedirBase  int
	RedirCount int
	ClashPort  int
	MixedPort  int
}

type CompiledPlan struct {
	UpdateTag     string
	Targets       map[string]string
	SingBoxConfig map[string]any
	RuleSetFiles  map[string][]byte // имя файла в RunDir/rulesets -> содержимое JSON
	Firewall      netctrl.RoutingFirewallPlan
	Warnings      []string
}

// Compile — чистая детерминированная функция компиляции пользовательских правил маршрутизации
// в конфиг sing-box-lx + динамические rule_set в tmpfs + план фаервола с Kernel Bypass Promotion.
func Compile(in CompileInput) (CompiledPlan, error) {
	cfg := cloneConfig(in.Config)
	normalizeConfig(&cfg)

	dnsPort := in.DNSPort
	if dnsPort <= 0 {
		dnsPort = DefaultDNSPort
	}
	tproxyPort := in.TProxyPort
	if tproxyPort <= 0 {
		tproxyPort = DefaultTProxyPort
	}
	redirBase := in.RedirBase
	if redirBase <= 0 {
		redirBase = DefaultRedirBase
	}
	redirCount := in.RedirCount
	if redirCount <= 0 {
		redirCount = DefaultRedirCount
	}
	clashPort := in.ClashPort
	if clashPort <= 0 {
		clashPort = DefaultClashPort
	}
	mixedPort := in.MixedPort
	if mixedPort <= 0 {
		mixedPort = DefaultMixedPort
	}
	runDir := in.RunDir
	if runDir == "" {
		runDir = "/var/run/keenloom/routing"
	}
	rsDir := filepath.Join(runDir, "rulesets")

	plan := CompiledPlan{
		RuleSetFiles: make(map[string][]byte),
	}

	// Индексы устройств, политик, сегментов и интерфейсов
	devByMAC := make(map[string]DeviceInfo, len(in.Snapshot.Devices))
	devsByPolicy := make(map[string][]DeviceInfo)
	for _, d := range in.Snapshot.Devices {
		devByMAC[d.MAC] = d
		if d.PolicyID != "" {
			devsByPolicy[d.PolicyID] = append(devsByPolicy[d.PolicyID], d)
		}
	}
	polByID := make(map[string]PolicyInfo, len(in.Snapshot.Policies))
	for _, p := range in.Snapshot.Policies {
		polByID[p.ID] = p
	}
	segByID := make(map[string]SegmentInfo, len(in.Snapshot.Segments))
	for _, s := range in.Snapshot.Segments {
		segByID[s.ID] = s
	}
	ifaceByID := make(map[string]InterfaceTarget, len(in.Snapshot.Interfaces))
	for _, it := range in.Snapshot.Interfaces {
		ifaceByID[it.ID] = it
	}

	// 1. Активные LAN-интерфейсы для перехвата
	lanIfaces := make([]string, 0, len(cfg.Settings.Segments)+len(in.Snapshot.ServerTuns))
	seenLAN := map[string]bool{}
	for _, segID := range cfg.Settings.Segments {
		kif := "br0"
		if s, ok := segByID[segID]; ok && s.KernelIface != "" {
			kif = s.KernelIface
		} else if strings.HasPrefix(segID, "Bridge") {
			kif = "br" + strings.TrimPrefix(segID, "Bridge")
		}
		if !seenLAN[kif] {
			seenLAN[kif] = true
			lanIfaces = append(lanIfaces, kif)
		}
	}
	if cfg.Settings.IncludeServerTunnels {
		for _, tun := range in.Snapshot.ServerTuns {
			if !seenLAN[tun] {
				seenLAN[tun] = true
				lanIfaces = append(lanIfaces, tun)
			}
		}
	}

	// 2. Сборка DNS-серверов (router-dns, bootstrap-dns, fakeip + per-L3-exit DNS)
	routerDNS := buildUpstreamDNSServer("router-dns", cfg.Settings)
	bootstrapDNS := map[string]any{
		"tag":         "bootstrap-dns",
		"type":        "udp",
		"server":      "127.0.0.1",
		"server_port": 53,
	}
	fakeipDNS := map[string]any{
		"tag":         "fakeip",
		"type":        "fakeip",
		"inet4_range": cfg.Settings.FakeIPRange,
	}
	dnsServers := []any{routerDNS, bootstrapDNS, fakeipDNS}
	addedDNS := map[string]bool{"router-dns": true, "bootstrap-dns": true, "fakeip": true}

	// 3. Сборка outbounds и endpoints (sing-box-lx)
	outbounds := []any{
		map[string]any{"type": "direct", "tag": "direct"},
	}
	var endpoints []any
	targetToTag := map[string]string{
		TargetDirect: "direct",
		TargetBlock:  "block",
	}
	excludeServerIPs := map[string]bool{}
	var exitRoutes []netctrl.RoutingExitRoute
	nextExitSlot := 0

	addServerIP := func(host string) {
		if ip := net.ParseIP(strings.TrimSpace(host)).To4(); ip != nil && !ip.IsPrivate() && !ip.IsLoopback() {
			excludeServerIPs[ip.String()] = true
		}
	}
	addL3DNS := func(exitTag string) string {
		dnsTag := "dns-" + exitTag
		if !addedDNS[dnsTag] {
			addedDNS[dnsTag] = true
			dnsServers = append(dnsServers, map[string]any{
				"tag":         dnsTag,
				"type":        "udp",
				"server":      "1.1.1.1",
				"server_port": 53,
				"detour":      exitTag,
			})
		}
		return dnsTag
	}

	// Выходы Keenloom (exitreg) и интерфейсы роутера (direct + bind_interface + routing_mark + свой domain_resolver)
	ensureInterfaceOutbound := func(targetID string) (string, bool) {
		if tag, ok := targetToTag[targetID]; ok {
			return tag, true
		}
		it, ok := ifaceByID[targetID]
		if !ok || !it.Available || it.KernelIface == "" || ExitPrioBase+nextExitSlot >= 100 {
			return "", false
		}
		tag := "iface-" + sanitizeTag(it.KernelIface)
		mark := uint32(ExitMarkBase + (nextExitSlot << 16))
		table := ExitTableBase + nextExitSlot
		prio := ExitPrioBase + nextExitSlot
		nextExitSlot++

		exitRoutes = append(exitRoutes, netctrl.RoutingExitRoute{
			KernelIface: it.KernelIface,
			Mark:        mark,
			Mask:        ExitMarkMask,
			Table:       table,
			Priority:    prio,
		})
		dnsTag := addL3DNS(tag)
		outbounds = append(outbounds, map[string]any{
			"type":            "direct",
			"tag":             tag,
			"bind_interface":  it.KernelIface,
			"routing_mark":    mark,
			"domain_resolver": dnsTag,
		})
		targetToTag[targetID] = tag
		return tag, true
	}

	// Одиночные подключения
	hasWG := false
	for _, c := range cfg.Connections {
		if c.Outbound == nil {
			continue
		}
		tag := "conn-" + sanitizeTag(c.ID)
		ob := cloneMap(c.Outbound)
		ob["tag"] = tag
		typ, _ := ob["type"].(string)

		if in.ActiveCore == CoreLite && isQUICProtocol(typ) {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("Подключение «%s» (%s) требует стандартного ядра sing-box (в lite вырезан QUIC).", c.Name, typ))
			targetToTag["conn:"+c.ID] = TargetBlock
			continue
		}
		if c.Server != "" {
			addServerIP(c.Server)
		}
		if c.Detour != "" {
			if dt, ok := ensureInterfaceOutbound(c.Detour); ok {
				ob["detour"] = dt
			} else if dt, ok := targetToTag[c.Detour]; ok && dt != "direct" && dt != "block" {
				ob["detour"] = dt
			} else {
				targetToTag["conn:"+c.ID] = TargetBlock
				continue
			}
		}

		if typ == "wireguard" {
			hasWG = true
			dnsTag := addL3DNS(tag)
			ob["domain_resolver"] = dnsTag
			endpoints = append(endpoints, ob)
		} else {
			if c.Server != "" && net.ParseIP(c.Server) == nil {
				ob["domain_resolver"] = "bootstrap-dns"
			}
			outbounds = append(outbounds, ob)
		}
		targetToTag["conn:"+c.ID] = tag
	}

	// Прямой выход никогда не участвует в сравнении задержки с VPN.
	appendPool := func(tag, mode, active string, members []string, fallback bool) {
		if slices.Contains(members, TargetDirect) {
			fallback = true
			members = slices.DeleteFunc(members, func(t string) bool { return t == TargetDirect })
		}
		if len(members) == 0 {
			members = []string{TargetDirect}
			fallback = false
		}
		inner := tag
		if fallback && mode != "failover" {
			inner = tag + "-vpn"
		}
		pool := map[string]any{"type": "selector", "tag": inner, "outbounds": members, "interrupt_exist_connections": true}
		switch mode {
		case "urltest", "failover":
			pool["type"] = "urltest"
			pool["url"] = "https://www.gstatic.com/generate_204"
			pool["interval"] = "3m"
			if mode == "failover" {
				pool["mode"] = "failover"
				pool["interval"] = "1m"
				if fallback {
					pool["outbounds"] = append(members, TargetDirect)
				}
			} else {
				pool["interrupt_exist_connections"] = false
			}
		default:
			if slices.Contains(members, active) {
				pool["default"] = active
			}
		}
		outbounds = append(outbounds, pool)
		if inner != tag {
			outbounds = append(outbounds, map[string]any{"type": "urltest", "mode": "failover", "url": "https://www.gstatic.com/generate_204", "interval": "1m", "tag": tag, "outbounds": []string{inner, TargetDirect}, "interrupt_exist_connections": true})
		}
	}
	// Подписки
	for _, sub := range cfg.Subscriptions {
		subTag := "sub-" + sanitizeTag(sub.ID)
		var memberTags []string
		activeTag := ""

		for _, srv := range sub.Servers {
			if srv.Excluded || srv.Outbound == nil {
				continue
			}
			srvTag := subTag + "-" + sanitizeTag(srv.ID)
			ob := cloneMap(srv.Outbound)
			ob["tag"] = srvTag
			typ, _ := ob["type"].(string)

			if in.ActiveCore == CoreLite && isQUICProtocol(typ) {
				// В lite-ядре пропускаем несовместимые QUIC-узлы, чтобы не падал запуск ядра
				continue
			}
			if srv.Server != "" {
				addServerIP(srv.Server)
				if net.ParseIP(srv.Server) == nil {
					ob["domain_resolver"] = "bootstrap-dns"
				}
			}
			if typ == "wireguard" {
				hasWG = true
				dnsTag := addL3DNS(srvTag)
				ob["domain_resolver"] = dnsTag
				endpoints = append(endpoints, ob)
			} else {
				outbounds = append(outbounds, ob)
			}
			memberTags = append(memberTags, srvTag)
			if srv.ID == sub.ActiveServerID {
				activeTag = srvTag
			}
		}

		if len(memberTags) == 0 {
			if sub.FallbackDirect {
				targetToTag["sub:"+sub.ID] = "direct"
			} else {
				// Fail-closed: нет живых серверов в подписке -> не сливаем в WAN
				targetToTag["sub:"+sub.ID] = "block"
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Подписка «%s» не содержит доступных серверов (трафик правил заблокирован до обновления).", sub.Name))
			}
			continue
		}
		appendPool(subTag, sub.Mode, activeTag, memberTags, sub.FallbackDirect)
		targetToTag["sub:"+sub.ID] = subTag
	}

	// Пользовательские группы резервирования и цепочки Multi-hop
	for _, g := range cfg.Groups {
		gTag := "grp-" + sanitizeTag(g.ID)
		var members []string
		for _, mRef := range g.Members {
			if mRef == TargetDirect {
				members = append(members, "direct")
				continue
			}
			if strings.HasPrefix(mRef, "exit:") || strings.HasPrefix(mRef, "iface:") {
				if t, ok := ensureInterfaceOutbound(mRef); ok {
					members = append(members, t)
				}
				continue
			}
			if t, ok := targetToTag[mRef]; ok && t != "block" {
				members = append(members, t)
			}
		}
		if len(members) == 0 || (g.Mode == "chain" && (len(members) < 2 || len(members) != len(g.Members))) {
			targetToTag["group:"+g.ID] = TargetBlock
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("Группа «%s» недоступна. Трафик заблокирован.", g.Name))
			continue
		}
		if g.Mode == "chain" && len(members) >= 2 {
			// sing-box-lx chain (with_lx_chain)
			outbounds = append(outbounds, map[string]any{
				"type":      "chain",
				"tag":       gTag,
				"outbounds": members,
			})
		} else {
			appendPool(gTag, g.Mode, targetToTag[g.ActiveMember], members, g.FallbackDirect)
		}
		targetToTag["group:"+g.ID] = gTag
	}

	// 4. Компиляция единого упорядоченного списка правил (сверху вниз = приоритет!)
	// + Kernel Bypass Promotion для максимальной скорости прямого трафика.
	var ruleSets []any
	addedRS := map[string]bool{}

	var dnsRules []any
	var routeRules []any
	var updateTag string
	probeTags := map[string]bool{}

	// Защитные правила DNS: блокируем Firefox DoH canary (use-application-dns.net)
	dnsRules = append(dnsRules, map[string]any{
		"domain_suffix": []string{"use-application-dns.net"},
		"action":        "reject",
	})

	// Стартовые правила route: hijack DNS, защита от петель (ВЫШЕ ip_is_private!), приватные IP напрямую
	redirPorts := make([]int, 0, redirCount+2)
	redirPorts = append(redirPorts, dnsPort, tproxyPort)
	captureInbounds := make([]string, 0, redirCount+1)
	captureInbounds = append(captureInbounds, "tproxy-in")
	for i := 0; i < redirCount; i++ {
		redirPorts = append(redirPorts, redirBase+i)
		captureInbounds = append(captureInbounds, fmt.Sprintf("redir-in-%d", i))
	}
	routeRules = append(routeRules,
		map[string]any{"inbound": []string{"dns-in"}, "action": "hijack-dns"},
		map[string]any{"inbound": captureInbounds, "port": redirPorts, "action": "reject"},
		map[string]any{"ip_is_private": true, "outbound": "direct"},
		map[string]any{"action": "sniff"},
	)

	// Множества для плана фаервола
	bypassSrcMACs := map[string]bool{}
	bypassSrcIPs := map[string]bool{}
	bypassPolicyMarks := map[uint32]bool{}
	bypassDstCIDRs := map[string]bool{}
	routeDstCIDRs := map[string]bool{}
	fullSrcMACs := map[string]bool{}
	fullSrcIPs := map[string]bool{}
	fullPolicyMarks := map[uint32]bool{}
	fullAll := false
	fullIfaces := map[string]bool{}
	seenAnyNonDirectCapture := false
	seenFullVPNRule := false

	// Сначала проверяем, есть ли вообще ниже правило «Весь трафик → VPN/block»
	for _, r := range cfg.Rules {
		if r.Enabled && r.Match.Kind == "all" && r.Target != TargetDirect {
			seenFullVPNRule = true
			break
		}
	}

	addInlineRuleSet := func(tag string, rule map[string]any) {
		if addedRS[tag] {
			return
		}
		addedRS[tag] = true
		fname := tag + ".json"
		doc := map[string]any{
			"version": 2,
			"rules":   []any{rule},
		}
		raw, _ := json.Marshal(doc)
		plan.RuleSetFiles[fname] = raw
		ruleSets = append(ruleSets, map[string]any{
			"tag":    tag,
			"type":   "local",
			"format": "source",
			"path":   filepath.Join(rsDir, fname),
		})
	}

	addLocalSRS := func(tag, path string) {
		if addedRS[tag] {
			return
		}
		addedRS[tag] = true
		ruleSets = append(ruleSets, map[string]any{
			"tag":    tag,
			"type":   "local",
			"format": "binary",
			"path":   path,
		})
	}

	for idx, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}

		// Определяем целевой outbound
		outTag := ""
		isDirect := r.Target == TargetDirect
		isBlock := r.Target == TargetBlock
		if !isDirect && !isBlock {
			if strings.HasPrefix(r.Target, "exit:") || strings.HasPrefix(r.Target, "iface:") {
				if t, ok := ensureInterfaceOutbound(r.Target); ok {
					outTag = t
				} else {
					plan.Warnings = append(plan.Warnings, fmt.Sprintf("Правило «%s»: выход %s недоступен, трафик заблокирован.", r.Name, r.Target))
					isBlock = true
				}
			} else if t, ok := targetToTag[r.Target]; ok {
				outTag = t
				if outTag == "block" {
					isBlock = true
				} else if outTag == "direct" {
					isDirect = true
				}
			} else {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("Правило «%s»: подключение %s недоступно, трафик заблокирован.", r.Name, r.Target))
				isBlock = true
			}
		}

		if !isBlock && !isDirect {
			if updateTag == "" {
				updateTag = outTag
			}
			probeTags[outTag] = true
		}
		// Разбираем Scope (Для кого) -> source_ip_cidr (через watched rule_set для горячего обновления без рестарта!)
		scopeRSTag := ""
		var scopeIPs []string
		switch r.Scope.Kind {
		case "devices":
			for _, mac := range r.Scope.DeviceMACs {
				m := normalizeMAC(mac)
				if d, ok := devByMAC[m]; ok && d.IP != "" {
					scopeIPs = append(scopeIPs, d.IP+"/32")
				}
			}
		case "policies":
			for _, pid := range r.Scope.PolicyIDs {
				for _, d := range devsByPolicy[pid] {
					if d.IP != "" {
						scopeIPs = append(scopeIPs, d.IP+"/32")
					}
				}
			}
		case "segments":
			for _, sid := range r.Scope.Segments {
				if s, ok := segByID[sid]; ok && s.CIDR != "" {
					scopeIPs = append(scopeIPs, s.CIDR)
				}
			}
		}
		if r.Scope.Kind != "all" {
			sort.Strings(scopeIPs)
			scopeRSTag = fmt.Sprintf("scope-%02d-%s", idx, sanitizeTag(r.ID))
			if len(scopeIPs) > 0 {
				addInlineRuleSet(scopeRSTag, map[string]any{"source_ip_cidr": scopeIPs})
			} else {
				// Пустой список устройств сейчас (оффлайн) — правило существует, но не матчится,
				// пока устройство не появится в ARP/hotspot (fswatch подхватит без перезапуска).
				addInlineRuleSet(scopeRSTag, map[string]any{"source_ip_cidr": []string{"240.0.0.1/32"}})
			}
		}

		// KERNEL BYPASS PROMOTION #1:
		// Если в самом верху (до любых перехватывающих правил) стоит «Устройство/Политика · Весь трафик → Напрямую»,
		// выносим его прямо в iptables RETURN (0% прохождения через sing-box, полный HWNAT!).
		if isDirect && r.Match.Kind == "all" && !seenAnyNonDirectCapture {
			switch r.Scope.Kind {
			case "devices":
				for _, m := range r.Scope.DeviceMACs {
					nm := normalizeMAC(m)
					bypassSrcMACs[nm] = true
					if d, ok := devByMAC[nm]; ok && d.IP != "" {
						bypassSrcIPs[d.IP] = true
					}
				}
			case "policies":
				for _, pid := range r.Scope.PolicyIDs {
					if p, ok := polByID[pid]; ok && p.Mark != 0 {
						bypassPolicyMarks[p.Mark] = true
					}
					for _, d := range devsByPolicy[pid] {
						if d.IP != "" {
							bypassSrcIPs[d.IP] = true
						}
					}
				}
			}
		}

		// Собираем доменные и IP rule-sets для правила
		var domRSTags []string
		var ipRSTags []string
		var ruleCIDRs []string

		if r.Match.Kind == "list" {
			// 1) Пресеты
			var fallbackDoms []string
			for _, pid := range r.Match.Presets {
				preset, ok := PresetByID(pid)
				if !ok {
					continue
				}
				if in.ListCache != nil && preset.DomainSRSURL != "" {
					p := in.ListCache.PresetDomainSRSPath(preset.ID)
					if in.ListCache.HasFile(p) {
						t := "preset-dom-" + preset.ID
						addLocalSRS(t, p)
						domRSTags = append(domRSTags, t)
					} else {
						fallbackDoms = append(fallbackDoms, preset.FallbackDomains...)
					}
				} else {
					fallbackDoms = append(fallbackDoms, preset.FallbackDomains...)
				}
				if in.ListCache != nil && preset.IPSRSURL != "" {
					p := in.ListCache.PresetIPSRSPath(preset.ID)
					if in.ListCache.HasFile(p) {
						t := "preset-ip-" + preset.ID
						addLocalSRS(t, p)
						ipRSTags = append(ipRSTags, t)
					}
				}
				ruleCIDRs = append(ruleCIDRs, preset.FallbackCIDRs...)
			}

			// 2) Пользовательские записи (смешанные домены + IP) + fallback пресетов
			combinedEntries := make([]string, 0, len(r.Match.Entries)+len(fallbackDoms))
			combinedEntries = append(combinedEntries, r.Match.Entries...)
			combinedEntries = append(combinedEntries, fallbackDoms...)

			// 3) Кэшированные теги из geosite.dat / geoip.dat (потоково нарезанные)
			for _, gt := range r.Match.GeoTags {
				if in.ListCache == nil || strings.TrimSpace(gt.Tag) == "" {
					continue
				}
				tagName := strings.ToLower(strings.TrimSpace(gt.Tag))
				if gt.Kind == "geoip" {
					if ext, ok := in.ListCache.LoadGeoIPTag(tagName); ok && len(ext.CIDRs) > 0 {
						ruleCIDRs = append(ruleCIDRs, ext.CIDRs...)
					} else {
						plan.Warnings = append(plan.Warnings, fmt.Sprintf("Тег geoip:%s ещё не загружен — нажмите «Обновить базы Geo».", tagName))
					}
				} else {
					if ext, ok := in.ListCache.LoadGeoSiteTag(tagName); ok && (len(ext.Domains)+len(ext.DomainSuffixes)+len(ext.DomainKeywords) > 0) {
						gRule := map[string]any{}
						if len(ext.Domains) > 0 {
							gRule["domain"] = ext.Domains
						}
						if len(ext.DomainSuffixes) > 0 {
							gRule["domain_suffix"] = ext.DomainSuffixes
						}
						if len(ext.DomainKeywords) > 0 {
							gRule["domain_keyword"] = ext.DomainKeywords
						}
						t := "geosite-" + sanitizeTag(tagName)
						addInlineRuleSet(t, gRule)
						domRSTags = append(domRSTags, t)
					} else {
						plan.Warnings = append(plan.Warnings, fmt.Sprintf("Тег geosite:%s ещё не загружен — нажмите «Обновить базы Geo».", tagName))
					}
				}
			}

			// 4) Кэшированные текстовые / .srs удалённые списки
			for _, rl := range r.Match.RemoteLists {
				if in.ListCache == nil || strings.TrimSpace(rl.URL) == "" {
					continue
				}
				p := in.ListCache.RemoteListPath(rl.URL)
				if !in.ListCache.HasFile(p) {
					continue
				}
				if strings.HasSuffix(p, ".srs") {
					t := "remote-" + sanitizeTag(filepath.Base(p))
					addLocalSRS(t, p)
					domRSTags = append(domRSTags, t)
				}
			}

			parsed := SplitEntries(combinedEntries)
			if parsed.HasDomains() {
				dRule := map[string]any{}
				if len(parsed.Domains) > 0 {
					dRule["domain"] = parsed.Domains
				}
				if len(parsed.DomainSuffixes) > 0 {
					dRule["domain_suffix"] = parsed.DomainSuffixes
				}
				if len(parsed.DomainKeywords) > 0 {
					dRule["domain_keyword"] = parsed.DomainKeywords
				}
				t := fmt.Sprintf("rule-dom-%02d-%s", idx, sanitizeTag(r.ID))
				addInlineRuleSet(t, dRule)
				domRSTags = append(domRSTags, t)
			}
			if parsed.HasCIDRs() {
				ruleCIDRs = append(ruleCIDRs, parsed.CIDRs...)
			}
			if len(ruleCIDRs) > 0 {
				t := fmt.Sprintf("rule-ip-%02d-%s", idx, sanitizeTag(r.ID))
				addInlineRuleSet(t, map[string]any{"ip_cidr": uniqueSorted(ruleCIDRs)})
				ipRSTags = append(ipRSTags, t)
			}

			if len(domRSTags) == 0 && len(ipRSTags) == 0 {
				continue
			}
		}

		// KERNEL BYPASS PROMOTION #2:
		// CIDR-исключения «Напрямую» выше «Весь трафик → VPN» уходят в KL_BYPASS_NET (0% через sing-box!)
		if isDirect && !seenAnyNonDirectCapture && seenFullVPNRule && r.Scope.Kind == "all" && len(ruleCIDRs) > 0 {
			for _, c := range ruleCIDRs {
				bypassDstCIDRs[c] = true
			}
		}
		// CIDR маршрутизируемых правил уходят в KL_ROUTE_NET для перехвата в PREROUTING
		if !isDirect && len(ruleCIDRs) > 0 {
			for _, c := range ruleCIDRs {
				routeDstCIDRs[c] = true
			}
		}
		// Устройства/политики/все с правилом «Весь трафик → VPN/block»
		if !isDirect && r.Match.Kind == "all" {
			seenAnyNonDirectCapture = true
			switch r.Scope.Kind {
			case "all":
				fullAll = true
			case "devices":
				for _, m := range r.Scope.DeviceMACs {
					nm := normalizeMAC(m)
					fullSrcMACs[nm] = true
					if d, ok := devByMAC[nm]; ok && d.IP != "" {
						fullSrcIPs[d.IP] = true
					}
				}
			case "policies":
				for _, pid := range r.Scope.PolicyIDs {
					if p, ok := polByID[pid]; ok && p.Mark != 0 {
						fullPolicyMarks[p.Mark] = true
					}
					for _, d := range devsByPolicy[pid] {
						if d.IP != "" {
							fullSrcIPs[d.IP] = true
						}
					}
				}
			case "segments":
				for _, id := range r.Scope.Segments {
					if seg, ok := segByID[id]; ok && seg.CIDR != "" && seenLAN[seg.KernelIface] {
						fullIfaces[seg.KernelIface] = true
					}
				}
			}
		} else if !isDirect {
			seenAnyNonDirectCapture = true
		}

		// --- Генерация DNS-правил (строго по схеме sing-box 1.14) ---
		// Важно:
		// 1) У LogicalDNSRule нет верхнеуровневого поля query_type — оно должно лежать внутри sub-rules.
		// 2) Каждое правило обязано иметь хотя бы одно условие (иначе sing-box check вернёт "missing conditions").
		// 3) fakeip-сервер принимает только A/AAAA, поэтому всегда ограничиваем его query_type: ["A"].
		makeDNSRule := func(queryTypes []string, actionFields map[string]any) map[string]any {
			if scopeRSTag != "" && len(domRSTags) > 0 {
				sub := []any{
					map[string]any{"rule_set": []string{scopeRSTag}},
					map[string]any{"rule_set": domRSTags},
				}
				if len(queryTypes) > 0 {
					sub = append(sub, map[string]any{"query_type": queryTypes})
				}
				m := map[string]any{
					"type":  "logical",
					"mode":  "and",
					"rules": sub,
				}
				for k, v := range actionFields {
					m[k] = v
				}
				return m
			}
			m := map[string]any{}
			hasCond := false
			if scopeRSTag != "" {
				m["rule_set"] = []string{scopeRSTag}
				hasCond = true
			} else if len(domRSTags) > 0 {
				m["rule_set"] = domRSTags
				hasCond = true
			}
			if len(queryTypes) > 0 {
				m["query_type"] = queryTypes
				hasCond = true
			}
			if !hasCond {
				// Глобальное правило «Все устройства · Весь трафик»: привязываем к dns-in,
				// чтобы условие было валидным в sing-box и не затрагивало внутренние резолвы ядра.
				m["inbound"] = []string{"dns-in"}
			}
			for k, v := range actionFields {
				m[k] = v
			}
			return m
		}

		if r.Match.Kind == "all" || len(domRSTags) > 0 {
			switch {
			case isDirect:
				// Домены «Напрямую» идут на router-dns (реальный IP -> 0% через sing-box!)
				dnsRules = append(dnsRules, makeDNSRule(nil, map[string]any{
					"server": "router-dns",
				}))
			case isBlock:
				dnsRules = append(dnsRules, makeDNSRule(nil, map[string]any{
					"action": "reject",
				}))
			default:
				// 1) Подавляем HTTPS RR (ECH / ipv4hint) для маршрутизируемых доменов
				dnsRules = append(dnsRules, makeDNSRule([]string{"HTTPS"}, map[string]any{
					"action": "reject",
				}))

				// 2) IPv4-first: DropAAAA (пустой ответ AAAA для предотвращения утечки IPv6)
				if cfg.Settings.DropAAAAEnabled() {
					dnsRules = append(dnsRules, makeDNSRule([]string{"AAAA"}, map[string]any{
						"action": "predefined",
						"rcode":  "NOERROR",
					}))
				}

				// 3) Выдаём FakeIP с коротким TTL 60s только для A-запросов (TXT/SRV/MX идут в router-dns)
				dnsRules = append(dnsRules, makeDNSRule([]string{"A"}, map[string]any{
					"server":      "fakeip",
					"rewrite_ttl": 60,
				}))
			}
		}

		// --- Генерация Route-правил ---
		allMatchRS := append(append([]string(nil), domRSTags...), ipRSTags...)
		rr := map[string]any{}
		if scopeRSTag != "" && len(allMatchRS) > 0 {
			rr["type"] = "logical"
			rr["mode"] = "and"
			rr["rules"] = []any{
				map[string]any{"rule_set": []string{scopeRSTag}},
				map[string]any{"rule_set": allMatchRS},
			}
		} else if scopeRSTag != "" {
			rr["rule_set"] = []string{scopeRSTag}
		} else if len(allMatchRS) > 0 {
			rr["rule_set"] = allMatchRS
		} else {
			// Глобальное правило «Все устройства · Весь трафик»: обязательное условие для sing-box 1.14
			rr["inbound"] = captureInbounds
		}

		if isBlock {
			rr["action"] = "reject"
		} else if isDirect {
			rr["outbound"] = "direct"
		} else {
			rr["outbound"] = outTag
		}
		routeRules = append(routeRules, rr)
	}

	// 5. Inbounds (DNS + пул TCP REDIRECT + UDP TPROXY + локальный mixed для обновлений/списков)
	inbounds := []any{
		map[string]any{
			"type":        "direct",
			"tag":         "dns-in",
			"listen":      "0.0.0.0",
			"listen_port": dnsPort,
		},
		map[string]any{
			"type":        "tproxy",
			"tag":         "tproxy-in",
			"listen":      "0.0.0.0",
			"listen_port": tproxyPort,
			"network":     "udp",
		},
		map[string]any{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      "127.0.0.1",
			"listen_port": mixedPort,
		},
	}
	for i := 0; i < redirCount; i++ {
		inbounds = append(inbounds, map[string]any{
			"type":        "redirect",
			"tag":         fmt.Sprintf("redir-in-%d", i),
			"listen":      "0.0.0.0",
			"listen_port": redirBase + i,
		})
	}

	// Служебные запросы не должны попадать в конечный direct.
	updateRule := map[string]any{"inbound": []string{"mixed-in"}, "action": "reject"}
	if updateTag != "" {
		delete(updateRule, "action")
		updateRule["outbound"] = updateTag
	}
	service := []any{updateRule}
	var users []map[string]string
	for _, tag := range mapKeysSorted(probeTags) {
		users = append(users, map[string]string{"username": tag, "password": "probe"})
		service = append(service, map[string]any{"inbound": []string{"probe-in"}, "auth_user": []string{tag}, "outbound": tag})
	}
	if len(users) > 0 {
		inbounds = append(inbounds, map[string]any{"type": "mixed", "tag": "probe-in", "listen": "127.0.0.1", "listen_port": DefaultProbePort, "users": users})
		service = append(service, map[string]any{"inbound": []string{"probe-in"}, "action": "reject"})
	}
	routeRules = append(service, routeRules...)
	plan.UpdateTag = updateTag
	plan.Targets = targetToTag
	sbCfg := map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers":  dnsServers,
			"rules":    dnsRules,
			"final":    "router-dns",
			"strategy": "ipv4_only",
		},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route": map[string]any{
			"rules":    routeRules,
			"rule_set": ruleSets,
			"final":    "direct",
			"default_domain_resolver": map[string]any{
				"server": "bootstrap-dns",
			},
		},
		"experimental": map[string]any{
			"cache_file": map[string]any{
				"enabled":      true,
				"path":         filepath.Join(runDir, "cache.db"),
				"store_fakeip": true,
			},
			"clash_api": map[string]any{
				"external_controller": fmt.Sprintf("127.0.0.1:%d", clashPort),
			},
		},
	}
	if len(endpoints) > 0 {
		sbCfg["endpoints"] = endpoints
	}
	if hasWG {
		// В sing-box-lx блок lx — корневой ключ конфига (снижает буфер WG с 8 до 2 МиБ на роутере).
		sbCfg["lx"] = map[string]any{
			"wg": map[string]any{
				"buffers": map[string]any{"read_datagram_count": 32},
			},
		}
	}

	plan.SingBoxConfig = sbCfg
	plan.Firewall = netctrl.RoutingFirewallPlan{
		Enabled:           cfg.Enabled && len(lanIfaces) > 0,
		LANIfaces:         lanIfaces,
		DNSPort:           dnsPort,
		TProxyPort:        tproxyPort,
		RedirBasePort:     redirBase,
		RedirCount:        redirCount,
		ClashPort:         clashPort,
		FakeIPRange:       cfg.Settings.FakeIPRange,
		TProxyMark:        RoutingTProxyMark,
		TProxyMask:        RoutingTProxyMask,
		TProxyTable:       RoutingTProxyTbl,
		TProxyPriority:    RoutingTProxyPrio,
		FullSNI:           cfg.Settings.FullSNI,
		ExcludeNTP:        cfg.Settings.ExcludeNTPEnabled(),
		BlockIPv6Leaks:    cfg.Settings.BlockIPv6Leaks,
		DenyMACs:          in.Snapshot.DenyMACs,
		RouterIPs:         in.Snapshot.RouterIPs,
		WANIPs:            in.Snapshot.WANIPs,
		ExcludeServerIPs:  mapKeysSorted(excludeServerIPs),
		BypassSrcMACs:     mapKeysSorted(bypassSrcMACs),
		BypassSrcIPs:      mapKeysSorted(bypassSrcIPs),
		BypassPolicyMarks: mapUintKeysSorted(bypassPolicyMarks),
		BypassDstCIDRs:    mapKeysSorted(bypassDstCIDRs),
		RouteDstCIDRs:     mapKeysSorted(routeDstCIDRs),
		FullAll:           fullAll, FullIfaces: mapKeysSorted(fullIfaces),
		FullSrcMACs:     mapKeysSorted(fullSrcMACs),
		FullSrcIPs:      mapKeysSorted(fullSrcIPs),
		FullPolicyMarks: mapUintKeysSorted(fullPolicyMarks),
		ExitRoutes:      exitRoutes,
	}

	return plan, nil
}

func buildUpstreamDNSServer(tag string, s RoutingSettings) map[string]any {
	if s.DNSMode == "custom" && strings.TrimSpace(s.CustomDNS) != "" {
		raw := strings.TrimSpace(s.CustomDNS)
		switch {
		case strings.HasPrefix(raw, "https://"):
			return map[string]any{
				"tag":             tag,
				"type":            "https",
				"server":          extractHost(raw),
				"path":            extractPath(raw, "/dns-query"),
				"domain_resolver": "bootstrap-dns",
			}
		case strings.HasPrefix(raw, "tls://"):
			return map[string]any{
				"tag":             tag,
				"type":            "tls",
				"server":          extractHost(raw),
				"domain_resolver": "bootstrap-dns",
			}
		default:
			host := raw
			port := 53
			if h, p, err := net.SplitHostPort(raw); err == nil {
				host = h
				port = parseAnyInt(p, 53)
			}
			return map[string]any{
				"tag":         tag,
				"type":        "udp",
				"server":      host,
				"server_port": port,
			}
		}
	}
	return map[string]any{
		"tag":         tag,
		"type":        "udp",
		"server":      "127.0.0.1",
		"server_port": 53,
	}
}

func extractHost(rawURL string) string {
	s := rawURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.IndexAny(s, "/?"); idx >= 0 {
		s = s[:idx]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return s
}

func extractPath(rawURL, def string) string {
	s := rawURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.Index(s, "/"); idx >= 0 {
		return s[idx:]
	}
	return def
}

func isQUICProtocol(typ string) bool {
	return typ == "hysteria2" || typ == "tuic" || typ == "masque"
}

func sanitizeTag(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "x"
	}
	return out
}

func mapKeysSorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func mapUintKeysSorted(m map[uint32]bool) []uint32 {
	out := make([]uint32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func uniqueSorted(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it != "" && !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
	}
	sort.Strings(out)
	return out
}
