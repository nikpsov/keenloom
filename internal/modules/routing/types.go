package routing

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

const (
	ModuleID = "routing"

	CoreFull = "sing-box"
	CoreLite = "sing-box-lite"

	TargetDirect = "direct"
	TargetBlock  = "block"

	DefaultFakeIPRange = "198.18.0.0/15"
	DefaultDNSPort     = 5354
	DefaultTProxyPort  = 17901
	DefaultRedirBase   = 17910
	DefaultRedirCount  = 8
	DefaultClashPort   = 19090
	DefaultMixedPort   = 17890
	DefaultProbePort   = 17891

	// RoutingMarkBits — изолированные верхние биты fwmark/connmark (биты 28–29),
	// НЕ пересекающиеся с битами политик Keenetic NDMS (0x0ffffaaa — биты 0..27)
	// и флагом firc (0x40000000 — бит 30).
	RoutingTProxyMark = 0x20000000
	RoutingTProxyMask = 0x20000000
	RoutingTProxyTbl  = 118
	RoutingTProxyPrio = 95

	// Выделенный диапазон таблиц/меток для L3-выходов (OpkgTun / WireguardN / интерфейсы Keenetic),
	// чтобы bind_interface + routing_mark работал даже если default-маршрут в NDMS лежит в политике.
	// Бит 28 (0x10000000) всегда выставлен, слот в битах 16..23; бит 29 (TPROXY) всегда 0.
	ExitMarkBase  = 0x10010000
	ExitMarkMask  = 0x10ff0000
	ExitTableBase = 120
	ExitPrioBase  = 90
)

type Config struct {
	Enabled        bool            `json:"enabled"`
	CorePreference string          `json:"corePreference,omitempty"` // "auto" | "sing-box" | "sing-box-lite"
	Settings       RoutingSettings `json:"settings"`
	Connections    []Connection    `json:"connections"`
	Subscriptions  []Subscription  `json:"subscriptions"`
	Groups         []OutboundGroup `json:"groups"`
	Rules          []Rule          `json:"rules"`
}

type RoutingSettings struct {
	DNSMode               string   `json:"dnsMode,omitempty"` // "router" | "custom"
	CustomDNS             string   `json:"customDns,omitempty"`
	FakeIPRange           string   `json:"fakeIpRange,omitempty"`
	Segments              []string `json:"segments,omitempty"` // по умолчанию ["Bridge0"]
	IncludeServerTunnels  bool     `json:"includeServerTunnels,omitempty"`
	ExcludeNTP            *bool    `json:"excludeNtp,omitempty"`
	DropAAAA              *bool    `json:"dropAaaa,omitempty"`
	BlockIPv6Leaks        bool     `json:"blockIpv6Leaks,omitempty"`
	FullSNI               bool     `json:"fullSni,omitempty"`
	AutoRefreshHours      int      `json:"autoRefreshHours,omitempty"`
	MemoryLimitMiB        int      `json:"memoryLimitMib,omitempty"`
	UpdateViaConnectionID string   `json:"updateViaConnectionId,omitempty"`
	GeoSiteURL            string   `json:"geoSiteUrl,omitempty"`
	GeoIPURL              string   `json:"geoIpUrl,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

func (s RoutingSettings) ExcludeNTPEnabled() bool {
	return s.ExcludeNTP == nil || *s.ExcludeNTP
}

func (s RoutingSettings) DropAAAAEnabled() bool {
	return s.DropAAAA == nil || *s.DropAAAA
}

func DefaultConfig() Config {
	return Config{
		Enabled:        false,
		CorePreference: "auto",
		Settings: RoutingSettings{
			DNSMode:          "router",
			FakeIPRange:      DefaultFakeIPRange,
			Segments:         []string{"Bridge0"},
			ExcludeNTP:       boolPtr(true),
			DropAAAA:         boolPtr(true),
			AutoRefreshHours: 24,
		},
		Connections:   []Connection{},
		Subscriptions: []Subscription{},
		Groups:        []OutboundGroup{},
		Rules:         []Rule{},
	}
}

type Connection struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Kind       string         `json:"kind"`               // "link" | "wireguard" | "amneziawg" | "raw"
	Protocol   string         `json:"protocol,omitempty"` // "vless" | "trojan" | "hysteria2" | "amneziawg" | ...
	Server     string         `json:"server,omitempty"`
	ServerPort int            `json:"serverPort,omitempty"`
	RawSource  string         `json:"rawSource,omitempty"` // исходная ссылка / .conf / JSON (для редактирования)
	Outbound   map[string]any `json:"outbound"`            // готовый sing-box outbound/endpoint
	Detour     string         `json:"detour,omitempty"`    // опциональный транспорт (например "exit:<id>")
	CreatedAt  time.Time      `json:"createdAt,omitempty"`
}

type Subscription struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	URL            string      `json:"url,omitempty"`
	Mode           string      `json:"mode"` // "manual" | "urltest" | "failover"
	ActiveServerID string      `json:"activeServerId,omitempty"`
	FilterInclude  string      `json:"filterInclude,omitempty"`
	FilterExclude  string      `json:"filterExclude,omitempty"`
	HWIDEnabled    bool        `json:"hwidEnabled,omitempty"`
	HWID           string      `json:"hwid,omitempty"`
	UserAgent      string      `json:"userAgent,omitempty"`
	FallbackDirect bool        `json:"fallbackDirect,omitempty"` // только если пользователь явно разрешил откат на WAN
	RefreshHours   int         `json:"refreshHours,omitempty"`
	UserInfo       *SubInfo    `json:"userInfo,omitempty"`
	Servers        []SubServer `json:"servers"`
	LastUpdated    *time.Time  `json:"lastUpdated,omitempty"`
	LastError      string      `json:"lastError,omitempty"`
	CreatedAt      time.Time   `json:"createdAt,omitempty"`
}

type SubInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

type SubServer struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Protocol   string         `json:"protocol"`
	Server     string         `json:"server"`
	ServerPort int            `json:"serverPort"`
	CredHash   string         `json:"credHash,omitempty"` // хэш учётных данных для 3-уровневого сопоставления ID
	Outbound   map[string]any `json:"outbound"`
	Excluded   bool           `json:"excluded,omitempty"`
}

type OutboundGroup struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Mode           string    `json:"mode"` // "selector" | "urltest" | "failover" | "chain"
	ActiveMember   string    `json:"activeMember,omitempty"`
	Members        []string  `json:"members"` // ["conn:<id>", "sub:<id>", "exit:<id>", "iface:<name>", "direct"]
	FallbackDirect bool      `json:"fallbackDirect,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitempty"`
}

type Rule struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Enabled bool      `json:"enabled"`
	Scope   RuleScope `json:"scope"`
	Match   RuleMatch `json:"match"`
	Target  string    `json:"target"` // "direct" | "block" | "conn:<id>" | "sub:<id>" | "group:<id>" | "exit:<id>" | "iface:<name>"
}

type RuleScope struct {
	Kind       string   `json:"kind"` // "all" | "devices" | "policies" | "segments"
	DeviceMACs []string `json:"deviceMacs,omitempty"`
	PolicyIDs  []string `json:"policyIds,omitempty"`
	Segments   []string `json:"segments,omitempty"`
}

type RuleMatch struct {
	Kind        string       `json:"kind"` // "all" | "list"
	Presets     []string     `json:"presets,omitempty"`
	Entries     []string     `json:"entries,omitempty"` // смешанный список: домены, *.домен, IP, CIDR
	GeoTags     []GeoTagRef  `json:"geoTags,omitempty"` // теги из geosite.dat / geoip.dat
	RemoteLists []RemoteList `json:"remoteLists,omitempty"`
}

type RemoteList struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url"`
}

