package netctrl

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	DefaultNetfilterHook = "/opt/etc/ndm/netfilter.d/85-keenloom.sh"
	legacyNetfilterHook  = "/opt/etc/ndm/netfilter.d/65-keenloom.sh"
	DefaultNetfilterLock = "/var/run/keenloom/netfilter.lock"
)

// ServerFirewallRule описывает правила фаервола, DNS DNAT и NAT для одного серверного инстанса.
type ServerFirewallRule struct {
	ID          string // короткий ID инстанса
	KernelIface string // "opkgtun4"
	Subnet      string // "10.77.66.1/24" или "10.77.66.0/24"
	NATOutIface string // "" = любой WAN (авто), иначе имя интерфейса ("ppp0")
	UDPPort       int    // основной порт (56000)
	ExtraUDPPorts []int  // дополнительные UDP-порты (например, qWDTT RAW = UDPPort+1)
	TCPPort       int    // порт binding API (56002, опционально)
	AccessMode    string // "full" (Интернет + LAN) | "internet" (изоляция LAN и сервисов роутера)
}

// normalizeSubnet превращает "10.77.66.1/24" в networkCIDR="10.77.66.0/24" и gatewayIP="10.77.66.1".
func normalizeSubnet(raw string) (networkCIDR, gatewayIP string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	ip, ipNet, err := net.ParseCIDR(raw)
	if err != nil {
		return raw, ""
	}
	v4 := ip.To4()
	if v4 == nil {
		return ipNet.String(), ""
	}
	networkCIDR = ipNet.String()
	// Если передан адрес хоста (например .1), используем его как шлюз DNS DNAT;
	// если передан адрес сети (.0), берём первый хостовый адрес (.1).
	if !v4.Equal(ipNet.IP.To4()) {
		gatewayIP = v4.String()
	} else {
		gw := make(net.IP, 4)
		copy(gw, ipNet.IP.To4())
		gw[3]++
		gatewayIP = gw.String()
	}
	return networkCIDR, gatewayIP
}

