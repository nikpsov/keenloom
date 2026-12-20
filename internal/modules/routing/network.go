package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

// Commands never pass through a shell. Only a normalized hardware address and
// fixed chain names, numeric ports and prefixes are used in firewall arguments.
type netChange struct{ add, del string }
type network []netChange

func protectSwitch(s *session) (network, error) {
	var barrier network
	if s != nil && s.strict {
		for i, bin := range []string{"iptables", "ip6tables"} {
			if i == 1 && !s.dual {
				continue
			}
			barrier.insert(bin, "filter", "FORWARD", "-m mac --mac-source "+s.mac+" -m comment --comment kl-vpn-switch -j DROP")
		}
	}
	return barrier, barrier.install()
}

func command(line string) (string, error) {
	args := strings.Fields(line)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, args[0], args[1:]...).Output()
	return string(b), err
}

func (n *network) insert(bin, table, chain, rule string) {
	prefix := bin + " -t " + table
	*n = append(*n, netChange{prefix + " -I " + chain + " 1 " + rule, prefix + " -D " + chain + " " + rule})
}
func (n *network) path(base, rule string) {
	*n = append(*n, netChange{base + " add " + rule, base + " del " + rule})
}
func (n network) remove() error {
	var result error
	for i := len(n) - 1; i >= 0; i-- {
		if _, err := command(n[i].del); err != nil {
			result = errors.New("не все правила удалось снять, проверьте состояние сети")
		}
	}
	return result
}
func (n network) install() error {
	for i, c := range n {
		if _, err := command(c.add); err != nil {
			return errors.Join(fmt.Errorf("роутер не принял правило %s", c.add), n[:i].remove())
		}
	}
	return nil
}

func preflight(dual bool) error {
	families := []string{"-4"}
	if dual {
		families = append(families, "-6")
	}
	for _, family := range families {
		rules, e := command("ip " + family + " rule show")
		if e != nil || strings.Contains(rules, "lookup 18353") || strings.Contains(rules, "fwmark 0x4b53") || hasPriority(rules, "83:") {
			return errors.New("проверьте ip-full и занятость таблицы 18353 или приоритета 83")
		}
		routes, e := command("ip " + family + " route show table all")
		if e != nil || strings.Contains(routes, "table 18353") {
			return errors.New("нет доступа к маршрутам или таблица 18353 уже занята")
		}
	}
	return nil
}

const hook = "/opt/etc/ndm/netfilter.d/86-keenloom-routing.sh"

// NDMS rebuilds one table at a time. Only replay fixed firewall operations,
// never ip rules, arbitrary names or subscription fields.
func (s *session) armHook() error {
	if !strings.HasPrefix(s.file, "/var/run/keenloom/routing/") {
		return nil
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\nPATH=/opt/sbin:/opt/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	fmt.Fprintf(&b, "[ -f %s ] || exit 0\n", s.file)
	for _, ops := range []network{s.guard, s.paths} {
		for _, op := range ops {
			f := strings.Fields(op.add)
			if f[0] == "ip" {
				continue
			}
			check := strings.Replace(op.add, " -N ", " -S ", 1)
			if f[3] == "-I" {
				check = strings.Join(append([]string{f[0], "-t", f[2], "-C", f[4]}, f[6:]...), " ")
			}
			fmt.Fprintf(&b, "if [ \"${type:-%s}\" = %s ] && [ \"${table:-%s}\" = %s ] && [ -f %s ]; then\n  %s >/dev/null 2>&1 || %s\nfi\n", f[0], f[0], f[2], f[2], s.file, check, op.add)
		}
	}
	return config.WriteFileAtomic(hook, []byte(b.String()), 0755)
}
func hasPriority(rules, key string) bool {
	for _, line := range strings.Split(rules, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), key) {
			return true
		}
	}
	return false
}
func ipv6Enabled() bool {
	b, e := os.ReadFile("/proc/sys/net/ipv6/conf/all/disable_ipv6")
	if e == nil {
		return strings.TrimSpace(string(b)) != "1"
	}
	_, e = os.Stat("/proc/net/if_inet6")
	return e == nil
}