type DeviceInfo struct {
	MAC        string `json:"mac"`
	IP         string `json:"ip,omitempty"`
	Name       string `json:"name"`
	Hostname   string `json:"hostname,omitempty"`
	Active     bool   `json:"active"`
	Registered bool   `json:"registered"`
	PolicyID   string `json:"policyId,omitempty"`
	PolicyName string `json:"policyName,omitempty"`
	Access     string `json:"access,omitempty"` // "permit" | "deny"
	Interface  string `json:"interface,omitempty"`
}

type PolicyInfo struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Mark        uint32   `json:"mark,omitempty"`
	MarkHex     string   `json:"markHex,omitempty"`
	Interfaces  []string `json:"interfaces,omitempty"`
}

type InterfaceTarget struct {
	ID          string `json:"id"` // "exit:<id>" или "iface:<kernelName>"
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	KernelIface string `json:"kernelIface"`
	NDMSIface   string `json:"ndmsIface,omitempty"`
	Available   bool   `json:"available"`
}

type RuntimeStatus struct {
	Enabled         bool       `json:"enabled"`
	State           string     `json:"state"`                 // "stopped" | "starting" | "running" | "error" | "no_core"
	CaptureMode     string     `json:"captureMode,omitempty"` // "hybrid" | "redirect" | "none"
	ActiveCore      string     `json:"activeCore,omitempty"`  // "sing-box" | "sing-box-lite"
	ActiveCoreVer   string     `json:"activeCoreVersion,omitempty"`
	RecommendedCore string     `json:"recommendedCore"`
	RouterMemMB     int        `json:"routerMemMb,omitempty"`
	PID             int        `json:"pid,omitempty"`
	DNSActive       bool       `json:"dnsActive"`
	FirewallActive  bool       `json:"firewallActive"`
	Conflicts       []string   `json:"conflicts,omitempty"`
	Warnings        []string   `json:"warnings,omitempty"`
	LastError       string     `json:"lastError,omitempty"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
}

func newID(prefix string) string {
	var b [5]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func normalizeMAC(mac string) string {
	mac = strings.ToLower(strings.TrimSpace(mac))
	mac = strings.ReplaceAll(mac, "-", ":")
	return mac
}