// RenderNetfilterHook генерирует идемпотентный /opt/etc/ndm/netfilter.d/65-keenloom.sh.
func RenderNetfilterHook(rules []ServerFirewallRule, lockFile string) string {
	if lockFile == "" {
		lockFile = DefaultNetfilterLock
	}
	var b bytes.Buffer
	b.WriteString("#!/bin/sh\n")
	b.WriteString("# Managed by keenloom — do not edit manually.\n")
	b.WriteString("[ \"$type\" = \"ip6tables\" ] && exit 0\n\n")
	b.WriteString("IPT=\"/opt/sbin/iptables\"\n")
	b.WriteString("[ -x \"$IPT\" ] || IPT=\"iptables\"\n\n")
	b.WriteString("KVER=\"$(uname -r 2>/dev/null)\"\n")
	b.WriteString("if ! grep -q '^xt_comment ' /proc/modules 2>/dev/null; then\n")
	b.WriteString("    insmod \"/lib/modules/${KVER}/xt_comment.ko\" 2>/dev/null || true\n")
	b.WriteString("fi\n\n")

	b.WriteString("ipt() {\n")
	b.WriteString("    \"$IPT\" -w \"$@\" 2>/dev/null || \"$IPT\" \"$@\" 2>/dev/null\n")
	b.WriteString("}\n\n")

	// На Keenetic NDMS при пересборке фаервола может опустить существующие правила ниже
	// терминального REJECT/DROP в _NDM_INPUT, и обычный `-C || -I` оставит правило нерабочим.
	// Поэтому удаляем все старые копии правила и всегда вставляем его в позицию 1.
	b.WriteString("ensure_top_rule() {\n")
	b.WriteString("    tbl=\"$1\"; chain=\"$2\"; shift 2\n")
	b.WriteString("    while ipt -t \"$tbl\" -D \"$chain\" \"$@\"; do :; done\n")
	b.WriteString("    ipt -t \"$tbl\" -I \"$chain\" 1 \"$@\" || true\n")
	b.WriteString("}\n\n")

	b.WriteString("drop_rule() {\n")
	b.WriteString("    tbl=\"$1\"; chain=\"$2\"; shift 2\n")
	b.WriteString("    while ipt -t \"$tbl\" -D \"$chain\" \"$@\"; do :; done\n")
	b.WriteString("}\n\n")

	b.WriteString("apply_all() {\n")
	if len(rules) == 0 {
		b.WriteString("    return 0\n")
	} else {
		b.WriteString("    echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null || true\n")
		b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"filter\" ]; then\n")
		for _, r := range rules {
			tag := "KEENLOOM_" + sanitizeTag(r.ID)
			if r.UDPPort > 0 {
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -p udp --dport %d -m comment --comment %s -j ACCEPT\n", r.UDPPort, tag)
			}
			for _, ep := range r.ExtraUDPPorts {
				if ep > 0 && ep != r.UDPPort {
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -p udp --dport %d -m comment --comment %s -j ACCEPT\n", ep, tag)
				}
			}
			if r.TCPPort > 0 {
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -p tcp --dport %d -m comment --comment %s -j ACCEPT\n", r.TCPPort, tag)
			}
			if r.KernelIface != "" {
				// Порядок LIFO (каждый ensure_top_rule вставляет в позицию 1):
				// сначала общие разрешающие правила, затем (в режиме internet) блокировка LAN,
				// и самыми верхними — разрешение DNS :53.
				fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -o %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				if strings.EqualFold(strings.TrimSpace(r.AccessMode), "internet") {
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d 172.16.0.0/12 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d 192.168.0.0/16 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -p tcp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -p udp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
				} else {
					fmt.Fprintf(&b, "        drop_rule filter FORWARD -i %s -d 172.16.0.0/12 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        drop_rule filter FORWARD -i %s -d 192.168.0.0/16 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        drop_rule filter INPUT -i %s -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
				}
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p tcp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p udp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
			}
		}
		b.WriteString("    fi\n")

		b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"nat\" ]; then\n")
		for _, r := range rules {
			netCIDR, gwIP := normalizeSubnet(r.Subnet)
			tag := "KEENLOOM_" + sanitizeTag(r.ID)
			// DNS Hijack (:53 -> шлюз роутера): мобильные клиенты (Tele2/МТС/Билайн) шлют DNS
			// на операторские IP, которые отвечают REFUSED с домашнего WAN — перехватываем на Keenetic DNS.
			if r.KernelIface != "" && gwIP != "" {
				fmt.Fprintf(&b, "        ensure_top_rule nat PREROUTING -i %s -p udp --dport 53 -m comment --comment %s -j DNAT --to-destination %s:53\n", r.KernelIface, tag, gwIP)
				fmt.Fprintf(&b, "        ensure_top_rule nat PREROUTING -i %s -p tcp --dport 53 -m comment --comment %s -j DNAT --to-destination %s:53\n", r.KernelIface, tag, gwIP)
			}
			if netCIDR == "" {
				continue
			}
			if r.NATOutIface != "" {
				fmt.Fprintf(&b, "        ensure_top_rule nat POSTROUTING -s %s -o %s -m comment --comment %s -j MASQUERADE\n", netCIDR, r.NATOutIface, tag)
			} else {
				fmt.Fprintf(&b, "        ensure_top_rule nat POSTROUTING -s %s ! -o %s -m comment --comment %s -j MASQUERADE\n", netCIDR, r.KernelIface, tag)
			}
		}
		b.WriteString("    fi\n")

		b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"mangle\" ]; then\n")
		for _, r := range rules {
			netCIDR, _ := normalizeSubnet(r.Subnet)
			if netCIDR == "" {
				continue
			}
			tag := "KEENLOOM_" + sanitizeTag(r.ID)
			fmt.Fprintf(&b, "        ensure_top_rule mangle FORWARD -s %s -p tcp --tcp-flags SYN,RST SYN -m comment --comment %s -j TCPMSS --clamp-mss-to-pmtu\n", netCIDR, tag)
			fmt.Fprintf(&b, "        ensure_top_rule mangle FORWARD -d %s -p tcp --tcp-flags SYN,RST SYN -m comment --comment %s -j TCPMSS --clamp-mss-to-pmtu\n", netCIDR, tag)
		}
		b.WriteString("    fi\n")
	}
	b.WriteString("}\n\n")

	fmt.Fprintf(&b, "if command -v flock >/dev/null 2>&1; then\n")
	fmt.Fprintf(&b, "    mkdir -p \"$(dirname %s)\" 2>/dev/null || true\n", lockFile)
	fmt.Fprintf(&b, "    ( flock -w 5 9 || exit 0; apply_all ) 9>%s\n", lockFile)
	fmt.Fprintf(&b, "else\n    apply_all\nfi\n")
	b.WriteString("exit 0\n")
	return b.String()
}

// ApplyNetfilterHook записывает 85-keenloom.sh и запускает его с 3 ретраями на xtables lock.
func ApplyNetfilterHook(hookPath, lockFile string, rules []ServerFirewallRule) error {
	if hookPath == "" {
		hookPath = DefaultNetfilterHook
	}
	if hookPath == DefaultNetfilterHook {
		_ = os.Remove(legacyNetfilterHook)
	}
	script := RenderNetfilterHook(rules, lockFile)
	if err := config.WriteFileAtomic(hookPath, []byte(script), 0o755); err != nil {
		return err
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		cmd := exec.Command("/bin/sh", hookPath)
		cmd.Env = append(os.Environ(), "type=iptables", "table=")
		if out, err := cmd.CombinedOutput(); err == nil {
			return nil
		} else {
			lastErr = fmt.Errorf("run %s (attempt %d): %w (%s)", hookPath, attempt, err, strings.TrimSpace(string(out)))
			time.Sleep(time.Duration(attempt) * time.Second)
		}
	}
	return lastErr
}

func sanitizeTag(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "SRV"
	}
	return b.String()
}
