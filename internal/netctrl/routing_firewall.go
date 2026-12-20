package netctrl

import (
	"bytes"
	"fmt"
	"github.com/nikpsov/keenloom/internal/config"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// RoutingExitRoute описывает таблицу маршрутизации для L3-выхода (OpkgTun / WireguardN / интерфейс Keenetic),
// чтобы sing-box direct + bind_interface + routing_mark работал независимо от таблиц политик NDMS.
type RoutingExitRoute struct {
	KernelIface string
	Mark        uint32
	Mask        uint32
	Table       int
	Priority    int
}

// RoutingFirewallPlan описывает правила селективного FakeIP + Hybrid (TCP REDIRECT + UDP TPROXY)
// и прозрачного перехвата DNS для модуля маршрутизации keenloom.
type RoutingFirewallPlan struct {
	restoreDir        string
	Enabled           bool
	LANIfaces         []string
	DNSPort           int
	TProxyPort        int
	RedirBasePort     int
	RedirCount        int
	ClashPort         int
	FakeIPRange       string
	TProxyMark        uint32
	TProxyMask        uint32
	TProxyTable       int
	TProxyPriority    int
	FullSNI           bool
	ExcludeNTP        bool
	BlockIPv6Leaks    bool
	DenyMACs          []string
	RouterIPs         []string
	WANIPs            []string
	ExcludeServerIPs  []string
	BypassSrcMACs     []string
	BypassSrcIPs      []string
	BypassPolicyMarks []uint32
	BypassDstCIDRs    []string
	RouteDstCIDRs     []string
	FullAll           bool
	FullIfaces        []string
	FullSrcMACs       []string
	FullSrcIPs        []string
	FullPolicyMarks   []uint32
	ExitRoutes        []RoutingExitRoute
}

func (p RoutingFirewallPlan) RedirEndPort() int {
	cnt := p.RedirCount
	if cnt <= 1 {
		return p.RedirBasePort
	}
	return p.RedirBasePort + cnt - 1
}

// appendRoutingHookSection добавляет секцию маршрутизации в 85-keenloom.sh.
// Все правила идемпотентны, используют проверку живости ядра через /proc/net/tcp,
// восстанавливают mangle раньше nat и чистят устаревшие правила при отключении.
func appendRoutingHookSection(b *bytes.Buffer, rp *RoutingFirewallPlan) {
	b.WriteString("\n# --- Routing module (KEENLOOM_ROUTE) ---\n")
	b.WriteString("kl_load_mod() {\n")
	b.WriteString("    mod=\"$1\"\n")
	b.WriteString("    grep -q \"^${mod} \" /proc/modules 2>/dev/null && return 0\n")
	b.WriteString("    for dir in \"/lib/modules/${KVER}\" \"/lib/system-modules/${KVER}\" \"/opt/lib/modules\"; do\n")
	b.WriteString("        if [ -f \"${dir}/${mod}.ko\" ]; then\n")
	b.WriteString("            insmod \"${dir}/${mod}.ko\" 2>/dev/null || busybox insmod \"${dir}/${mod}.ko\" 2>/dev/null || true\n")
	b.WriteString("            grep -q \"^${mod} \" /proc/modules 2>/dev/null && return 0\n")
	b.WriteString("        fi\n")
	b.WriteString("    done\n")
	b.WriteString("    return 1\n")
	b.WriteString("}\n\n")

	b.WriteString("kl_route_cleanup() {\n")
	b.WriteString("    flush_tag_chain filter INPUT KEENLOOM_ROUTE\n")
	b.WriteString("    for tbl_ch in 'nat PREROUTING KL_ROUTE_DNS' 'nat PREROUTING KL_ROUTE_TCP' 'mangle PREROUTING KL_ROUTE_UDP' 'mangle INPUT KL_ROUTE_LOOP' 'filter FORWARD KL_ROUTE_FWD'; do\n")
	b.WriteString("        set -- $tbl_ch\n")
	b.WriteString("        t=\"$1\"; c=\"$2\"; sub=\"$3\"\n")
	b.WriteString("        flush_tag_chain \"$t\" \"$c\" KEENLOOM_ROUTE\n")
	b.WriteString("        ipt -t \"$t\" -F \"$sub\" || true\n")
	b.WriteString("        ipt -t \"$t\" -X \"$sub\" || true\n")
	b.WriteString("    done\n")
	b.WriteString("}\n\n")

	b.WriteString(cleanupPolicyRoutes)
	if rp == nil || !rp.Enabled || len(rp.LANIfaces) == 0 || rp.RedirBasePort <= 0 {
		b.WriteString("if ipt -t nat -L KL_ROUTE_DNS -n >/dev/null 2>&1 || ipt -t nat -L KL_ROUTE_TCP -n >/dev/null 2>&1 || ipt -t mangle -L KL_ROUTE_UDP -n >/dev/null 2>&1; then\n")
		b.WriteString("    kl_route_cleanup\n")
		b.WriteString("fi\n")
		return
	}

	portPattern := fmt.Sprintf("%04X", rp.RedirBasePort)
	if rp.ClashPort > 0 && rp.ClashPort != rp.RedirBasePort {
		portPattern = fmt.Sprintf("(%04X|%04X)", rp.RedirBasePort, rp.ClashPort)
	}
	b.WriteString("# Проверяем живость ядра по /proc/net/tcp[6] (state 0A = LISTEN): при сбое снимаем перехват (fail-open для LAN).\n")
	fmt.Fprintf(b, "if ! grep -qiE ':%s (00000000|00000000000000000000000000000000):0000 0A' /proc/net/tcp /proc/net/tcp6 2>/dev/null; then\n", portPattern)
	b.WriteString("    kl_route_cleanup\n")
	b.WriteString("    return 0\n")
	b.WriteString("fi\n\n")

	// Используем Entware iproute2 (/opt/sbin/ip), т.к. прошивочный BusyBox /sbin/ip может не поддерживать fwmark/mask
	b.WriteString("IP_BIN=\"/opt/sbin/ip\"\n")
	b.WriteString("[ -x \"$IP_BIN\" ] || IP_BIN=\"ip\"\n")

	// Загружаем модули ядра (TPROXY опционален — при отсутствии авто-фоллбэк на Redirect + UDP REJECT)
	b.WriteString("kl_load_mod xt_mac || true\n")
	b.WriteString("kl_load_mod xt_set || true\n")
	b.WriteString("HAS_TPROXY=0\n")
	b.WriteString("if kl_load_mod xt_TPROXY && kl_load_mod xt_socket; then\n")
	b.WriteString("    HAS_TPROXY=1\n")
	b.WriteString("fi\n\n")

	// Атомарное обновление ipset (двухфазный swap: create TMP -> add -> swap -> destroy TMP)
	b.WriteString("IPSET=\"/opt/sbin/ipset\"\n")
	b.WriteString("[ -x \"$IPSET\" ] || IPSET=\"ipset\"\n")
	b.WriteString("HAS_IPSET=0\n")
	b.WriteString("if command -v \"$IPSET\" >/dev/null 2>&1; then\n")
	b.WriteString("    HAS_IPSET=1\n")
	writeIpsetSwap(b, rp.restoreDir, "KL_DENY_MAC", "hash:mac", rp.DenyMACs)
	writeIpsetSwap(b, rp.restoreDir, "KL_BYPASS_NET", "hash:net", rp.BypassDstCIDRs)
	writeIpsetSwap(b, rp.restoreDir, "KL_ROUTE_NET", "hash:net", rp.RouteDstCIDRs)
	if len(rp.RouteDstCIDRs) > 0 || len(rp.DenyMACs) > 0 {
		b.WriteString("else\n    return 1\n")
	}
	b.WriteString("fi\n\n")

	// Настройка ip rule / table для UDP TPROXY (prio < 100, выше системного правила Keenetic 104)
	fmt.Fprintf(b, "if [ \"$HAS_TPROXY\" = \"1\" ]; then\n")

	fmt.Fprintf(b, "    \"$IP_BIN\" -4 rule add fwmark 0x%x/0x%x lookup %d pref %d 2>/dev/null || return 1\n", rp.TProxyMark, rp.TProxyMask, rp.TProxyTable, rp.TProxyPriority)
	fmt.Fprintf(b, "    \"$IP_BIN\" -4 route add local 0.0.0.0/0 dev lo table %d 2>/dev/null || return 1\n", rp.TProxyTable)
	b.WriteString("fi\n")

	// Выделенные таблицы маршрутизации для L3-выходов (OpkgTun / WireguardN / интерфейсы Keenetic)
	for _, er := range rp.ExitRoutes {
		if er.KernelIface == "" || er.Table <= 0 {
			continue
		}

		fmt.Fprintf(b, "\"$IP_BIN\" -4 rule add fwmark 0x%x/0x%x lookup %d pref %d 2>/dev/null || return 1\n", er.Mark, er.Mask, er.Table, er.Priority)
		fmt.Fprintf(b, "\"$IP_BIN\" -4 route add default dev %s proto 99 table %d 2>/dev/null || return 1\n", er.KernelIface, er.Table)
	}
	b.WriteString("\n")

	redirRange := fmt.Sprintf("%d", rp.RedirBasePort)
	if rp.RedirEndPort() > rp.RedirBasePort {
		redirRange = fmt.Sprintf("%d-%d", rp.RedirBasePort, rp.RedirEndPort())
	}
	redirMatchRange := strings.ReplaceAll(redirRange, "-", ":")

	// 1) Сначала восстанавливаем MANGLE (UDP TPROXY + self-loop guard) раньше NAT (XKeen best practice)
	b.WriteString("if [ -z \"$table\" ] || [ \"$table\" = \"mangle\" ]; then\n")
	b.WriteString("    ipt -t mangle -N KL_ROUTE_LOOP || true\n")
	b.WriteString("    ipt -t mangle -F KL_ROUTE_LOOP || true\n")
	fmt.Fprintf(b, "    ipt -t mangle -A KL_ROUTE_LOOP -p tcp --dport %s -m conntrack ! --ctstate DNAT -j DROP || true\n", redirMatchRange)
	b.WriteString("    ensure_top_rule mangle INPUT -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_LOOP\n")

	b.WriteString("    ipt -t mangle -N KL_ROUTE_UDP || true\n")
	b.WriteString("    ipt -t mangle -F KL_ROUTE_UDP || true\n")
	b.WriteString("    flush_tag_chain mangle PREROUTING KEENLOOM_ROUTE\n")
	b.WriteString("    if [ \"$HAS_TPROXY\" = \"1\" ]; then\n")
	// Не трогаем ответы чужих соединений
	fmt.Fprintf(b, "        ipt -t mangle -A KL_ROUTE_UDP -m conntrack --ctdir REPLY -m mark ! --mark 0x%x/0x%x -j RETURN || true\n", rp.TProxyMark, rp.TProxyMask)
	// Порт 53 обрабатывается через nat PREROUTING (KL_ROUTE_DNS), не дублируем в TPROXY
	b.WriteString("        ipt -t mangle -A KL_ROUTE_UDP -p udp --dport 53 -j RETURN || true\n")
	if rp.ExcludeNTP {
		b.WriteString("        ipt -t mangle -A KL_ROUTE_UDP -p udp --dport 123 -j RETURN || true\n")
	}
	writeCommonBypasses(b, "mangle", "KL_ROUTE_UDP", rp)
	writeCaptureTargets(b, "mangle", "KL_ROUTE_UDP", "udp", rp, fmt.Sprintf("-j TPROXY --on-port %d --on-ip 127.0.0.1 --tproxy-mark 0x%x/0x%x", rp.TProxyPort, rp.TProxyMark, rp.TProxyMask))
	fmt.Fprintf(b, "        ipt -t mangle -A KL_ROUTE_UDP -m mark --mark 0x%x/0x%x -j CONNMARK --save-mark --nfmask 0x%x --ctmask 0x%x || true\n", rp.TProxyMark, rp.TProxyMask, rp.TProxyMask, rp.TProxyMask)
	// Точные per-interface прыжки гарантируют перехват ТОЛЬКО выбранных LAN-сегментов и серверных туннелей (WAN никогда не трогается)
	for _, lanIf := range rp.LANIfaces {
		fmt.Fprintf(b, "        ensure_top_rule mangle PREROUTING -i %s -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_UDP\n", lanIf)
	}
	// Хирургический сброс только помеченных UDP-потоков из PPE/conntrack (XKeen fix)
	fmt.Fprintf(b, "        if command -v conntrack >/dev/null 2>&1; then conntrack -D -f ipv4 -p udp -m 0x%x 2>/dev/null || true; fi\n", rp.TProxyMark)
	b.WriteString("    fi\n")
	b.WriteString("fi\n\n")

	// 2) NAT: прозрачный перехват DNS + TCP REDIRECT
	b.WriteString("if [ -z \"$table\" ] || [ \"$table\" = \"nat\" ]; then\n")
	b.WriteString("    flush_tag_chain nat PREROUTING KEENLOOM_ROUTE\n")
	b.WriteString("    ipt -t nat -N KL_ROUTE_DNS || true\n")
	b.WriteString("    ipt -t nat -F KL_ROUTE_DNS || true\n")
	writeSrcBypasses(b, "nat", "KL_ROUTE_DNS", rp)
	fmt.Fprintf(b, "    ipt -t nat -A KL_ROUTE_DNS -p udp --dport 53 -j REDIRECT --to-ports %d || return 1\n", rp.DNSPort)
	fmt.Fprintf(b, "    ipt -t nat -A KL_ROUTE_DNS -p tcp --dport 53 -j REDIRECT --to-ports %d || return 1\n", rp.DNSPort)

	b.WriteString("    ipt -t nat -N KL_ROUTE_TCP || true\n")
	b.WriteString("    ipt -t nat -F KL_ROUTE_TCP || true\n")
	b.WriteString("    ipt -t nat -A KL_ROUTE_TCP -p tcp --dport 53 -j RETURN || true\n")
	writeCommonBypasses(b, "nat", "KL_ROUTE_TCP", rp)
	writeCaptureTargets(b, "nat", "KL_ROUTE_TCP", "tcp", rp, fmt.Sprintf("-j REDIRECT --to-ports %s", redirRange))

	// Порядок LIFO: сначала вставляем KL_ROUTE_TCP для каждого сегмента, затем выше него KL_ROUTE_DNS на позицию 1
	for _, lanIf := range rp.LANIfaces {
		fmt.Fprintf(b, "    ensure_top_rule nat PREROUTING -i %s -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_TCP\n", lanIf)
	}
	for _, lanIf := range rp.LANIfaces {
		fmt.Fprintf(b, "    ensure_top_rule nat PREROUTING -i %s -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_DNS\n", lanIf)
	}
	b.WriteString("fi\n\n")

	// 3) FILTER INPUT + FORWARD: разрешаем локальные порты перехвата для активных сегментов,
	// защищаем от утечки FakeIP наружу + UDP REJECT в fallback-режиме без TPROXY
	b.WriteString("if [ -z \"$table\" ] || [ \"$table\" = \"filter\" ]; then\n")
	b.WriteString("    flush_tag_chain filter INPUT KEENLOOM_ROUTE\n")
	for _, lanIf := range rp.LANIfaces {
		fmt.Fprintf(b, "    ensure_top_rule filter INPUT -i %s -p udp --dport %d -m comment --comment KEENLOOM_ROUTE -j ACCEPT\n", lanIf, rp.DNSPort)
		fmt.Fprintf(b, "    ensure_top_rule filter INPUT -i %s -p tcp --dport %d -m comment --comment KEENLOOM_ROUTE -j ACCEPT\n", lanIf, rp.DNSPort)
		fmt.Fprintf(b, "    ensure_top_rule filter INPUT -i %s -p tcp --dport %s -m comment --comment KEENLOOM_ROUTE -j ACCEPT\n", lanIf, redirMatchRange)
		fmt.Fprintf(b, "    ensure_top_rule filter INPUT -i %s -p udp --dport %d -m comment --comment KEENLOOM_ROUTE -j ACCEPT\n", lanIf, rp.TProxyPort)
	}
	b.WriteString("    ipt -t filter -N KL_ROUTE_FWD || true\n")
	b.WriteString("    ipt -t filter -F KL_ROUTE_FWD || true\n")
	if rp.FakeIPRange != "" {
		fmt.Fprintf(b, "    ipt -t filter -A KL_ROUTE_FWD -d %s -j REJECT --reject-with icmp-net-unreachable || true\n", rp.FakeIPRange)
	}
	b.WriteString("    if [ \"$HAS_TPROXY\" = \"0\" ]; then\n")
	writeCommonBypasses(b, "filter", "KL_ROUTE_FWD", rp)
	if rp.ExcludeNTP {
		b.WriteString("        ipt -t filter -A KL_ROUTE_FWD -p udp --dport 123 -j RETURN || true\n")
	}
	protected := *rp
	protected.FullSNI = false
	protected.FakeIPRange = ""
	writeCaptureTargets(b, "filter", "KL_ROUTE_FWD", "udp", &protected, "-j REJECT --reject-with icmp-port-unreachable")
	b.WriteString("    fi\n")
	b.WriteString("    flush_tag_chain filter FORWARD KEENLOOM_ROUTE\n")
	for _, dev := range rp.LANIfaces {
		fmt.Fprintf(b, "    ensure_top_rule filter FORWARD -i %s -m comment --comment KEENLOOM_ROUTE -j KL_ROUTE_FWD\n", dev)
	}
	b.WriteString("fi\n")
}

const inlineSetLimit = 128

func prepareRestoreFiles(plan *RoutingFirewallPlan, dir string) (*RoutingFirewallPlan, error) {
	if plan == nil || !plan.Enabled {
		return plan, nil
	}
	cp := *plan
	cp.restoreDir = dir
	for name, items := range map[string][]string{"KL_DENY_MAC": plan.DenyMACs, "KL_BYPASS_NET": plan.BypassDstCIDRs, "KL_ROUTE_NET": plan.RouteDstCIDRs} {
		if len(items) <= inlineSetLimit {
			continue
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		for _, item := range items {
			fmt.Fprintf(&buf, "add %s_T %s\n", name, item)
		}
		if err := config.WriteFileAtomicIfChanged(filepath.Join(dir, name+".restore"), buf.Bytes(), 0600); err != nil {
			return nil, err
		}
	}
	return &cp, nil
}

func writeIpsetSwap(b *bytes.Buffer, dir, name, setType string, items []string) {
	tmp := name + "_T"
	fmt.Fprintf(b, "    \"$IPSET\" create %s %s -exist 2>/dev/null || return 1\n", name, setType)
	fmt.Fprintf(b, "    \"$IPSET\" destroy %s 2>/dev/null || true\n", tmp)
	fmt.Fprintf(b, "    \"$IPSET\" create %s %s 2>/dev/null || return 1\n", tmp, setType)
	if len(items) > inlineSetLimit && dir != "" {
		fmt.Fprintf(b, "    \"$IPSET\" restore -! < '%s' || return 1\n", filepath.Join(dir, name+".restore"))
	} else if len(items) > 0 {
		fmt.Fprintf(b, "    \"$IPSET\" restore -! <<'EOF_%s' || return 1\n", name)
		for _, it := range items {
			fmt.Fprintf(b, "add %s %s\n", tmp, it)
		}
		fmt.Fprintf(b, "EOF_%s\n", name)
	}
	fmt.Fprintf(b, "    \"$IPSET\" swap %s %s 2>/dev/null || return 1\n", tmp, name)
	fmt.Fprintf(b, "    \"$IPSET\" destroy %s 2>/dev/null || true\n", tmp)
}

func writeSrcBypasses(b *bytes.Buffer, tbl, chain string, rp *RoutingFirewallPlan) {
	// Родительский контроль Keenetic («Без доступа в интернет»)
	if len(rp.DenyMACs) > 0 {
		fmt.Fprintf(b, "        [ \"$HAS_IPSET\" = \"1\" ] && ipt -t %s -A %s -m set --match-set KL_DENY_MAC src -j RETURN || true\n", tbl, chain)
	}
	// Kernel Bypass Promotion: устройства/политики с верхним правилом «Весь трафик → Напрямую»
	// Матчим и по -s IP/32 (работает на 100% ядер без xt_mac.ko), и по MAC.
	for _, ip := range rp.BypassSrcIPs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -s %s/32 -j RETURN || true\n", tbl, chain, ip)
	}
	for _, mac := range rp.BypassSrcMACs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -m mac --mac-source %s -j RETURN || true\n", tbl, chain, mac)
	}
	for _, mark := range rp.BypassPolicyMarks {
		fmt.Fprintf(b, "        ipt -t %s -A %s -m connmark --mark 0x%x/0x0fffffff -j RETURN || true\n", tbl, chain, mark)
	}
}

