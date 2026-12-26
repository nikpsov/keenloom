package netctrl

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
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
	ID            string // короткий ID инстанса
	KernelIface   string // "opkgtun4"
	Subnet        string // "10.77.66.1/24" или "10.77.66.0/24"
	NATOutIface   string // "" = любой WAN (авто), иначе имя интерфейса ("ppp0")
	UDPPort       int    // основной порт (56000)
	ExtraUDPPorts []int  // дополнительные UDP-порты (например, qWDTT RAW = UDPPort+3)
	TCPPort       int    // порт binding API (56002, опционально)
	AccessMode    string // "full" (Интернет + LAN) | "internet" (изоляция LAN и сервисов роутера)
	DNSIntercept  *bool  // nil = true (перехват :53 на DNSTarget или gwIP:53); false = без перехвата
	DNSTarget     string // "IP:port" (например "192.168.1.1:53", "127.0.0.1:5353", "1.1.1.1:53"); "" = gwIP:53
}

// resolveDNSTarget разбирает DNSTarget ("IP:port" или "IP") либо откатывается на gwIP:53.
func resolveDNSTarget(rawTarget, gwIP string) (ip string, port string) {
	rawTarget = strings.TrimSpace(rawTarget)
	if rawTarget != "" {
		if h, p, err := net.SplitHostPort(rawTarget); err == nil && h != "" && p != "" {
			if parsed := net.ParseIP(strings.TrimSpace(h)).To4(); parsed != nil {
				return parsed.String(), strings.TrimSpace(p)
			}
		} else if parsed := net.ParseIP(rawTarget).To4(); parsed != nil {
			return parsed.String(), "53"
		}
	}
	if gwIP != "" {
		return gwIP, "53"
	}
	return "", ""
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

// HubPeerForwardRule описывает разрешённые подсети одного узла на стороне Хаба.
type HubPeerForwardRule struct {
	TunnelIP          string   // туннельный IP узла (например "10.100.0.2") для трафика от самого роутера / его VK TURN клиентов
	Subnets           []string // подсети за узлом ("192.168.9.0/24")
	Profile           string   // "admin_only" | "hub_to_spoke" | "bidirectional"
	AllowSpokeToSpoke bool     // разрешить видимость других узлов с таким же флагом
}

// HubClientPeerRule описывает правила доступа для клиентского устройства (телефон / ПК),
// подключённого к Хабу напрямую по WireGuard / AmneziaWG без собственной LAN.
type HubClientPeerRule struct {
	TunnelIP      string   // статический туннельный IPv4 клиента (например "10.100.0.5")
	AllowHubLAN   bool     // доступ к локальным подсетям Хаба
	RemoteSubnets []string // подсети удалённых узлов, доступные клиенту (режим all_hub / internet)
	AllowNodes    bool     // доступ к служебным туннельным IP узлов (10.100.0.X) для админок
	AllowInternet bool     // выход в интернет через Хаб (0.0.0.0/0)
	InternetOnly  bool     // только интернет: блокировать доступ к LAN Хаба, узлам и подсетям
}

// HubFirewallRule описывает правила фаервола, NAT-исключений и MSS для компонента «Хаб».
type HubFirewallRule struct {
	ID                string               // короткий ID, например "hub_wg" или "hub_spoke"
	KernelIface       string               // "nwg5" или "opkgtun5"
	Role              string               // "hub" | "spoke"
	HubSubnet         string               // служебная подсеть хаба ("10.188.0.0/24")
	PortalIP          string               // служебный IP портала (например "10.100.0.254") для REDIRECT 80 -> PortalListenPort
	PortalListenPort  int                  // порт веб-интерфейса keenloom для REDIRECT портала
	UDPPort           int                  // внешний UDP-порт транспорта
	ExtraUDPPorts     []int                // доп. UDP-порты (например RAW-порт qWDTT)
	TCPPort           int                  // доп. TCP-порт (например binding MRTT)
	ControlPort       int                  // внутренний Control API Хаба (разрешён ТОЛЬКО с KernelIface)
	AdminPorts        []int                // на узле: порты keenloom + Keenetic HTTP (разрешены с KernelIface)
	LocalSubnets      []string             // локальные подсети роутера
	RemoteSubnets     []string             // удалённые подсети (для NAT RETURN и spoke FORWARD)
	AllowHubToSpoke   bool                 // на узле: разрешить входящий FORWARD из туннеля в LocalSubnets
	AllowSpokeToHub   bool                 // на узле: разрешить исходящий FORWARD из LocalSubnets в туннель
	AllowSpokeToSpoke bool                 // на Хабе: глобально разрешить Spoke-to-Spoke
	ForwardPeers      []HubPeerForwardRule // на Хабе: гранулярные правила по узлам
	ClientPeers       []HubClientPeerRule  // на Хабе: правила доступа для клиентских устройств (телефон / ПК)
	NetmapRealCIDR    string               // на узле: реальная LAN-подсеть для 1:1 NETMAP (например 192.168.1.0/24)
	NetmapVirtualCIDR string               // на узле: виртуальная подсеть 1:1 (например 192.168.109.0/24)
	MasqueradeToCIDRs []string             // на Хабе: виртуальные подсети узлов (MASQUERADE на -o KernelIface при совпадении LAN)
}

// RenderNetfilterHook генерирует идемпотентный /opt/etc/ndm/netfilter.d/85-keenloom.sh.
func RenderNetfilterHook(rules []ServerFirewallRule, lockFile string) string {
	return RenderNetfilterHookAll(rules, nil, lockFile)
}

// RenderNetfilterHookAll генерирует единый /opt/etc/ndm/netfilter.d/85-keenloom.sh
// для правил серверных туннелей (vk-turn) и компонента «Хаб» (hub).
func RenderNetfilterHookAll(rules []ServerFirewallRule, hubRules []HubFirewallRule, lockFile string) string {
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
	needNetmap := false
	for _, hr := range hubRules {
		if hr.NetmapRealCIDR != "" && hr.NetmapVirtualCIDR != "" {
			needNetmap = true
			break
		}
	}
	if needNetmap {
		b.WriteString("if ! grep -q '^xt_NETMAP ' /proc/modules 2>/dev/null; then\n")
		b.WriteString("    insmod \"/lib/modules/${KVER}/xt_NETMAP.ko\" 2>/dev/null || true\n")
		b.WriteString("fi\n\n")
	}

	// Определяем поддержку флага -w один раз при старте скрипта, чтобы не запускать
	// iptables дважды на каждом терминальном -D внутри ensure_top_rule/drop_rule.
	b.WriteString("IPT_W=\"-w\"\n")
	b.WriteString("\"$IPT\" -w -L -n >/dev/null 2>&1 || IPT_W=\"\"\n")
	b.WriteString("ipt() {\n")
	b.WriteString("    \"$IPT\" $IPT_W \"$@\" 2>/dev/null\n")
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

	b.WriteString("flush_tag_chain() {\n")
	b.WriteString("    tbl=\"$1\"; chain=\"$2\"; tag=\"$3\"\n")
	b.WriteString("    ipt -t \"$tbl\" -S \"$chain\" 2>/dev/null | grep -F -- \"--comment $tag\" | while IFS= read -r rule; do\n")
	b.WriteString("        del=\"${rule#-A }\"\n")
	b.WriteString("        # shellcheck disable=SC2086\n")
	b.WriteString("        ipt -t \"$tbl\" -D $del || true\n")
	b.WriteString("    done\n")
	b.WriteString("}\n\n")

	b.WriteString("apply_all() {\n")
	if len(rules) == 0 && len(hubRules) == 0 {
		b.WriteString("    return 0\n")
	} else {
		b.WriteString("    echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null || true\n")
		b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"filter\" ]; then\n")
		for _, r := range rules {
			_, gwIP := normalizeSubnet(r.Subnet)
			dnsIP, dnsPort := resolveDNSTarget(r.DNSTarget, gwIP)
			doIntercept := r.DNSIntercept == nil || *r.DNSIntercept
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
				// и самыми верхними — разрешение DNS (:53 и целевого порта DNS, если отличается).
				fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -o %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				if strings.EqualFold(strings.TrimSpace(r.AccessMode), "internet") {
					// 10.0.0.0/8 намеренно не блокируется: в ней живут туннельные подсети и CGNAT провайдеров.
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d 172.16.0.0/12 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d 192.168.0.0/16 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					if doIntercept && dnsIP != "" && dnsPort != "" && dnsPort != "53" {
						fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d %s -p tcp --dport %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, dnsIP, dnsPort, tag)
						fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -d %s -p udp --dport %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, dnsIP, dnsPort, tag)
					}
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -p tcp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter FORWARD -i %s -p udp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					// Пропускаем пакеты, перенаправленные самим роутером в nat PREROUTING
					// (например FIRC_DNSOR :53 -> :3553, FIRC_REDIR, локальные DNS-прокси),
					// аналогично штатному правилу Keenetic `ctstate DNAT`, которое стоит ниже нашего REJECT.
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -m conntrack --ctstate DNAT -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				} else {
					fmt.Fprintf(&b, "        drop_rule filter FORWARD -i %s -d 172.16.0.0/12 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        drop_rule filter FORWARD -i %s -d 192.168.0.0/16 -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        drop_rule filter INPUT -i %s -m comment --comment %s -j REJECT\n", r.KernelIface, tag)
					fmt.Fprintf(&b, "        drop_rule filter INPUT -i %s -m conntrack --ctstate DNAT -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				}
				if doIntercept && dnsIP != "" && dnsPort != "" && dnsPort != "53" {
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p tcp --dport %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, dnsPort, tag)
					fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p udp --dport %s -m comment --comment %s -j ACCEPT\n", r.KernelIface, dnsPort, tag)
				}
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p tcp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
				fmt.Fprintf(&b, "        ensure_top_rule filter INPUT -i %s -p udp --dport 53 -m comment --comment %s -j ACCEPT\n", r.KernelIface, tag)
			}
		}
		var fullServers []ServerFirewallRule
		for _, r := range rules {
			if r.KernelIface != "" && !strings.EqualFold(strings.TrimSpace(r.AccessMode), "internet") {
				fullServers = append(fullServers, r)
			}
		}
		for _, hr := range hubRules {
			renderHubFilterRules(&b, hr, fullServers)
		}
		b.WriteString("    fi\n")

		b.WriteString("    if [ -z \"$table\" ] || [ \"$table\" = \"nat\" ]; then\n")
		for _, r := range rules {
			netCIDR, gwIP := normalizeSubnet(r.Subnet)
			dnsIP, dnsPort := resolveDNSTarget(r.DNSTarget, gwIP)
			doIntercept := r.DNSIntercept == nil || *r.DNSIntercept
			tag := "KEENLOOM_" + sanitizeTag(r.ID)
			// Сбрасываем старые PREROUTING DNAT этого инстанса (на случай смены DNS-сервера или выключения перехвата).
			if r.KernelIface != "" {
				fmt.Fprintf(&b, "        flush_tag_chain nat PREROUTING %s\n", tag)
			}
			// DNS Hijack (:53 -> Bridge0 / выбранный SmartDNS / шлюз роутера):
			// мобильные клиенты (Tele2/МТС/Билайн) шлют DNS на операторские IP, которые отвечают REFUSED с домашнего WAN.
			if doIntercept && r.KernelIface != "" && dnsIP != "" && dnsPort != "" {
				if dnsIP == "127.0.0.1" {
					fmt.Fprintf(&b, "        echo 1 > /proc/sys/net/ipv4/conf/%s/route_localnet 2>/dev/null || true\n", r.KernelIface)
				}
				fmt.Fprintf(&b, "        ensure_top_rule nat PREROUTING -i %s -p udp --dport 53 -m comment --comment %s -j DNAT --to-destination %s:%s\n", r.KernelIface, tag, dnsIP, dnsPort)
				fmt.Fprintf(&b, "        ensure_top_rule nat PREROUTING -i %s -p tcp --dport 53 -m comment --comment %s -j DNAT --to-destination %s:%s\n", r.KernelIface, tag, dnsIP, dnsPort)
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
		for _, hr := range hubRules {
			renderHubNATRules(&b, hr, fullServers)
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
		for _, hr := range hubRules {
			if hr.KernelIface == "" {
				continue
			}
			tag := "KEENLOOM_HUB_" + sanitizeTag(hr.ID)
			fmt.Fprintf(&b, "        flush_tag_chain mangle FORWARD %s\n", tag)
			fmt.Fprintf(&b, "        ensure_top_rule mangle FORWARD -i %s -p tcp --tcp-flags SYN,RST SYN -m comment --comment %s -j TCPMSS --clamp-mss-to-pmtu\n", hr.KernelIface, tag)
			fmt.Fprintf(&b, "        ensure_top_rule mangle FORWARD -o %s -p tcp --tcp-flags SYN,RST SYN -m comment --comment %s -j TCPMSS --clamp-mss-to-pmtu\n", hr.KernelIface, tag)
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

func renderHubFilterRules(b *bytes.Buffer, hr HubFirewallRule, fullServers []ServerFirewallRule) {
	tag := "KEENLOOM_HUB_" + sanitizeTag(hr.ID)
	fmt.Fprintf(b, "        flush_tag_chain filter INPUT %s\n", tag)
	fmt.Fprintf(b, "        flush_tag_chain filter FORWARD %s\n", tag)

	if hr.UDPPort > 0 {
		fmt.Fprintf(b, "        ensure_top_rule filter INPUT -p udp --dport %d -m comment --comment %s -j ACCEPT\n", hr.UDPPort, tag)
	}
	for _, ep := range hr.ExtraUDPPorts {
		if ep > 0 && ep != hr.UDPPort {
			fmt.Fprintf(b, "        ensure_top_rule filter INPUT -p udp --dport %d -m comment --comment %s -j ACCEPT\n", ep, tag)
		}
	}
	if hr.TCPPort > 0 {
		fmt.Fprintf(b, "        ensure_top_rule filter INPUT -p tcp --dport %d -m comment --comment %s -j ACCEPT\n", hr.TCPPort, tag)
	}
	if hr.KernelIface == "" {
		return
	}
	if hr.ControlPort > 0 {
		fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -p tcp --dport %d -m comment --comment %s -j ACCEPT\n", hr.KernelIface, hr.ControlPort, tag)
	}
	for _, ap := range hr.AdminPorts {
		if ap > 0 {
			fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -p tcp --dport %d -m comment --comment %s -j ACCEPT\n", hr.KernelIface, ap, tag)
		}
	}
	if hr.PortalIP != "" && hr.PortalListenPort > 0 {
		fmt.Fprintf(b, "        ensure_top_rule filter INPUT -m conntrack --ctstate DNAT -p tcp --dport %d -m comment --comment %s -j ACCEPT\n", hr.PortalListenPort, tag)
	}

	// Порядок LIFO: сначала терминальный REJECT, выше — ESTABLISHED,RELATED и разрешённые пары подсетей.
	if strings.EqualFold(hr.Role, "hub") {
		fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -o %s -m comment --comment %s -j REJECT\n", hr.KernelIface, tag)
		fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -m comment --comment %s -j REJECT\n", hr.KernelIface, tag)
		fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -o %s -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment %s -j ACCEPT\n", hr.KernelIface, tag)
		fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment %s -j ACCEPT\n", hr.KernelIface, tag)

		// Доступ из любой локальной сети Хаба к служебным IP узлов (10.100.0.X) для удалённого администрирования
		// (работает даже если LocalSubnets не выбраны и при совпадающих подсетях 192.168.1.0/24).
		if hubNet, _ := normalizeSubnet(hr.HubSubnet); hubNet != "" {
			fmt.Fprintf(b, "        ensure_top_rule filter FORWARD ! -i %s -d %s -o %s -m comment --comment %s -j ACCEPT\n", hr.KernelIface, hubNet, hr.KernelIface, tag)
		}

		// Гранулярные правила по профилю каждого узла.
		for _, p := range hr.ForwardPeers {
			prof := strings.ToLower(strings.TrimSpace(p.Profile))
			if prof != "hub_to_spoke" && prof != "bidirectional" {
				continue
			}
			peerTunIP := parseValidIPv4(p.TunnelIP)
			for _, loc := range hr.LocalSubnets {
				locNet, _ := normalizeSubnet(loc)
				if locNet == "" {
					continue
				}
				if prof == "bidirectional" && peerTunIP != "" {
					// Разрешаем трафик с туннельного IP самого узла (включая маскарадных клиентов VK TURN на узле) в LAN Хаба.
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 -d %s -m comment --comment %s -j ACCEPT\n", hr.KernelIface, peerTunIP, locNet, tag)
				}
				for _, rem := range p.Subnets {
					remNet, _ := normalizeSubnet(rem)
					if remNet == "" {
						continue
					}
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -s %s -d %s -o %s -m comment --comment %s -j ACCEPT\n", locNet, remNet, hr.KernelIface, tag)
					if prof == "bidirectional" {
						fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s -d %s -m comment --comment %s -j ACCEPT\n", hr.KernelIface, remNet, locNet, tag)
					}
				}
			}
			// Клиенты локальных серверов VK TURN с режимом «Интернет + LAN» (full) получают тот же доступ к подсетям узлов, что и LAN Хаба.
			for _, srv := range fullServers {
				for _, rem := range p.Subnets {
					remNet, _ := normalizeSubnet(rem)
					if remNet == "" {
						continue
					}
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -d %s -o %s -m comment --comment %s -j ACCEPT\n", srv.KernelIface, remNet, hr.KernelIface, tag)
				}
			}
		}

		// Spoke-to-Spoke между узлами с включённым флагом AllowSpokeToSpoke.
		if hr.AllowSpokeToSpoke {
			type s2sPeer struct {
				tunIP   string
				subnets []string
			}
			var s2sPeers []s2sPeer
			for _, p := range hr.ForwardPeers {
				if !p.AllowSpokeToSpoke || strings.ToLower(strings.TrimSpace(p.Profile)) != "bidirectional" {
					continue
				}
				var subs []string
				for _, s := range p.Subnets {
					if sn, _ := normalizeSubnet(s); sn != "" {
						subs = append(subs, sn)
					}
				}
				s2sPeers = append(s2sPeers, s2sPeer{tunIP: parseValidIPv4(p.TunnelIP), subnets: subs})
			}
			for i := range s2sPeers {
				for j := range s2sPeers {
					if i == j {
						continue
					}
					for _, dst := range s2sPeers[j].subnets {
						for _, src := range s2sPeers[i].subnets {
							fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -o %s -s %s -d %s -m comment --comment %s -j ACCEPT\n",
								hr.KernelIface, hr.KernelIface, src, dst, tag)
						}
						if s2sPeers[i].tunIP != "" {
							fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -o %s -s %s/32 -d %s -m comment --comment %s -j ACCEPT\n",
								hr.KernelIface, hr.KernelIface, s2sPeers[i].tunIP, dst, tag)
						}
					}
				}
			}
		}

		// Правила доступа для клиентских устройств (телефон / ПК).
		hubNet, _ := normalizeSubnet(hr.HubSubnet)
		for _, cp := range hr.ClientPeers {
			clientIP := parseValidIPv4(cp.TunnelIP)
			if clientIP == "" {
				continue
			}
			if cp.AllowInternet {
				fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 ! -o %s -m comment --comment %s -j ACCEPT\n",
					hr.KernelIface, clientIP, hr.KernelIface, tag)
				if cp.InternetOnly {
					// Порядок LIFO: REJECT вставляется ВЫШЕ общего ACCEPT, блокируя доступ к LAN Хаба и частным сетям.
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 -d 192.168.0.0/16 -m comment --comment %s -j REJECT\n",
						hr.KernelIface, clientIP, tag)
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 -d 172.16.0.0/12 -m comment --comment %s -j REJECT\n",
						hr.KernelIface, clientIP, tag)
					for _, loc := range hr.LocalSubnets {
						if locNet, _ := normalizeSubnet(loc); locNet != "" {
							fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 -d %s -m comment --comment %s -j REJECT\n",
								hr.KernelIface, clientIP, locNet, tag)
						}
					}
					// Блокируем INPUT с устройства на сам роутер, оставляя только DNS (:53 и DNAT от FIRC_DNSOR),
					// при этом явно блокируем порт портала (PortalListenPort), чтобы REDIRECT :80 -> ListenPort не открывал портал.
					fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -s %s/32 -m comment --comment %s -j REJECT\n",
						hr.KernelIface, clientIP, tag)
					fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -s %s/32 -m conntrack --ctstate DNAT -m comment --comment %s -j ACCEPT\n",
						hr.KernelIface, clientIP, tag)
					if hr.PortalListenPort > 0 {
						fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -s %s/32 -p tcp --dport %d -m comment --comment %s -j REJECT\n",
							hr.KernelIface, clientIP, hr.PortalListenPort, tag)
					}
					fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -s %s/32 -p tcp --dport 53 -m comment --comment %s -j ACCEPT\n",
						hr.KernelIface, clientIP, tag)
					fmt.Fprintf(b, "        ensure_top_rule filter INPUT -i %s -s %s/32 -p udp --dport 53 -m comment --comment %s -j ACCEPT\n",
						hr.KernelIface, clientIP, tag)
				}
			} else if cp.AllowHubLAN {
				for _, loc := range hr.LocalSubnets {
					if locNet, _ := normalizeSubnet(loc); locNet != "" {
						fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -s %s/32 -d %s -m comment --comment %s -j ACCEPT\n",
							hr.KernelIface, clientIP, locNet, tag)
					}
				}
			}
			if cp.AllowNodes && hubNet != "" {
				fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -o %s -s %s/32 -d %s -m comment --comment %s -j ACCEPT\n",
					hr.KernelIface, hr.KernelIface, clientIP, hubNet, tag)
			}
			for _, rem := range cp.RemoteSubnets {
				if remNet, _ := normalizeSubnet(rem); remNet != "" {
					fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -o %s -s %s/32 -d %s -m comment --comment %s -j ACCEPT\n",
						hr.KernelIface, hr.KernelIface, clientIP, remNet, tag)
				}
			}
		}
		return
	}

	// Роль "spoke" (удалённый роутер).
	fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -m comment --comment %s -j REJECT\n", hr.KernelIface, tag)
	fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -o %s -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment %s -j ACCEPT\n", hr.KernelIface, tag)
	fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -m conntrack --ctstate ESTABLISHED,RELATED -m comment --comment %s -j ACCEPT\n", hr.KernelIface, tag)
	if hr.AllowHubToSpoke {
		for _, loc := range hr.LocalSubnets {
			if locNet, _ := normalizeSubnet(loc); locNet != "" {
				fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -i %s -d %s -m comment --comment %s -j ACCEPT\n", hr.KernelIface, locNet, tag)
			}
		}
	}
	if hr.AllowSpokeToHub {
		for _, loc := range hr.LocalSubnets {
			if locNet, _ := normalizeSubnet(loc); locNet != "" {
				fmt.Fprintf(b, "        ensure_top_rule filter FORWARD -o %s -s %s -m comment --comment %s -j ACCEPT\n", hr.KernelIface, locNet, tag)
			}
		}
	}
}

