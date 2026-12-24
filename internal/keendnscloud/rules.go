// Package keendnscloud направляет облачный трафик самого роутера (KeenDNS в
// облачном режиме, приложение Keenetic, RMM) через выбранный туннель на уровне ядра:
// ipset + mangle OUTPUT fwmark + ip rule/route + nat POSTROUTING MASQUERADE.
// Поддерживает режим «auto» (туннель включается только при недоступности прямого канала)
// и «always» (всегда через туннель с автооткатом при сбое туннеля).
package keendnscloud

import (
	"fmt"
	"strings"
)

const (
	// Mark — бит 29: не пересекается с NDMS (0x0fffffff), fircd (0x40ff0000) и awg-manager (0x80000000).
	Mark      = 0x20000000
	markMatch = "0x20000000/0x20000000"
	markMask  = "0x20000000"

	// BypassMark — бит 28: служебные пробники прямого канала идут в обход KL_KDNS.
	BypassMark      = 0x10000000
	bypassMarkMatch = "0x10000000/0x10000000"

	Table    = "1096"
	Priority = "1096"

	SetName     = "KL_KDNS"
	stagingSet  = "KL_KDNS_TMP"
	mangleChain = "KL_KDNS"
	natChain    = "KL_KDNS_NAT"

	DefaultHookPath = "/opt/etc/ndm/netfilter.d/86-keenloom-keendns.sh"
)

type iptRule struct {
	table, chain string
	args         []string
}

func rules(iface string) []iptRule {
	return []iptRule{
		// Пробные сокеты с BypassMark идут напрямую в основную таблицу, минуя KL_KDNS.
		{"mangle", mangleChain, []string{"-m", "mark", "--mark", bypassMarkMatch, "-j", "RETURN"}},
		{"mangle", mangleChain, []string{"-m", "connmark", "--mark", markMatch, "-j", "MARK", "--set-xmark", markMatch}},
		{"mangle", mangleChain, []string{"-m", "mark", "--mark", markMatch, "-j", "RETURN"}},
		// Помечаем только новые соединения, чтобы существующие потоки без NAT не ломались.
		{"mangle", mangleChain, []string{"-m", "conntrack", "--ctstate", "NEW", "-m", "set", "--match-set", SetName, "dst", "-j", "MARK", "--set-xmark", markMatch}},
		{"mangle", mangleChain, []string{"-m", "mark", "--mark", markMatch, "-j", "CONNMARK", "--save-mark", "--nfmask", markMask, "--ctmask", markMask}},
		{"nat", natChain, []string{"-o", iface, "-m", "mark", "--mark", markMatch, "-j", "MASQUERADE"}},
	}
}

var jumps = []iptRule{
	{"mangle", "OUTPUT", []string{"-j", mangleChain}},
	{"nat", "POSTROUTING", []string{"-j", natChain}},
}

// hookScript формирует POSIX /bin/sh скрипт netfilter.d для восстановления правил после NDMS.
func hookScript(iface string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# Keenloom: KeenDNS Cloud через выбранный туннель.\n")
	b.WriteString("[ \"$type\" = \"ip6tables\" ] && exit 0\n")
	b.WriteString("IPT=/opt/sbin/iptables\n[ -x \"$IPT\" ] || IPT=iptables\n")
	b.WriteString("IPSET=/opt/sbin/ipset\n[ -x \"$IPSET\" ] || IPSET=ipset\n")
	b.WriteString("KVER=$(uname -r 2>/dev/null)\n")
	b.WriteString("for m in ip_set ip_set_hash_net xt_set; do\n")
	b.WriteString("  grep -q \"^${m} \" /proc/modules 2>/dev/null || insmod \"/lib/modules/${KVER}/${m}.ko\" 2>/dev/null || true\n")
	b.WriteString("done\n")
	fmt.Fprintf(&b, "\"$IPSET\" -n list %s >/dev/null 2>&1 || exit 0\n", SetName)
	b.WriteString("case \"$table\" in\n")
	for _, table := range []string{"mangle", "nat"} {
		fmt.Fprintf(&b, "%s)\n", table)
		for _, j := range jumps {
			if j.table != table {
				continue
			}
			chain := j.args[1]
			fmt.Fprintf(&b, "  \"$IPT\" -w -t %s -N %s 2>/dev/null\n  \"$IPT\" -w -t %s -F %s\n", table, chain, table, chain)
			for _, r := range rules(iface) {
				if r.table == table && r.chain == chain {
					fmt.Fprintf(&b, "  \"$IPT\" -w -t %s -A %s %s\n", table, chain, strings.Join(r.args, " "))
				}
			}
			fmt.Fprintf(&b, "  \"$IPT\" -w -t %s -C %s -j %s 2>/dev/null || \"$IPT\" -w -t %s -I %s 1 -j %s\n", table, j.chain, chain, table, j.chain, chain)
		}
		b.WriteString("  ;;\n")
	}
	b.WriteString("esac\nexit 0\n")
	return b.String()
}