func writeCommonBypasses(b *bytes.Buffer, tbl, chain string, rp *RoutingFirewallPlan) {
	writeSrcBypasses(b, tbl, chain, rp)
	// Системные приватные сети, multicast, broadcast, my.keenetic.net (78.47.125.180)
	staticBypass := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"255.255.255.255/32",
		"78.47.125.180/32",
	}
	for _, cidr := range staticBypass {
		fmt.Fprintf(b, "        ipt -t %s -A %s -d %s -j RETURN || true\n", tbl, chain, cidr)
	}
	for _, ip := range rp.RouterIPs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -d %s/32 -j RETURN || true\n", tbl, chain, ip)
	}
	for _, ip := range rp.WANIPs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -d %s/32 -j RETURN || true\n", tbl, chain, ip)
	}
	for _, ip := range rp.ExcludeServerIPs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -d %s/32 -j RETURN || true\n", tbl, chain, ip)
	}
	// Kernel Bypass Promotion #2: CIDR/GeoIP исключения («Всё кроме РФ» и др.) -> 0% через sing-box!
	if len(rp.BypassDstCIDRs) > 0 {
		fmt.Fprintf(b, "        [ \"$HAS_IPSET\" = \"1\" ] && ipt -t %s -A %s -m set --match-set KL_BYPASS_NET dst -j RETURN || true\n", tbl, chain)
	}
}

