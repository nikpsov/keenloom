package routing

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// IDs are opaque and supplied by the editor. Names never participate in routing.
type Object struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Device struct {
	Object
	IP  string `json:"ip,omitempty"`
	MAC string `json:"mac,omitempty"`
}

type Server struct {
	Object
	Source string `json:"source,omitempty"`
}

type Group struct {
	Object
	Members  []string `json:"members"`
	Selected string   `json:"selected,omitempty"`
}

type SiteList struct {
	Object
	Entries    []string `json:"entries"`
	Subdomains bool     `json:"subdomains,omitempty"`
}

type Exit struct {
	Via         string `json:"via"`
	Backup      string `json:"backup,omitempty"`
	AllowDirect bool   `json:"allowDirect,omitempty"`
}

type PortRange struct {
	From uint16 `json:"from"`
	To   uint16 `json:"to"`
}

type Rule struct {
	Object
	Exit
	Disabled bool        `json:"disabled,omitempty"`
	Scope    string      `json:"scope"`
	Value    string      `json:"value,omitempty"`
	Lists    []string    `json:"lists,omitempty"`
	AllSites bool        `json:"allSites,omitempty"`
	Extra    []string    `json:"extra,omitempty"`
	Except   []string    `json:"except,omitempty"`
	Ports    []PortRange `json:"ports,omitempty"`
	Protocol string      `json:"protocol,omitempty"`
	DNS      string      `json:"dns,omitempty"`
}

type Draft struct {
	Revision   uint64     `json:"revision"`
	Devices    []Device   `json:"devices,omitempty"`
	Sources    []Object   `json:"sources,omitempty"`
	Servers    []Server   `json:"servers,omitempty"`
	Groups     []Group    `json:"groups,omitempty"`
	Lists      []SiteList `json:"lists,omitempty"`
	Rules      []Rule     `json:"rules,omitempty"`
	Default    Exit       `json:"default"`
	Exceptions []string   `json:"exceptions,omitempty"`
}

type matcher struct {
	domains    map[string]bool
	suffixes   map[string]bool
	prefixes   []netip.Prefix
	subdomains bool
}

var idPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var labelPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func domain(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") || strings.Trim(s, "0123456789.") == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !labelPattern.MatchString(part) {
			return false
		}
	}
	return true
}

func addresses(entries []string, sub bool) (matcher, error) {
	m := matcher{subdomains: sub}
	for i, s := range entries {
		s = strings.ToLower(strings.TrimSpace(s))
		if a, e := netip.ParseAddr(s); e == nil && routingIP(a) {
			m.prefixes = append(m.prefixes, netip.PrefixFrom(a, a.BitLen()))
		} else if p, e := netip.ParsePrefix(s); e == nil && routingIP(p.Addr()) {
			m.prefixes = append(m.prefixes, p.Masked())
		} else if strings.HasPrefix(s, "*.") && domain(s[2:]) {
			if m.suffixes == nil {
				m.suffixes = make(map[string]bool)
			}
			m.suffixes[s[2:]] = true
		} else if domain(s) {
			if m.domains == nil {
				m.domains = make(map[string]bool)
			}
			m.domains[s] = true
		} else {
			return m, fmt.Errorf("проверьте адрес в строке %d", i+1)
		}
	}
	return m, nil
}

