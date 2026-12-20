package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

type object = map[string]any

func outbound(id string, p profile) (object, error) {
	if p.normalize() != nil {
		return nil, errors.New("проверьте ссылку сервера")
	}
	o := object{"type": "vless", "tag": id, "server": p.Address, "server_port": p.Port, "uuid": p.User}
	if p.Flow != "" {
		o["flow"] = p.Flow
	}
	if p.Security != "none" {
		tls := object{"enabled": true, "server_name": p.SNI}
		if p.ALPN != "" {
			tls["alpn"] = strings.Split(p.ALPN, ",")
		}
		fp := p.Fingerprint
		if p.Security == "reality" {
			tls["reality"] = object{"enabled": true, "public_key": p.PublicKey, "short_id": p.ShortID}
			if fp == "" {
				fp = "chrome"
			}
		}
		if fp != "" {
			tls["utls"] = object{"enabled": true, "fingerprint": fp}
		}
		o["tls"] = tls
	}
	if p.Transport == "xhttp" {
		tr := object{"type": "xhttp", "path": p.Path, "host": p.Host, "mode": p.Mode}
		if len(p.Extra) > 0 {
			var x struct {
				XPaddingBytes             string
				NoGRPCHeader, NoSSEHeader bool
			}
			if json.Unmarshal(p.Extra, &x) != nil {
				return nil, invalidProfile
			}
			tr["x_padding_bytes"] = x.XPaddingBytes
			tr["no_grpc_header"] = x.NoGRPCHeader
			tr["no_sse_header"] = x.NoSSEHeader
		}
		o["transport"] = tr
	}
	return o, nil
}

type destination struct{ exact, suffix, cidr []string }

func (d *destination) add(m matcher) {
	for n := range m.domains {
		if m.subdomains {
			d.suffix = append(d.suffix, n)
		} else {
			d.exact = append(d.exact, n)
		}
	}
	for n := range m.suffixes {
		d.suffix = append(d.suffix, "."+n)
	}
	for _, p := range m.prefixes {
		d.cidr = append(d.cidr, p.String())
	}
}
func (d destination) fields() object {
	r := object{}
	for k, v := range map[string][]string{"domain": d.exact, "domain_suffix": d.suffix, "ip_cidr": d.cidr} {
		if len(v) > 0 {
			slices.Sort(v)
			r[k] = slices.Compact(v)
		}
	}
	return r
}
func tag(v string) string {
	if v == "direct" {
		return v
	}
	return "vpn-" + v
}
func target(rule object, via string) object {
	if via == "block" {
		rule["action"] = "reject"
	} else {
		rule["action"] = "route"
		rule["outbound"] = tag(via)
	}
	return rule
}

type policy struct {
	strict, wide, dual bool
	mac                string
	pool4, pool6       string
	config             []byte
}