func (p policy) rules() (protect, capture network) {
	for i, bin := range []string{"iptables", "ip6tables"} {
		if i == 1 && !p.dual {
			break
		}
		family, pool, anyIP := "-4", p.pool4, "0.0.0.0/0"
		if i == 1 {
			family, pool, anyIP = "-6", p.pool6, "::/0"
		}
		base := 36530 + i*3
		who := "-m mac --mac-source " + p.mac + " "
		// A forwarded packet was not delivered to the local proxy. Never forward a
		// fake destination or a packet belonging to a mandatory tunnel.
		dst := "-d 198.18.0.0/15 "
		if i == 1 {
			dst = "-d fdfe:53::/32 "
		}
		if p.strict {
			dst = ""
		}
		protect.insert(bin, "filter", "FORWARD", who+dst+"-m comment --comment kl-vpn-guard -j DROP")
		for _, proto := range []string{"tcp", "udp"} {
			local := fmt.Sprintf("-p %s --dport %d:%d -m comment --comment kl-vpn-listen ", proto, base, base+2)
			protect.insert(bin, "filter", "INPUT", local+"-j DROP")
			protect.insert(bin, "filter", "INPUT", who+local+"-j ACCEPT")
			protect.insert(bin, "filter", "INPUT", "-i lo "+local+"-j ACCEPT")
		}
		protect.insert(bin, "filter", "INPUT", who+"-p udp -m mark --mark 0x4b53 -j ACCEPT")
		capture.path("ip "+family+" route", "local "+anyIP+" dev lo table 18353")
		capture.path("ip "+family+" rule", "pref 83 fwmark 0x4b53 lookup 18353")
		for _, table := range []string{"nat", "mangle"} {
			prefix := bin + " -t " + table
			capture = append(capture, netChange{prefix + " -N KL_VPN", prefix + " -X KL_VPN"})
		}
		// Last insertion wins. DNS and LAN exceptions precede the general intercept.
		for _, proto := range []string{"tcp", "udp"} {
			table, action := "nat", fmt.Sprintf("REDIRECT --to-ports %d", base+1)
			if proto == "udp" {
				table = "mangle"
				action = fmt.Sprintf("TPROXY --on-port %d --tproxy-mark 0x4b53/0xffffffff", base+2)
			}
			match := "-p " + proto + " "
			if p.wide {
				capture.insert(bin, table, "KL_VPN", match+"-m addrtype --dst-type UNICAST -j "+action)
				if !p.strict {
					local := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"}
					if i == 1 {
						local = []string{"fc00::/7", "fe80::/10"}
					}
					for _, prefix := range local {
						capture.insert(bin, table, "KL_VPN", match+"-d "+prefix+" -j RETURN")
					}
				}
			}
			capture.insert(bin, table, "KL_VPN", match+"-d "+pool+" -j "+action)
			if proto == "udp" {
				capture.insert(bin, "mangle", "KL_VPN", match+"--dport 53 -j RETURN")
			}
			capture.insert(bin, "nat", "KL_VPN", match+fmt.Sprintf("--dport 53 -j REDIRECT --to-ports %d", base))
		}
		for _, table := range []string{"nat", "mangle"} {
			capture.insert(bin, table, "PREROUTING", who+"-j KL_VPN")
		}
	}
	return
}

type client struct {
	IP  string `json:"ip"`
	MAC string `json:"mac"`
}

func clients() []client {
	out := []client{}
	data, _ := os.ReadFile("/proc/net/arp")
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Fields(l)
		if len(f) != 6 || f[2] != "0x2" || !net.ParseIP(f[0]).IsPrivate() {
			continue
		}
		hw := mac(f[3])
		if hw != "" && hw != "00:00:00:00:00:00" {
			out = append(out, client{f[0], hw})
		}
	}
	return out
}