func renderHubNATRules(b *bytes.Buffer, hr HubFirewallRule, fullServers []ServerFirewallRule) {
	if hr.KernelIface == "" {
		return
	}
	tag := "KEENLOOM_HUB_" + sanitizeTag(hr.ID)
	fmt.Fprintf(b, "        flush_tag_chain nat PREROUTING %s\n", tag)
	fmt.Fprintf(b, "        flush_tag_chain nat POSTROUTING %s\n", tag)
	for _, loc := range hr.LocalSubnets {
		locNet, _ := normalizeSubnet(loc)
		if locNet == "" {
			continue
		}
		for _, rem := range hr.RemoteSubnets {
			remNet, _ := normalizeSubnet(rem)
			if remNet == "" || remNet == locNet {
				continue
			}
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s -d %s -o %s -m comment --comment %s -j RETURN\n", locNet, remNet, hr.KernelIface, tag)
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s -d %s -m comment --comment %s -j RETURN\n", remNet, locNet, tag)
		}
	}
	// На Хабе: для виртуальных подсетей 1:1 (совпадающие LAN) и одностороннего режима hub_to_spoke
	// маскарадим в туннельный IP Хаба, чтобы ответ гарантированно вернулся через WireGuard.
	for _, mCIDR := range hr.MasqueradeToCIDRs {
		if mNet, _ := normalizeSubnet(mCIDR); mNet != "" {
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -d %s -o %s -m comment --comment %s -j MASQUERADE\n", mNet, hr.KernelIface, tag)
		}
	}
	// Ядерный 1:1 NETMAP между виртуальной подсетью (10.100.X.0/24) и реальной LAN (192.168.1.0/24).
	// На Узле нужны оба направления (PREROUTING + POSTROUTING), а на Хабе — только PREROUTING
	// (чтобы не ломать прямой source IP для узлов с неконфликтующими подсетями; для конфликтующих узлов выше стоит MASQUERADE).
	realNet, _ := normalizeSubnet(hr.NetmapRealCIDR)
	virtNet, _ := normalizeSubnet(hr.NetmapVirtualCIDR)
	if realNet != "" && virtNet != "" {
		fmt.Fprintf(b, "        ensure_top_rule nat PREROUTING -i %s -d %s -m comment --comment %s -j NETMAP --to %s\n", hr.KernelIface, virtNet, tag, realNet)
		if !strings.EqualFold(hr.Role, "hub") {
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -o %s -s %s -m comment --comment %s -j NETMAP --to %s\n", hr.KernelIface, realNet, tag, virtNet)
		}
	}
	// Трафик клиентских устройств (телефон / ПК): маскарадим при выходе в LAN/WAN и к удалённым узлам,
	// чтобы домашние устройства (с локальным фаерволом) и узлы (без 10.100.0.X в AllowedIPs) всегда отвечали.
	if strings.EqualFold(hr.Role, "hub") {
		for _, cp := range hr.ClientPeers {
			clientIP := parseValidIPv4(cp.TunnelIP)
			if clientIP == "" {
				continue
			}
			if cp.AllowInternet {
				fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s/32 ! -o %s -m comment --comment %s -j MASQUERADE\n",
					clientIP, hr.KernelIface, tag)
			} else if cp.AllowHubLAN {
				for _, loc := range hr.LocalSubnets {
					if locNet, _ := normalizeSubnet(loc); locNet != "" {
						fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s/32 -d %s -m comment --comment %s -j MASQUERADE\n",
							clientIP, locNet, tag)
					}
				}
			}
			for _, rem := range cp.RemoteSubnets {
				if remNet, _ := normalizeSubnet(rem); remNet != "" {
					fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s/32 -d %s -o %s -m comment --comment %s -j MASQUERADE\n",
						clientIP, remNet, hr.KernelIface, tag)
				}
			}
		}
	}
	// Клиенты локальных серверов VK TURN с режимом «Интернет + LAN» (full):
	// маскарадим их трафик, уходящий в туннель Хаба/Узла (даже если у сервера задана отдельная политика NATOutIface),
	// чтобы удалённые узлы и Хаб всегда возвращали ответы через WireGuard.
	for _, srv := range fullServers {
		if srvNet, _ := normalizeSubnet(srv.Subnet); srvNet != "" {
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s -o %s -m comment --comment %s -j MASQUERADE\n", srvNet, hr.KernelIface, tag)
		}
	}
	// На Хабе: при Spoke-to-Spoke маскарадим трафик от туннельных IP узлов (включая их VK TURN клиентов) к подсетям других узлов.
	if strings.EqualFold(hr.Role, "hub") && hr.AllowSpokeToSpoke {
		for _, p := range hr.ForwardPeers {
			if !p.AllowSpokeToSpoke || strings.ToLower(strings.TrimSpace(p.Profile)) != "bidirectional" {
				continue
			}
			tunIP := parseValidIPv4(p.TunnelIP)
			if tunIP == "" {
				continue
			}
			fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -s %s/32 -o %s -m comment --comment %s -j MASQUERADE\n", tunIP, hr.KernelIface, tag)
		}
	}
	// Редирект порта 80 на служебном IP портала (например 10.100.0.254:80 -> ListenPort),
	// чтобы http://hub.keenloom.net и http://10.100.0.254 открывали Портал без указания порта и без конфликта с KeeneticOS на .1:80.
	if strings.EqualFold(hr.Role, "hub") && hr.PortalListenPort > 0 {
		if pIP := parseValidIPv4(hr.PortalIP); pIP != "" {
			fmt.Fprintf(b, "        ensure_top_rule nat PREROUTING -d %s/32 -p tcp --dport 80 -m comment --comment %s -j REDIRECT --to-ports %d\n",
				pIP, tag, hr.PortalListenPort)
		}
	}
	// Трафик к служебным туннельным IP (10.100.0.X на Хабе / 10.100.0.1 на Узле) всегда маскарадим
	// в собственный туннельный IP интерфейса (LIFO: вставляется самым верхним в POSTROUTING),
	// чтобы доступ к Keenetic/keenloom/SSH работал и в режиме admin_only/hub_to_spoke, и при совпадающих LAN 192.168.1.0/24.
	if hubNet, _ := normalizeSubnet(hr.HubSubnet); hubNet != "" {
		fmt.Fprintf(b, "        ensure_top_rule nat POSTROUTING -d %s -o %s -m comment --comment %s -j MASQUERADE\n", hubNet, hr.KernelIface, tag)
	}
}

