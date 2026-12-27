package ndms

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
)

const (
	PreferredWireGuardStart = 5
	MaxWireGuardIndex       = 31
)

// WireGuardASC описывает нативные параметры обфускации AmneziaWG (`wireguard asc`) в KeeneticOS 5.x.
type WireGuardASC struct {
	Jc   int `json:"jc,omitempty"`
	Jmin int `json:"jmin,omitempty"`
	Jmax int `json:"jmax,omitempty"`
	S1   int `json:"s1,omitempty"`
	S2   int `json:"s2,omitempty"`
	H1   int `json:"h1,omitempty"`
	H2   int `json:"h2,omitempty"`
	H3   int `json:"h3,omitempty"`
	H4   int `json:"h4,omitempty"`
}

func (a *WireGuardASC) IsSet() bool {
	if a == nil {
		return false
	}
	return a.Jc > 0 || a.S1 > 0 || a.S2 > 0 || a.H1 > 0 || a.H2 > 0 || a.H3 > 0 || a.H4 > 0
}

// WireGuardPeerSpec описывает одного пира нативного интерфейса WireguardN в NDMS.
type WireGuardPeerSpec struct {
	PublicKey    string   `json:"publicKey"`
	PresharedKey string   `json:"presharedKey,omitempty"`
	Description  string   `json:"description,omitempty"`
	Endpoint     string   `json:"endpoint,omitempty"` // "host:port"
	AllowedIPs   []string `json:"allowedIps"`         // ["10.188.0.2/32", "192.168.9.0/24"]
	Keepalive    int      `json:"keepalive,omitempty"`
}

// WireGuardSpec описывает параметры создания и настройки интерфейса WireguardN в NDMS.
type WireGuardSpec struct {
	Name        string              `json:"name"` // "Wireguard5"
	Description string              `json:"description"`
	PrivateKey  string              `json:"privateKey"`
	ListenPort  int                 `json:"listenPort,omitempty"`
	IP          string              `json:"ip"`   // "10.188.0.1"
	Mask        string              `json:"mask"` // "255.255.255.0" или "255.255.255.255"
	MTU         int                 `json:"mtu,omitempty"`
	ASC         *WireGuardASC       `json:"asc,omitempty"`
	Peers       []WireGuardPeerSpec `json:"peers,omitempty"`
}

// WireGuardPeerStats содержит on-demand статистику пира из `/show/interface/`.
type WireGuardPeerStats struct {
	PublicKey     string `json:"publicKey"`
	Remote        string `json:"remote,omitempty"`
	LastHandshake int64  `json:"lastHandshake,omitempty"` // секунд назад (или timestamp NDMS)
	RxBytes       int64  `json:"rxBytes,omitempty"`
	TxBytes       int64  `json:"txBytes,omitempty"`
	Online        bool   `json:"online"`
}

// HasWireGuardComponent проверяет наличие системного компонента WireGuard в прошивке KeeneticOS.
func (m *OpkgTunManager) HasWireGuardComponent(ctx context.Context) bool {
	if runtime.GOOS == "linux" {
		if raw, err := os.ReadFile("/etc/components.xml"); err == nil {
			s := strings.ToLower(string(raw))
			if strings.Contains(s, "wireguard") {
				return true
			}
		}
	}
	// Fallback через RCI /show/interface/ (если уже есть Wireguard-интерфейс) или /show/rc/interface.
	if ifaces, err := m.ListInterfaces(ctx); err == nil {
		for name, item := range ifaces {
			if strings.HasPrefix(name, "Wireguard") {
				return true
			}
			if typ, _ := item["type"].(string); strings.EqualFold(typ, "Wireguard") {
				return true
			}
		}
	}
	var comps map[string]any
	if err := m.rci.Get(ctx, "/show/components", &comps); err == nil {
		for k := range comps {
			if strings.Contains(strings.ToLower(k), "wireguard") {
				return true
			}
		}
	}
	return false
}

// AllocateFreeWireGuard выбирает первый свободный интерфейс WireguardN (начиная с Wireguard5, затем 0..4).
func (m *OpkgTunManager) AllocateFreeWireGuard(ctx context.Context, extraReserved map[string]bool) (string, error) {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return "", err
	}
	tryRange := func(from, to int) (string, bool) {
		for i := from; i <= to; i++ {
			name := fmt.Sprintf("Wireguard%d", i)
			if _, exists := ifaces[name]; exists {
				continue
			}
			if extraReserved[name] {
				continue
			}
			return name, true
		}
		return "", false
	}
	if name, ok := tryRange(PreferredWireGuardStart, MaxWireGuardIndex); ok {
		return name, nil
	}
	if name, ok := tryRange(0, PreferredWireGuardStart-1); ok {
		return name, nil
	}
	return "", fmt.Errorf("нет свободных слотов Wireguard (лимит 0..%d)", MaxWireGuardIndex)
}