func writeCaptureTargets(b *bytes.Buffer, tbl, chain, proto string, rp *RoutingFirewallPlan, action string) {
	// 1) FakeIP диапазон (198.18.0.0/15) — всегда перехватывается
	if rp.FakeIPRange != "" {
		fmt.Fprintf(b, "        ipt -t %s -A %s -p %s -d %s %s || return 1\n", tbl, chain, proto, rp.FakeIPRange, action)
	}
	// 2) Экспертный режим Full SNI или правило «Все устройства · Весь трафик → VPN»
	if rp.FullSNI || rp.FullAll {
		fmt.Fprintf(b, "        ipt -t %s -A %s -p %s %s || return 1\n", tbl, chain, proto, action)
		return
	}
	// 3) CIDR-списки маршрутизируемых правил
	if len(rp.RouteDstCIDRs) > 0 {
		fmt.Fprintf(b, "        [ \"$HAS_IPSET\" = \"1\" ] && ipt -t %s -A %s -p %s -m set --match-set KL_ROUTE_NET dst %s || return 1\n", tbl, chain, proto, action)
	}
	for _, dev := range rp.FullIfaces {
		fmt.Fprintf(b, "        ipt -t %s -A %s -i %s -p %s %s || return 1\n", tbl, chain, dev, proto, action)
	}
	// 4) Конкретные устройства / политики в режиме «Весь трафик → VPN»
	// Матчим и по -s IP/32 (не зависит от xt_mac.ko!), и по MAC / connmark.
	for _, ip := range rp.FullSrcIPs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -p %s -s %s/32 %s || return 1\n", tbl, chain, proto, ip, action)
	}
	for _, mac := range rp.FullSrcMACs {
		fmt.Fprintf(b, "        ipt -t %s -A %s -p %s -m mac --mac-source %s %s || true\n", tbl, chain, proto, mac, action)
	}
	for _, mark := range rp.FullPolicyMarks {
		fmt.Fprintf(b, "        ipt -t %s -A %s -p %s -m connmark --mark 0x%x/0x0fffffff %s || true\n", tbl, chain, proto, mark, action)
	}
}

