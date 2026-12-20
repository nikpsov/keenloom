package routing

import (
	"errors"
	"net/netip"
	"strings"
)

type Health struct {
	Online  bool   `json:"online"`
	Latency uint32 `json:"latency"`
	UDP     bool   `json:"udp"`
}
type Query struct {
	Client   string            `json:"client"`
	MAC      string            `json:"mac,omitempty"`
	Policy   string            `json:"policy,omitempty"`
	Target   string            `json:"target"`
	Protocol string            `json:"protocol"`
	Port     uint16            `json:"port"`
	Servers  map[string]Health `json:"servers,omitempty"`
}
type Decision struct {
	Rule     string   `json:"rule,omitempty"`
	Shadowed []string `json:"shadowed,omitempty"`
	Route    string   `json:"route"`
	Reason   string   `json:"reason"`
	DNS      string   `json:"dns,omitempty"`
}

func (p *Plan) choose(id string, q Query) string {
	usable := func(id string) bool { h := q.Servers[id]; return h.Online && (q.Protocol != "udp" || h.UDP) }
	if g, ok := p.groups[id]; ok {
		if g.Selected != "" {
			if usable(g.Selected) {
				return g.Selected
			}
			return ""
		}
		best := ""
		for _, member := range g.Members {
			if usable(member) && (best == "" || q.Servers[member].Latency < q.Servers[best].Latency) {
				best = member
			}
		}
		return best
	}
	if id == "direct" || id == "block" || usable(id) {
		return id
	}
	return ""
}

func (p *Plan) match(r compiledRule, q Query, client, ip netip.Addr) bool {
	switch r.Scope {
	case "device":
		if r.device.MAC != "" {
			if r.device.MAC != q.MAC {
				return false
			}
		} else if client.String() != r.device.IP {
			return false
		}
	case "network":
		if !r.network.Contains(client) {
			return false
		}
	case "policy":
		if r.Value != q.Policy {
			return false
		}
	}
	if r.Protocol != "" && r.Protocol != q.Protocol {
		return false
	}
	portOK := len(r.Ports) == 0
	for _, v := range r.Ports {
		if v.From <= q.Port && q.Port <= v.To {
			portOK = true
			break
		}
	}
	if !portOK || r.except.matches(q.Target, ip) {
		return false
	}
	if r.AllSites || r.extra.matches(q.Target, ip) {
		return true
	}
	for _, id := range r.Lists {
		if p.lists[id].matches(q.Target, ip) {
			return true
		}
	}
	return false
}

// Forecast evaluates one flow against an immutable plan. No DNS or NDMS calls.
// An explicit hostname is never expanded to the shared addresses of a CDN.
func (p *Plan) Forecast(q Query) (Decision, error) {
	client, _ := netip.ParseAddr(q.Client)
	q.Target = strings.ToLower(strings.TrimSpace(q.Target))
	ip, _ := netip.ParseAddr(q.Target)
	if !routingIP(client) || (!routingIP(ip) && !domain(q.Target)) || q.Port == 0 || (q.Protocol != "tcp" && q.Protocol != "udp") || q.MAC != "" && mac(q.MAC) == "" {
		return Decision{}, errors.New("укажите IP устройства, сайт или IP, протокол и порт")
	}
	q.MAC = mac(q.MAC)
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return Decision{Route: "direct", Reason: "local"}, nil
	}
	if p.exceptions.matches(q.Target, ip) {
		return Decision{Route: "direct", Reason: "exception"}, nil
	}
	out := Decision{Reason: "default"}
	exit := p.fallback
	for _, r := range p.rules {
		if !p.match(r, q, client, ip) {
			continue
		}
		if out.Rule != "" {
			out.Shadowed = append(out.Shadowed, r.ID)
			continue
		}
		out.Rule = r.ID
		out.Reason = "match"
		exit = r.Exit
		out.DNS = r.DNS
	}
	if ip.IsValid() {
		out.DNS = ""
	} else if out.DNS == "" || out.DNS == "auto" {
		out.DNS = "real"
		if out.Rule != "" && exit.Via != "direct" && exit.Via != "block" {
			out.DNS = "fakeip"
		}
	}
	out.Route = p.choose(exit.Via, q)
	if out.Route == "" && exit.Backup != "" {
		out.Route = p.choose(exit.Backup, q)
		out.Reason = "backup"
	}
	if out.Route == "" {
		out.Reason = "unavailable"
		out.Route = "block"
		if exit.AllowDirect {
			out.Route = "direct"
			out.DNS = ""
			if !ip.IsValid() {
				out.DNS = "real"
			}
		}
	}
	return out, nil
}
