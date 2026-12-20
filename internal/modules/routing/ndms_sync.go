package routing

import (
	"context"
	"net"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
)

type SegmentInfo struct {
	ID          string `json:"id"`          // "Bridge0", "Bridge1"
	Description string `json:"description"` // "Home", "Guest"
	KernelIface string `json:"kernelIface"` // "br0", "br1"
	IP          string `json:"ip,omitempty"`
	CIDR        string `json:"cidr,omitempty"`
}

type RouterSnapshot struct {
	Devices    []DeviceInfo
	Policies   []PolicyInfo
	Segments   []SegmentInfo
	Interfaces []InterfaceTarget
	DenyMACs   []string
	RouterIPs  []string
	WANIPs     []string
	ServerTuns []string // серверные OpkgTun Keenloom (kl-ts // ...)
}

// NDMSReader читает устройства, политики, сегменты и интерфейсы Keenetic по RCI
// с сохранением последних подтверждённых меток политик при кратковременном сбое RCI.
type NDMSReader struct {
	rci   *ndms.Client
	opkg  *ndms.OpkgTunManager
	exits *exitreg.Registry

	mu             sync.RWMutex
	lastPolicyMark map[string]uint32
}

func NewNDMSReader(rci *ndms.Client, opkg *ndms.OpkgTunManager, exits *exitreg.Registry) *NDMSReader {
	return &NDMSReader{
		rci:            rci,
		opkg:           opkg,
		exits:          exits,
		lastPolicyMark: make(map[string]uint32),
	}
}

func (n *NDMSReader) Snapshot(ctx context.Context) RouterSnapshot {
	var snap RouterSnapshot

	policies := n.readPolicies(ctx)
	snap.Policies = policies
	policyNames := make(map[string]string, len(policies))
	for _, p := range policies {
		label := strings.TrimSpace(p.Description)
		if label == "" {
			label = p.ID
		}
		policyNames[p.ID] = label
	}

	snap.Devices, snap.DenyMACs = n.readDevices(ctx, policyNames)
	snap.Segments, snap.Interfaces, snap.WANIPs, snap.ServerTuns = n.readInterfaces(ctx)
	sort.Slice(snap.Interfaces, func(i, j int) bool { return snap.Interfaces[i].ID < snap.Interfaces[j].ID })
	snap.RouterIPs = collectLocalIPv4s()

	if len(snap.Segments) == 0 {
		snap.Segments = []SegmentInfo{{
			ID:          "Bridge0",
			Description: "Домашняя сеть",
			KernelIface: "br0",
		}}
	}
	return snap
}