// appendRoutingIPv6Guard добавляет опциональную блокировку утечек IPv6 в ip6tables (filter FORWARD)
// только для устройств/политик в режиме «Весь трафик → VPN» и только пока живо ядро маршрутизации.
func appendRoutingIPv6Guard(b *bytes.Buffer, rp *RoutingFirewallPlan) {
	b.WriteString(cleanupIPv6)
	if rp == nil || !rp.Enabled || !rp.BlockIPv6Leaks || len(rp.LANIfaces) == 0 || rp.RedirBasePort <= 0 {
		b.WriteString("if [ \"$type\" = \"ip6tables\" ]; then kl_v6_cleanup; fi\n[ \"$type\" = \"ip6tables\" ] && exit 0\n")
		return
	}
	if !rp.FullAll && len(rp.FullIfaces) == 0 && len(rp.FullSrcMACs) == 0 && len(rp.FullPolicyMarks) == 0 {
		b.WriteString("if [ \"$type\" = \"ip6tables\" ]; then kl_v6_cleanup; exit 0; fi\n")
		return
	}
	portPattern := fmt.Sprintf("%04X", rp.RedirBasePort)
	if rp.ClashPort > 0 && rp.ClashPort != rp.RedirBasePort {
		portPattern = fmt.Sprintf("(%04X|%04X)", rp.RedirBasePort, rp.ClashPort)
	}
	b.WriteString("if [ \"$type\" = \"ip6tables\" ]; then\n")
	b.WriteString("    command -v \"$IPT6\" >/dev/null 2>&1 || exit 1\n")
	fmt.Fprintf(b, "    if ! grep -qiE ':%s (00000000|00000000000000000000000000000000):0000 0A' /proc/net/tcp /proc/net/tcp6 2>/dev/null; then\n", portPattern)
	b.WriteString("        kl_v6_cleanup\n")
	b.WriteString("        exit 0\n")
	b.WriteString("    fi\n")
	b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"filter\" ]; then\n")
	b.WriteString("        kl_v6_cleanup\n")
	b.WriteString("        \"$IPT6\" -N KL_ROUTE_V6BLK 2>/dev/null || exit 1\n")
	b.WriteString("        \"$IPT6\" -F KL_ROUTE_V6BLK 2>/dev/null || exit 1\n")
	b.WriteString("        \"$IPT6\" -A KL_ROUTE_V6BLK -d fe80::/10 -j RETURN 2>/dev/null || true\n")
	b.WriteString("        \"$IPT6\" -A KL_ROUTE_V6BLK -d fc00::/7 -j RETURN 2>/dev/null || true\n")
	b.WriteString("        \"$IPT6\" -A KL_ROUTE_V6BLK -d ff00::/8 -j RETURN 2>/dev/null || true\n")
	for _, mac := range rp.BypassSrcMACs {
		fmt.Fprintf(b, "        \"$IPT6\" -A KL_ROUTE_V6BLK -m mac --mac-source %s -j RETURN 2>/dev/null || true\n", mac)
	}
	for _, mark := range rp.BypassPolicyMarks {
		fmt.Fprintf(b, "        \"$IPT6\" -A KL_ROUTE_V6BLK -m connmark --mark 0x%x/0x0fffffff -j RETURN 2>/dev/null || true\n", mark)
	}
	for _, dev := range rp.FullIfaces {
		fmt.Fprintf(b, "        \"$IPT6\" -A KL_ROUTE_V6BLK -i %s -j REJECT --reject-with icmp6-adm-prohibited || exit 1\n", dev)
	}
	if rp.FullAll {
		b.WriteString("        \"$IPT6\" -A KL_ROUTE_V6BLK -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || exit 1\n")
	} else {
		for _, mac := range rp.FullSrcMACs {
			fmt.Fprintf(b, "        \"$IPT6\" -A KL_ROUTE_V6BLK -m mac --mac-source %s -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || exit 1\n", mac)
		}
		for _, mark := range rp.FullPolicyMarks {
			fmt.Fprintf(b, "        \"$IPT6\" -A KL_ROUTE_V6BLK -m connmark --mark 0x%x/0x0fffffff -j REJECT --reject-with icmp6-adm-prohibited 2>/dev/null || exit 1\n", mark)
		}
	}
	for _, lanIf := range rp.LANIfaces {
		fmt.Fprintf(b, "        \"$IPT6\" -I FORWARD 1 -i %s -m comment --comment KEENLOOM_ROUTE_V6 -j KL_ROUTE_V6BLK 2>/dev/null || exit 1\n", lanIf)
	}
	b.WriteString("    fi\n")
	b.WriteString("    exit 0\n")
	b.WriteString("fi\n\n")
}