// ApplyNetfilterHook записывает 85-keenloom.sh и запускает его с 3 ретраями на xtables lock.
func ApplyNetfilterHook(hookPath, lockFile string, rules []ServerFirewallRule) error {
	return ApplyNetfilterHookAll(hookPath, lockFile, rules, nil)
}

// ApplyNetfilterHookAll записывает общий 85-keenloom.sh для серверных правил и правил Хаба.
func ApplyNetfilterHookAll(hookPath, lockFile string, rules []ServerFirewallRule, hubRules []HubFirewallRule) error {
	if hookPath == "" {
		hookPath = DefaultNetfilterHook
	}
	if hookPath == DefaultNetfilterHook {
		_ = os.Remove(legacyNetfilterHook)
	}
	script := RenderNetfilterHookAll(rules, hubRules, lockFile)
	if err := config.WriteFileAtomicIfChanged(hookPath, []byte(script), 0o755); err != nil {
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

// FlushAllKeenloomRules удаляет все активные правила iptables с комментарием KEENLOOM_*
// из filter/nat/mangle (вызывается при opkg remove / -cleanup перед удалением 85-keenloom.sh).
func FlushAllKeenloomRules() {
	if runtime.GOOS != "linux" {
		return
	}
	script := `
flush_prefix() {
    t="$1"; c="$2"
    iptables-save -t "$t" 2>/dev/null | grep -E "^-A ${c} .*--comment \"?KEENLOOM_" | while IFS= read -r line; do
        args=$(printf '%s\n' "$line" | sed "s/^-A ${c} //")
        eval "iptables -w 5 -t \"$t\" -D \"$c\" $args" 2>/dev/null || true
    done
}
flush_prefix filter INPUT
flush_prefix filter FORWARD
flush_prefix nat PREROUTING
flush_prefix nat POSTROUTING
flush_prefix mangle FORWARD
`
	_ = exec.Command("/bin/sh", "-c", script).Run()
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

func parseValidIPv4(raw string) string {
	ip := net.ParseIP(strings.TrimSpace(raw)).To4()
	if ip == nil {
		return ""
	}
	return ip.String()
}