// ResolveKernelName возвращает Linux-имя интерфейса (например "nwg5" для "Wireguard5" или "opkgtun5" для "OpkgTun5").
func (m *OpkgTunManager) ResolveKernelName(ctx context.Context, ndmsName string) string {
	ndmsName = strings.TrimSpace(ndmsName)
	if ndmsName == "" {
		return ""
	}
	canonical := canonicalKernelName(ndmsName)

	// На Linux в типичном случае каноническое имя (nwgN/opkgtunN) уже есть в /sys/class/net/ —
	// проверяем его до обращения к RCI /show/interface/, чтобы сэкономить лишний HTTP-запрос.
	if runtime.GOOS == "linux" && linuxNetdevExists(canonical) {
		return canonical
	}

	var rciCandidates []string
	if ifaces, err := m.ListInterfaces(ctx); err == nil {
		if item, ok := ifaces[ndmsName]; ok {
			for _, key := range []string{"system-name", "interface-name"} {
				if v, _ := item[key].(string); strings.TrimSpace(v) != "" {
					v = strings.TrimSpace(v)
					// KeeneticOS RCI в поле interface-name часто возвращает NDMS-имя ("Wireguard5", "OpkgTun5"),
					// а не Linux netdev ("nwg5", "opkgtun5") — такие значения игнорируем.
					if v != ndmsName {
						rciCandidates = append(rciCandidates, v)
					}
				}
			}
		}
	}

	// На Linux проверяем реальное наличие netdev в /sys/class/net/.
	if runtime.GOOS == "linux" {
		for _, c := range rciCandidates {
			if linuxNetdevExists(c) {
				return c
			}
		}
		if linuxNetdevExists(canonical) {
			return canonical
		}
	}

	if len(rciCandidates) > 0 {
		return rciCandidates[0]
	}
	return canonical
}

func canonicalKernelName(ndmsName string) string {
	if strings.HasPrefix(ndmsName, "Wireguard") {
		return "nwg" + strings.TrimPrefix(ndmsName, "Wireguard")
	}
	if strings.HasPrefix(ndmsName, "Proxy") {
		return "t2s" + strings.TrimPrefix(ndmsName, "Proxy")
	}
	return strings.ToLower(ndmsName)
}

func linuxNetdevExists(name string) bool {
	if name == "" {
		return false
	}
	_, err := os.Stat("/sys/class/net/" + name)
	return err == nil
}

// EnsureWireGuardUp создаёт (если отсутствует) и настраивает нативный интерфейс WireguardN в NDMS
// через CLI-команды `parse`, совместимые со всеми версиями KeeneticOS 5.x.
func (m *OpkgTunManager) EnsureWireGuardUp(ctx context.Context, spec WireGuardSpec) error {
	if strings.TrimSpace(spec.Name) == "" {
		return fmt.Errorf("не указано имя интерфейса Wireguard")
	}
	if err := m.EnsureCreated(ctx, spec.Name, spec.Description); err != nil {
		return err
	}
	desc := truncateUTF8(strings.ReplaceAll(spec.Description, "\"", "'"), 256)
	mtu := spec.MTU
	if mtu <= 0 {
		mtu = 1360
	}

	cmds := []string{
		fmt.Sprintf("interface %s description \"%s\"", spec.Name, desc),
		fmt.Sprintf("interface %s security-level private", spec.Name),
		fmt.Sprintf("interface %s ip address %s %s", spec.Name, spec.IP, spec.Mask),
		fmt.Sprintf("interface %s ip mtu %d", spec.Name, mtu),
		fmt.Sprintf("interface %s ip tcp adjust-mss pmtu", spec.Name),
	}
	if pk := strings.TrimSpace(spec.PrivateKey); pk != "" {
		cmds = append(cmds, fmt.Sprintf("interface %s wireguard private-key %s", spec.Name, pk))
	}
	if spec.ListenPort > 0 {
		cmds = append(cmds, fmt.Sprintf("interface %s wireguard listen-port %d", spec.Name, spec.ListenPort))
	}
	if spec.ASC.IsSet() {
		cmds = append(cmds, fmt.Sprintf("interface %s wireguard asc %d %d %d %d %d %d %d %d %d",
			spec.Name,
			spec.ASC.Jc, spec.ASC.Jmin, spec.ASC.Jmax,
			spec.ASC.S1, spec.ASC.S2,
			spec.ASC.H1, spec.ASC.H2, spec.ASC.H3, spec.ASC.H4,
		))
	} else {
		// Сбрасываем старый ASC, если он был включён ранее.
		_ = m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("interface %s no wireguard asc", spec.Name)}, nil)
	}
	cmds = append(cmds, fmt.Sprintf("interface %s up", spec.Name))

	for _, cmd := range cmds {
		if err := m.rci.Post(ctx, map[string]any{"parse": cmd}, nil); err != nil {
			return fmt.Errorf("configure WireGuard %s: %w", spec.Name, err)
		}
	}

	if len(spec.Peers) > 0 {
		if err := m.SyncWireGuardPeers(ctx, spec.Name, spec.Peers, nil); err != nil {
			return err
		}
	}
	return nil
}