// DetectForeignRoutingChains проверяет, активны ли на роутере сторонние системы маршрутизации
// (AWG Manager, firc, MagiTrickle, XKeen, KeenProxy), которые могут конфликтовать с keenloom.
func DetectForeignRoutingChains() []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	out, err := exec.Command("iptables-save").Output()
	if err != nil {
		return nil
	}
	text := string(out)
	checks := []struct {
		marker string
		label  string
	}{
		{"AWGM-", "AWG Manager"},
		{"FIRC_", "AWGM Route (firc)"},
		{"MT_ROUTING", "MagiTrickle"},
		{"KEENPROXY_", "KeenProxy"},
		{"xkeen", "XKeen"},
		{"HRNEO_", "HydraRoute Neo"},
	}
	var found []string
	for _, c := range checks {
		if strings.Contains(text, c.marker) {
			found = append(found, c.label)
		}
	}
	return found
}

// CheckRoutingFirewallActive проверяет реальное наличие активных прыжков KL_ROUTE_DNS и KL_ROUTE_TCP в nat PREROUTING.
func CheckRoutingFirewallActive() (dnsActive bool, tcpActive bool) {
	if runtime.GOOS != "linux" {
		return true, true
	}
	iptBin := "/opt/sbin/iptables"
	if _, err := exec.LookPath(iptBin); err != nil {
		iptBin = "iptables"
	}
	out, err := exec.Command(iptBin, "-t", "nat", "-S", "PREROUTING").Output()
	if err != nil {
		return false, false
	}
	text := string(out)
	return strings.Contains(text, "-j KL_ROUTE_DNS"), strings.Contains(text, "-j KL_ROUTE_TCP")
}