func (m matcher) matches(host string, ip netip.Addr) bool {
	if ip.IsValid() {
		for _, p := range m.prefixes {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	if m.domains[host] {
		return true
	}
	if !m.subdomains && len(m.suffixes) == 0 {
		return false
	}
	for {
		_, rest, ok := strings.Cut(host, ".")
		if !ok {
			return false
		}
		if m.suffixes[rest] || m.subdomains && m.domains[rest] {
			return true
		}
		host = rest
	}
}

type compiledRule struct {
	Rule
	network       netip.Prefix
	device        Device
	extra, except matcher
}

type Plan struct {
	rules      []compiledRule
	lists      map[string]matcher
	groups     map[string]Group
	fallback   Exit
	exceptions matcher
}

func mac(s string) string {
	a, e := net.ParseMAC(s)
	if e != nil || len(a) != 6 {
		return ""
	}
	return a.String()
}

// Compile resolves references once and keeps only active rules, in evaluation
// order. Validate disabled rules too so that re-enabling one is always safe.
func Compile(d Draft) (*Plan, error) {
	if _, err := listBudget(d.Lists); err != nil {
		return nil, err
	}
	if len(d.Rules) > 512 {
		return nil, errors.New("слишком много правил, допустимо до 512")
	}
	ids := map[string]string{"direct": "action", "block": "action"}
	add := func(o Object, kind string) error {
		if !idPattern.MatchString(o.ID) || ids[o.ID] != "" || strings.TrimSpace(o.Name) == "" || len(o.Name) > 256 || strings.Contains(o.Name, "://") {
			return errors.New("проверьте название и уникальность идентификатора объекта")
		}
		ids[o.ID] = kind
		return nil
	}
	p := &Plan{lists: map[string]matcher{}, groups: map[string]Group{}, fallback: d.Default}
	var err error
	if p.exceptions, err = addresses(d.Exceptions, false); err != nil {
		return nil, fmt.Errorf("исключения: %w", err)
	}
	devices := map[string]Device{}
	seen := map[string]bool{}
	for _, v := range d.Devices {
		if err = add(v.Object, "device"); err != nil {
			return nil, err
		}
		ip, _ := netip.ParseAddr(v.IP)
		if v.IP == "" && v.MAC == "" || v.IP != "" && (!routingIP(ip) || seen[ip.String()]) || v.MAC != "" && (mac(v.MAC) == "" || seen[mac(v.MAC)]) {
			return nil, fmt.Errorf("устройство %s: проверьте IP и MAC, включая повторы", v.ID)
		}
		v.MAC = mac(v.MAC)
		if ip.IsValid() {
			v.IP = ip.String()
			seen[v.IP] = true
		}
		seen[v.MAC] = true
		devices[v.ID] = v
	}
	for _, v := range d.Sources {
		if err = add(v, "source"); err != nil {
			return nil, err
		}
	}
	for _, v := range d.Servers {
		if err = add(v.Object, "server"); err != nil {
			return nil, err
		}
		if v.Source != "" && ids[v.Source] != "source" {
			return nil, fmt.Errorf("сервер %s: источник отсутствует", v.ID)
		}
	}
	for _, g := range d.Groups {
		if err = add(g.Object, "group"); err != nil {
			return nil, err
		}
		if len(g.Members) == 0 || g.Selected != "" && !slices.Contains(g.Members, g.Selected) {
			return nil, fmt.Errorf("группа %s: выберите сервер", g.ID)
		}
		for _, id := range g.Members {
			if ids[id] != "server" {
				return nil, fmt.Errorf("группа %s: сервер отсутствует", g.ID)
			}
		}
		g.Members = slices.Clone(g.Members)
		p.groups[g.ID] = g
	}
	for _, l := range d.Lists {
		if err = add(l.Object, "list"); err != nil {
			return nil, err
		}
		if len(l.Entries) == 0 {
			return nil, fmt.Errorf("список %s пуст", l.ID)
		}
		if p.lists[l.ID], err = addresses(l.Entries, l.Subdomains); err != nil {
			return nil, fmt.Errorf("список %s: %w", l.ID, err)
		}
	}
	output := func(id string) bool { return ids[id] == "server" || ids[id] == "group" }
	valid := func(x Exit) bool {
		if ids[x.Via] == "action" {
			return x.Backup == "" && !x.AllowDirect
		}
		return output(x.Via) && (x.Backup == "" || x.Backup != x.Via && output(x.Backup))
	}
	if !valid(d.Default) {
		return nil, errors.New("проверьте маршрут по умолчанию")
	}
	var levels [4][]compiledRule
	for _, r := range d.Rules {
		if err = add(r.Object, "rule"); err != nil {
			return nil, err
		}
		bad := func(reason string) error { return fmt.Errorf("правило %s: %s", r.ID, reason) }
		if !valid(r.Exit) {
			return nil, bad("проверьте основное и резервное подключения")
		}
		if r.AllSites == (len(r.Lists)+len(r.Extra) > 0) {
			return nil, bad("выберите адреса или весь интернет")
		}
		for _, id := range r.Lists {
			if ids[id] != "list" {
				return nil, bad("связанный список отсутствует")
			}
		}
		if r.Protocol != "" && r.Protocol != "tcp" && r.Protocol != "udp" {
			return nil, bad("неизвестный протокол")
		}
		if r.DNS != "" && r.DNS != "auto" && r.DNS != "fakeip" && r.DNS != "real" {
			return nil, bad("неизвестный режим DNS")
		}
		for _, v := range r.Ports {
			if v.From == 0 || v.To < v.From {
				return nil, bad("проверьте диапазон портов")
			}
		}
		r.Lists = slices.Clone(r.Lists)
		r.Ports = slices.Clone(r.Ports)
		c := compiledRule{Rule: r}
		if c.extra, err = addresses(r.Extra, false); err != nil {
			return nil, bad(err.Error())
		}
		if c.except, err = addresses(r.Except, false); err != nil {
			return nil, bad(err.Error())
		}
		c.Extra = nil
		c.Except = nil
		var level int
		switch r.Scope {
		case "device":
			c.device = devices[r.Value]
			if c.device.ID == "" {
				return nil, bad("устройство отсутствует")
			}
		case "network":
			level = 1
			c.network, err = netip.ParsePrefix(r.Value)
			if err != nil || !routingIP(c.network.Addr()) {
				return nil, bad("проверьте подсеть")
			}
		case "policy":
			level = 2
			if !idPattern.MatchString(r.Value) {
				return nil, bad("укажите политику Keenetic")
			}
		case "all":
			level = 3
			if r.Value != "" {
				return nil, bad("лишнее условие для всех устройств")
			}
		default:
			return nil, bad("выберите устройства")
		}
		if !r.Disabled {
			levels[level] = append(levels[level], c)
		}
	}
	for _, level := range levels {
		p.rules = append(p.rules, level...)
	}
	return p, nil
}

func routingIP(a netip.Addr) bool {
	return a.IsValid() && !a.Is4In6() && a.Zone() == ""
}