// SyncWireGuardPeers синхронизирует пиры на интерфейсе WireguardN без перезапуска самого интерфейса.
func (m *OpkgTunManager) SyncWireGuardPeers(ctx context.Context, ifaceName string, desired []WireGuardPeerSpec, prevPubKeys []string) error {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return nil
	}
	desiredSet := make(map[string]bool, len(desired))
	for _, p := range desired {
		pk := strings.TrimSpace(p.PublicKey)
		if pk != "" {
			desiredSet[pk] = true
		}
	}
	for _, oldKey := range prevPubKeys {
		oldKey = strings.TrimSpace(oldKey)
		if oldKey != "" && !desiredSet[oldKey] {
			// В KeeneticOS CLI удаление пира: `interface WireguardN no wireguard peer <PubKey>`.
			cmd := fmt.Sprintf("interface %s no wireguard peer %s", ifaceName, oldKey)
			if err := m.rci.Post(ctx, map[string]any{"parse": cmd}, nil); err != nil && !IsToleratedDeleteError(err) {
				// Fallback на альтернативный порядок `wireguard no peer` для совместимости.
				alt := fmt.Sprintf("interface %s wireguard no peer %s", ifaceName, oldKey)
				_ = m.rci.Post(ctx, map[string]any{"parse": alt}, nil)
			}
		}
	}

	for _, p := range desired {
		pk := strings.TrimSpace(p.PublicKey)
		if pk == "" {
			continue
		}
		var cmds []string
		cmds = append(cmds, fmt.Sprintf("interface %s wireguard peer %s", ifaceName, pk))
		if ep := strings.TrimSpace(p.Endpoint); ep != "" {
			cmds = append(cmds, fmt.Sprintf("interface %s wireguard peer %s endpoint %s", ifaceName, pk, ep))
		}
		if p.Keepalive > 0 {
			cmds = append(cmds, fmt.Sprintf("interface %s wireguard peer %s keepalive-interval %d", ifaceName, pk, p.Keepalive))
		}
		if psk := strings.TrimSpace(p.PresharedKey); psk != "" {
			cmds = append(cmds, fmt.Sprintf("interface %s wireguard peer %s preshared-key %s", ifaceName, pk, psk))
		}
		for _, rawCIDR := range p.AllowedIPs {
			_, netIP, maskStr, err := NormalizeNetworkCIDR(rawCIDR)
			if err != nil {
				continue
			}
			cmds = append(cmds, fmt.Sprintf("interface %s wireguard peer %s allow-ips %s %s", ifaceName, pk, netIP, maskStr))
		}
		for _, cmd := range cmds {
			if err := m.rci.Post(ctx, map[string]any{"parse": cmd}, nil); err != nil {
				return fmt.Errorf("sync WireGuard peer on %s: %w", ifaceName, err)
			}
		}
		// Имя пира в KeeneticOS CLI задаётся через `wireguard peer <key> !<имя>` (fallback — RCI JSON `comment`).
		if d := sanitizeWGPeerComment(p.Description); d != "" {
			if err := m.rci.Post(ctx, map[string]any{
				"parse": fmt.Sprintf("interface %s wireguard peer %s !%s", ifaceName, pk, d),
			}, nil); err != nil {
				_ = m.rci.Post(ctx, map[string]any{
					"interface": map[string]any{
						ifaceName: map[string]any{
							"wireguard": map[string]any{
								"peer": []map[string]any{
									{"key": pk, "comment": d},
								},
							},
						},
					},
				}, nil)
			}
		}
	}
	return nil
}

func sanitizeWGPeerComment(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\"", "'")
	s = strings.TrimLeft(s, "! ")
	return truncateUTF8(strings.TrimSpace(s), 64)
}