const cleanupIPv6 = `
IPT6="/opt/sbin/ip6tables"
[ -x "$IPT6" ] || IPT6=ip6tables
kl_v6_cleanup() {
    "$IPT6" -S FORWARD 2>/dev/null | awk '/KEENLOOM_ROUTE_V6/ && /-j KL_ROUTE_V6BLK/ { for(i=1;i<=NF;i++) if($i=="-i") print $(i+1) }' |
    while read -r dev; do
        "$IPT6" -D FORWARD -i "$dev" -m comment --comment KEENLOOM_ROUTE_V6 -j KL_ROUTE_V6BLK 2>/dev/null || true
    done
    "$IPT6" -F KL_ROUTE_V6BLK 2>/dev/null || true
    "$IPT6" -X KL_ROUTE_V6BLK 2>/dev/null || true
}
`
const cleanupPolicyRoutes = `
IP_BIN="/opt/sbin/ip"
[ -x "$IP_BIN" ] || IP_BIN=ip
if "$IP_BIN" -4 rule show 2>/dev/null | grep -Eq "lookup (118|12[0-9]|13[01])( |$)"; then
for mask in 0x20000000/0x20000000 0x400000/0x400000; do
    if "$IP_BIN" -4 rule del pref 95 fwmark "$mask" lookup 118 2>/dev/null; then
        "$IP_BIN" -4 route del local 0.0.0.0/0 dev lo table 118 2>/dev/null || true
    fi
done
slot=0
while [ "$slot" -lt 12 ]; do
    tbl=$((120+slot))
    mark=$(printf '0x%x' $((0x10010000+slot*65536)))
    if "$IP_BIN" -4 rule del pref $((90+slot)) fwmark "$mark/0x10ff0000" lookup "$tbl" 2>/dev/null; then
        "$IP_BIN" -4 route del default proto 99 table "$tbl" 2>/dev/null || true
    fi
    slot=$((slot+1))
done
fi
`