func (in *runtimeInputs) render(client string, dual bool, gen int, cache string) (policy, error) {
	p := in.plan
	c := policy{dual: dual, mac: client, pool4: fmt.Sprintf("198.%d.%d.0/24", 18+gen/256, gen%256), pool6: fmt.Sprintf("fdfe:53:%x::/64", gen)}
	fail := func(s string) (policy, error) { return policy{}, errors.New(s) }
	out := []object{{"type": "direct", "tag": "direct"}}
	used := map[string]bool{}
	add := func(id string) error {
		if used[id] {
			return nil
		}
		o, e := outbound(tag(id), in.profiles[id])
		if e != nil {
			return e
		}
		out = append(out, o)
		used[id] = true
		return nil
	}
	ensure := func(x Exit) error {
		if x.Backup != "" || x.AllowDirect {
			return errors.New("снимите резерв и прямой выход при сбое перед применением")
		}
		if x.Via == "direct" || x.Via == "block" || used[x.Via] {
			return nil
		}
		if g, ok := p.groups[x.Via]; ok {
			ids := g.Members
			if g.Selected != "" {
				ids = []string{g.Selected}
			}
			members := []string{}
			for _, id := range ids {
				if e := add(id); e != nil {
					return e
				}
				members = append(members, tag(id))
			}
			out = append(out, object{"type": "selector", "tag": tag(g.ID), "outbounds": members})
			used[g.ID] = true
			return nil
		}
		return add(x.Via)
	}
	if p.fallback.Via != "direct" {
		return fail("выберите прямой маршрут по умолчанию и задайте VPN правилом")
	}
	routes := []object{{"inbound": []string{"dns4", "dns6"}, "action": "hijack-dns"}}
	if !dual {
		routes[0]["inbound"] = []string{"dns4"}
	}
	var fake, excluded destination
	excluded.add(p.exceptions)
	if ex := excluded.fields(); len(ex) > 0 {
		routes = append(routes, target(ex, "direct"))
	}
	count := 0
	for _, r := range p.rules {
		if r.Scope == "device" && r.device.MAC != "" && r.device.MAC != client {
			continue
		}
		if r.Scope != "all" && !(r.Scope == "device" && r.device.MAC == client) {
			return fail("для применения выберите устройство по MAC или общее правило")
		}
		if r.DNS == "real" {
			return fail("для применения выберите автоматическое определение сайта")
		}
		if e := ensure(r.Exit); e != nil {
			return c, e
		}
		var dst destination
		dst.add(r.extra)
		for _, id := range r.Lists {
			dst.add(p.lists[id])
		}
		if len(dst.cidr) > 0 || r.AllSites {
			c.wide = true
		}
		fake.exact = append(fake.exact, dst.exact...)
		fake.suffix = append(fake.suffix, dst.suffix...)
		match := dst.fields()
		if r.Protocol != "" {
			match["network"] = r.Protocol
		}
		if len(r.Ports) > 0 {
			var ports []string
			for _, v := range r.Ports {
				ports = append(ports, fmt.Sprintf("%d:%d", v.From, v.To))
			}
			match["port_range"] = ports
		}
		var except destination
		except.add(r.except)
		if ex := except.fields(); len(ex) > 0 {
			ex["invert"] = true
			if len(match) == 0 {
				match = ex
			} else {
				match = object{"type": "logical", "mode": "and", "rules": []object{match, ex}}
			}
		}
		if r.AllSites && r.Via != "direct" {
			if count != 0 || len(match) > 0 || len(excluded.fields()) != 0 {
				return fail("для обязательного VPN оставьте одно правило без исключений")
			}
			c.strict = true
		}
		if c.strict && count > 0 {
			return fail("для обязательного VPN оставьте одно правило")
		}
		if len(match) == 0 {
			match["network"] = []string{"tcp", "udp"}
		}
		routes = append(routes, target(match, r.Via))
		count++
	}
	if count == 0 {
		return fail("добавьте правило для выбранного устройства")
	}
	fakeDNS := object{"type": "fakeip", "tag": "fake", "inet4_range": c.pool4}
	var listeners []object
	for i, addr := range []string{"0.0.0.0", "::"} {
		if i == 1 && !dual {
			break
		}
		base := 36530 + i*3
		suffix := strconv.Itoa(4 + 2*i)
		for j, kind := range []string{"direct", "redirect", "tproxy"} {
			item := object{"type": kind, "tag": []string{"dns", "tcp", "udp"}[j] + suffix, "listen": addr, "listen_port": base + j}
			if j == 2 {
				item["network"] = "udp"
			}
			listeners = append(listeners, item)
		}
	}
	q := []string{"A"}
	if dual {
		fakeDNS["inet6_range"] = c.pool6
		q = append(q, "AAAA")
	}
	dns := object{"servers": []object{{"type": "udp", "tag": "real", "server": "127.0.0.1", "server_port": 53}, fakeDNS}, "final": "real"}
	if names := fake.fields(); len(names) > 0 || c.strict {
		if c.strict {
			names["inbound"] = routes[0]["inbound"]
		}
		names["query_type"] = q
		names["action"] = "route"
		names["server"] = "fake"
		dns["rules"] = []object{names}
	}
	if !dual {
		for _, r := range routes {
			if v, ok := r["ip_cidr"].([]string); ok {
				for _, s := range v {
					a, _ := netip.ParsePrefix(s)
					if a.Addr().Is6() {
						return fail("для этой сети требуется IPv6")
					}
				}
			}
		}
	}
	cfg := object{"log": object{"disabled": true}, "experimental": object{"cache_file": object{"enabled": true, "path": cache, "store_fakeip": true}},
		"inbounds": listeners, "outbounds": out, "dns": dns, "route": object{"default_domain_resolver": "real", "rules": routes, "final": "direct"}}
	var e error
	c.config, e = json.Marshal(cfg)
	return c, e
}