// SetWireGuardDown переводит интерфейс WireguardN в состояние down без удаления его конфигурации.
func (m *OpkgTunManager) SetWireGuardDown(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if ok, err := m.mutableOwned(ctx, name); err != nil || !ok {
		return err
	}
	return m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"up": false}},
	}, nil)
}

// SafeDeleteWireGuard безопасно выключает и удаляет интерфейс WireguardN из NDMS.
func (m *OpkgTunManager) SafeDeleteWireGuard(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if ok, err := m.mutableOwned(ctx, name); err != nil || !ok {
		if err == nil {
			log.Printf("[ndms] SafeDeleteWireGuard(%s): интерфейс отсутствует или не принадлежит keenloom — пропуск", name)
		}
		return err
	}
	_ = m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"up": false}},
	}, nil)
	err := m.rci.Post(ctx, map[string]any{
		"interface": map[string]any{name: map[string]any{"no": true}},
	}, nil)
	if err != nil && !IsToleratedDeleteError(err) {
		return fmt.Errorf("delete %s: %w", name, err)
	}
	return nil
}

// GetWireGuardStatus читает on-demand статистику пиров WireguardN из `/show/interface/`.
func (m *OpkgTunManager) GetWireGuardStatus(ctx context.Context, ifaceName string) ([]WireGuardPeerStats, error) {
	ifaces, err := m.ListInterfaces(ctx)
	if err != nil {
		return nil, err
	}
	item, ok := ifaces[ifaceName]
	if !ok {
		return nil, nil
	}
	wgRaw, _ := item["wireguard"].(map[string]any)
	if wgRaw == nil {
		return nil, nil
	}
	peersRaw, _ := wgRaw["peer"].([]any)
	out := make([]WireGuardPeerStats, 0, len(peersRaw))
	for _, pr := range peersRaw {
		pm, ok := pr.(map[string]any)
		if !ok {
			continue
		}
		pk, _ := pm["public-key"].(string)
		if pk == "" {
			pk, _ = pm["key"].(string)
		}
		if pk == "" {
			continue
		}
		remote, _ := pm["remote"].(string)
		if remote == "" {
			if addr, _ := pm["remote-endpoint-address"].(string); strings.TrimSpace(addr) != "" {
				if port := toInt64(pm["remote-port"]); port > 0 {
					remote = fmt.Sprintf("%s:%d", strings.TrimSpace(addr), port)
				} else {
					remote = strings.TrimSpace(addr)
				}
			}
		}
		online, _ := pm["online"].(bool)
		hs := toInt64(pm["last-handshake"])
		rx := toInt64(pm["rxbytes"])
		tx := toInt64(pm["txbytes"])
		if !online && hs > 0 && hs < 180 {
			online = true
		}
		out = append(out, WireGuardPeerStats{
			PublicKey:     pk,
			Remote:        remote,
			LastHandshake: hs,
			RxBytes:       rx,
			TxBytes:       tx,
			Online:        online,
		})
	}
	return out, nil
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}

func isSafeStaticHost(domain string) bool {
	if len(domain) == 0 || len(domain) > 128 {
		return false
	}
	for _, r := range domain {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.') {
			return false
		}
	}
	return domain[0] != '.' && domain[0] != '-' && domain[len(domain)-1] != '.' && domain[len(domain)-1] != '-'
}

// SetStaticHost регистрирует локальное DNS-имя в KeeneticOS (`ip host <domain> <ip>`).
func (m *OpkgTunManager) SetStaticHost(ctx context.Context, domain, ip string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	v4 := net.ParseIP(strings.TrimSpace(ip)).To4()
	if !isSafeStaticHost(d) || v4 == nil {
		return fmt.Errorf("некорректное локальное имя %q или IP %q", domain, ip)
	}
	if err := m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("ip host %s %s", d, v4.String())}, nil); err != nil {
		return fmt.Errorf("ip host %s %s: %w", d, v4.String(), err)
	}
	_ = m.rci.Post(ctx, map[string]any{"parse": "system configuration save"}, nil)
	return nil
}

// RemoveStaticHost удаляет ранее зарегистрированное локальное DNS-имя (`no ip host <domain>`).
func (m *OpkgTunManager) RemoveStaticHost(ctx context.Context, domain string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	if !isSafeStaticHost(d) {
		return nil
	}
	if err := m.rci.Post(ctx, map[string]any{"parse": fmt.Sprintf("no ip host %s", d)}, nil); err != nil {
		return fmt.Errorf("no ip host %s: %w", d, err)
	}
	_ = m.rci.Post(ctx, map[string]any{"parse": "system configuration save"}, nil)
	return nil
}