func (n *NDMSReader) readPolicies(ctx context.Context) []PolicyInfo {
	if n.rci == nil {
		return nil
	}
	descMap := map[string]string{}
	ifacesMap := map[string][]string{}
	if n.opkg != nil {
		if rcPols, err := n.opkg.ListPolicies(ctx); err == nil {
			for _, p := range rcPols {
				descMap[p.ID] = p.Description
				ifacesMap[p.ID] = p.Interfaces
			}
		}
	}

	var runtimePols map[string]struct {
		Description string `json:"description"`
		Mark        string `json:"mark"`
	}
	rciErr := n.rci.Get(ctx, "/show/ip/policy", &runtimePols)

	n.mu.Lock()
	defer n.mu.Unlock()

	if rciErr != nil {
		// При временной ошибке RCI сохраняем последние подтверждённые метки (fail-safe).
		out := make([]PolicyInfo, 0, len(n.lastPolicyMark))
		for id, mark := range n.lastPolicyMark {
			desc := descMap[id]
			if desc == "" {
				desc = id
			}
			out = append(out, PolicyInfo{
				ID:          id,
				Description: desc,
				Mark:        mark,
				MarkHex:     formatMarkHex(mark),
				Interfaces:  ifacesMap[id],
			})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return out
	}

	// Успешный ответ RCI — обновляем карту подтверждённых меток.
	nextMarks := make(map[string]uint32, len(runtimePols))
	seen := make(map[string]bool, len(runtimePols))
	out := make([]PolicyInfo, 0, len(runtimePols))

	for id, rp := range runtimePols {
		seen[id] = true
		mark := parseHexMark(rp.Mark)
		if mark != 0 {
			nextMarks[id] = mark
		}
		desc := strings.TrimSpace(firstNonEmpty(descMap[id], rp.Description, id))
		out = append(out, PolicyInfo{
			ID:          id,
			Description: desc,
			Mark:        mark,
			MarkHex:     formatMarkHex(mark),
			Interfaces:  ifacesMap[id],
		})
	}
	for id, desc := range descMap {
		if seen[id] {
			continue
		}
		out = append(out, PolicyInfo{
			ID:          id,
			Description: firstNonEmpty(desc, id),
			Interfaces:  ifacesMap[id],
		})
	}
	n.lastPolicyMark = nextMarks
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (n *NDMSReader) readDevices(ctx context.Context, policyNames map[string]string) ([]DeviceInfo, []string) {
	arpByMAC := readProcARP()

	if n.rci == nil {
		return nil, nil
	}
	var raw struct {
		Host []struct {
			MAC        string `json:"mac"`
			IP         string `json:"ip"`
			Name       string `json:"name"`
			Hostname   string `json:"hostname"`
			Active     bool   `json:"active"`
			Registered bool   `json:"registered"`
			Access     string `json:"access"`
			Policy     string `json:"policy"`
			Interface  struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"interface"`
		} `json:"host"`
	}
	if err := n.rci.Get(ctx, "/show/ip/hotspot", &raw); err != nil {
		return nil, nil
	}

	byMAC := make(map[string]DeviceInfo, len(raw.Host))
	denySet := make(map[string]bool)

	for _, h := range raw.Host {
		mac := normalizeMAC(h.MAC)
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		ip := strings.TrimSpace(h.IP)
		if ip == "" || ip == "0.0.0.0" {
			ip = arpByMAC[mac]
		}
		name := strings.TrimSpace(firstNonEmpty(h.Name, h.Hostname, ip, mac))
		dev := DeviceInfo{
			MAC:        mac,
			IP:         ip,
			Name:       name,
			Hostname:   strings.TrimSpace(h.Hostname),
			Active:     h.Active,
			Registered: h.Registered,
			PolicyID:   strings.TrimSpace(h.Policy),
			PolicyName: policyNames[strings.TrimSpace(h.Policy)],
			Access:     strings.ToLower(strings.TrimSpace(h.Access)),
			Interface:  strings.TrimSpace(h.Interface.ID),
		}
		if dev.Access == "deny" {
			denySet[mac] = true
		}
		if prev, exists := byMAC[mac]; exists {
			// Предпочитаем активную запись или запись с валидным IP
			if (!prev.Active && dev.Active) || (prev.IP == "" && dev.IP != "") {
				byMAC[mac] = dev
			}
			continue
		}
		byMAC[mac] = dev
	}

	devs := make([]DeviceInfo, 0, len(byMAC))
	for _, d := range byMAC {
		devs = append(devs, d)
	}
	sort.Slice(devs, func(i, j int) bool {
		if devs[i].Active != devs[j].Active {
			return devs[i].Active
		}
		return strings.ToLower(devs[i].Name) < strings.ToLower(devs[j].Name)
	})

	denyMACs := make([]string, 0, len(denySet))
	for m := range denySet {
		denyMACs = append(denyMACs, m)
	}
	sort.Strings(denyMACs)
	return devs, denyMACs
}

func (n *NDMSReader) readInterfaces(ctx context.Context) ([]SegmentInfo, []InterfaceTarget, []string, []string) {
	var segments []SegmentInfo
	var targets []InterfaceTarget
	var wanIPs []string
	var serverTuns []string
	seenKernel := map[string]bool{}

	// 1. Сначала выходы Keenloom из exitreg (VK TURN клиенты и др.)
	if n.exits != nil {
		for _, ex := range n.exits.List() {
			if ex.KernelIface == "" {
				continue
			}
			seenKernel[ex.KernelIface] = true
			targets = append(targets, InterfaceTarget{
				ID:          "exit:" + ex.InstanceID,
				Kind:        "exit",
				Name:        firstNonEmpty(ex.Name, ex.NDMSIface, ex.KernelIface),
				KernelIface: ex.KernelIface,
				NDMSIface:   ex.NDMSIface,
				Available:   ex.State == "up",
			})
		}
	}

	if n.opkg == nil {
		return segments, targets, wanIPs, serverTuns
	}
	ifaces, err := n.opkg.ListInterfaces(ctx)
	if err != nil {
		return segments, targets, wanIPs, serverTuns
	}

	for id, item := range ifaces {
		typ, _ := item["type"].(string)
		desc, _ := item["description"].(string)
		addrStr, _ := item["address"].(string)
		maskStr, _ := item["mask"].(string)
		conn, _ := item["connected"].(string)
		state, _ := item["state"].(string)
		isUp := conn == "yes" || state == "up"

		// LAN-сегменты (Bridge0, Bridge1, ...)
		if strings.HasPrefix(id, "Bridge") || strings.EqualFold(typ, "Bridge") {
			kname := resolveKernelIfaceName(id, item)
			cidr := ipMaskToCIDR(addrStr, maskStr)
			segments = append(segments, SegmentInfo{
				ID:          id,
				Description: firstNonEmpty(desc, id),
				KernelIface: kname,
				IP:          strings.TrimSpace(addrStr),
				CIDR:        cidr,
			})
			continue
		}

		// Серверные туннели Keenloom (kl-ts // ...)
		if strings.HasPrefix(id, "OpkgTun") && strings.HasPrefix(strings.TrimSpace(desc), "kl-ts //") {
			serverTuns = append(serverTuns, resolveKernelIfaceName(id, item))
			continue
		}

		// WAN IP для авто-исключения (DDNS / управление роутером)
		global, _ := item["global"].(bool)
		defaultGW, _ := item["defaultgw"].(bool)
		if (global || defaultGW) && addrStr != "" {
			if ip := net.ParseIP(strings.TrimSpace(addrStr)).To4(); ip != nil && !ip.IsPrivate() {
				wanIPs = append(wanIPs, ip.String())
			}
		}

		// VPN- и WAN-интерфейсы роутера как цели маршрутизации
		isVPN := strings.HasPrefix(id, "Wireguard") || strings.HasPrefix(id, "OpenVPN") ||
			strings.HasPrefix(id, "OpkgTun") || strings.HasPrefix(id, "SSTP") ||
			strings.HasPrefix(id, "L2TP") || strings.HasPrefix(id, "PPTP")
		if !isVPN && !global && !defaultGW {
			continue
		}
		kname := resolveKernelIfaceName(id, item)
		if kname == "" || seenKernel[kname] {
			continue
		}
		seenKernel[kname] = true
		kind := "iface"
		if strings.HasPrefix(strings.TrimSpace(desc), "kl-hub //") || strings.HasPrefix(strings.TrimSpace(desc), "kl-node //") {
			kind = "hub"
		}
		targets = append(targets, InterfaceTarget{
			ID:          "iface:" + kname,
			Kind:        kind,
			Name:        firstNonEmpty(desc, id),
			KernelIface: kname,
			NDMSIface:   id,
			Available:   isUp,
		})
	}

	sort.Slice(segments, func(i, j int) bool { return segments[i].ID < segments[j].ID })
	sort.Strings(wanIPs)
	sort.Strings(serverTuns)
	return segments, targets, wanIPs, serverTuns
}

func readProcARP() map[string]string {
	raw, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return nil
	}
	res := make(map[string]string)
	lines := strings.Split(string(raw), "\n")
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		ip := fields[0]
		mac := normalizeMAC(fields[3])
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		if net.ParseIP(ip).To4() != nil {
			res[mac] = ip
		}
	}
	return res
}

func collectLocalIPv4s() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		v4 := ipNet.IP.To4()
		if v4 == nil || v4.IsLoopback() {
			continue
		}
		s := v4.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func parseHexMark(s string) uint32 {
	s = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(s), "0x"))
	if s == "" {
		return 0
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

func formatMarkHex(m uint32) string {
	if m == 0 {
		return ""
	}
	return "0x" + strconv.FormatUint(uint64(m), 16)
}

func ipMaskToCIDR(addrStr, maskStr string) string {
	ip := net.ParseIP(strings.TrimSpace(addrStr)).To4()
	maskIP := net.ParseIP(strings.TrimSpace(maskStr)).To4()
	if ip == nil || maskIP == nil {
		return ""
	}
	mask := net.IPMask(maskIP)
	ones, bits := mask.Size()
	if bits != 32 || ones <= 0 {
		return ""
	}
	return (&net.IPNet{IP: ip.Mask(mask), Mask: mask}).String()
}

// resolveKernelIfaceName возвращает реальное Linux netdev-имя интерфейса Keenetic
// ("br0" для "Bridge0", "nwg0" для "Wireguard0", "opkgtun10" для "OpkgTun10").
// В RCI /show/interface/ поле "system-name" содержит Linux-имя, тогда как
// "interface-name" на KeeneticOS 5.x обычно возвращает NDMS-имя ("Bridge0", "Wireguard0").
func resolveKernelIfaceName(ndmsID string, item map[string]any) string {
	ndmsID = strings.TrimSpace(ndmsID)
	canonical := canonicalRoutingKernelName(ndmsID)

	var candidates []string
	addCand := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || strings.Contains(v, "/") {
			return
		}
		for _, ex := range candidates {
			if ex == v {
				return
			}
		}
		candidates = append(candidates, v)
	}

	if item != nil {
		// 1. Сначала всегда проверяем system-name (настоящее имя netdev в Linux)
		if v, _ := item["system-name"].(string); strings.TrimSpace(v) != "" {
			addCand(v)
		}
		// 2. interface-name берём только если оно не дублирует NDMS-имя с заглавными буквами
		if v, _ := item["interface-name"].(string); strings.TrimSpace(v) != "" {
			tv := strings.TrimSpace(v)
			if tv != ndmsID || tv == strings.ToLower(tv) {
				addCand(tv)
			}
		}
	}
	if canonical != "" {
		addCand(canonical)
	}

	// На Linux предпочитаем первого кандидата, который реально существует в /sys/class/net/
	if runtime.GOOS == "linux" {
		for _, c := range candidates {
			if _, err := os.Stat("/sys/class/net/" + c); err == nil {
				return c
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return canonical
}

func canonicalRoutingKernelName(ndmsID string) string {
	switch {
	case strings.HasPrefix(ndmsID, "Bridge"):
		return "br" + strings.TrimPrefix(ndmsID, "Bridge")
	case strings.HasPrefix(ndmsID, "Wireguard"):
		return "nwg" + strings.TrimPrefix(ndmsID, "Wireguard")
	case strings.HasPrefix(ndmsID, "OpkgTun"):
		return "opkgtun" + strings.TrimPrefix(ndmsID, "OpkgTun")
	case strings.Contains(ndmsID, "/"):
		return ""
	default:
		return strings.ToLower(ndmsID)
	}
}
