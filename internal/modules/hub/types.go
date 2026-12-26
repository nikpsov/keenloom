package hub

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

const (
	ModuleID = "hub"

	RoleNone  = ""
	RoleHub   = "hub"
	RoleSpoke = "spoke"

	TransportNDMSWG = "ndms-wg"

	ProfileAdminOnly     = "admin_only"
	ProfileHubToSpoke    = "hub_to_spoke"
	ProfileBidirectional = "bidirectional"

	NodeKindKeenloom = "keenloom" // управляемый роутер с агентом keenloom (по умолчанию)
	NodeKindDevice   = "device"   // телефон / ПК (WireGuard / AmneziaWG без своей LAN)

	ClientScopeInternetOnly = "internet_only" // только выход в интернет через Хаб (без доступа к LAN и узлам)
	ClientScopeHubLAN       = "hub_lan"       // доступ только к домашней сети Хаба
	ClientScopeAllHub       = "all_hub"       // доступ к сети Хаба и всем доступным узлам
	ClientScopeInternet     = "internet"      // весь трафик через интернет Хаба (0.0.0.0/0) + доступ к сети Хаба

	ViaModeGateway = "gateway" // туннель ведёт прямо на роутер-хаб (endpoint = шлюз туннеля, например 10.77.66.1)
	ViaModeTransit = "transit" // туннель ведёт на VPS / другой сервер (endpoint = внешний HubHost, маршрут через туннель)
	ViaModeCustom  = "custom"  // ручной внутренний IP хаба (EndpointOverride)

	InviteScheme = "klhub://"

	DefaultHubSubnet   = "10.100.0.1/24"
	DefaultControlPort = 9443
	DefaultWGPort      = 51820
	DefaultPortalHost  = "hub.keenloom.net"
)

// Config — персистентная конфигурация компонента «Хаб» (/opt/etc/keenloom/modules/hub/config.json).
type Config struct {
	Role  string       `json:"role"` // "" | "hub" | "spoke"
	Hub   *HubConfig   `json:"hub,omitempty"`
	Spoke *SpokeConfig `json:"spoke,omitempty"`
}

type HubConfig struct {
	Name               string              `json:"name"`
	ExternalHost       string              `json:"externalHost"`
	PortalHost         string              `json:"portalHost,omitempty"`
	AppliedPortalHost  string              `json:"appliedPortalHost,omitempty"`
	AppliedPortalIP    string              `json:"appliedPortalIp,omitempty"`
	HubSubnet          string              `json:"hubSubnet"` // "10.188.0.1/24"
	ControlPort        int                 `json:"controlPort"`
	LocalSubnets       []string            `json:"localSubnets,omitempty"`
	AutoApproveSubnets bool                `json:"autoApproveSubnets"`
	AllowSpokeToSpoke  bool                `json:"allowSpokeToSpoke"`
	ModelOverride      string              `json:"modelOverride,omitempty"`
	WG                 *HubWGConfig        `json:"wg,omitempty"`
	Services           []NodeService       `json:"services,omitempty"`
	Nodes              []HubNode           `json:"nodes,omitempty"`
	AppliedRoutes      map[string][]string `json:"appliedRoutes,omitempty"` // iface -> cidrs
}

// PendingTransport — отложенная смена транспортных параметров WG/AWG Хаба (двухфазная миграция через check-in).
type PendingTransport struct {
	Version    string             `json:"version"`
	ListenPort int                `json:"listenPort"`
	ASCEnabled bool               `json:"ascEnabled"`
	ASC        *ndms.WireGuardASC `json:"asc,omitempty"`
	CreatedAt  time.Time          `json:"createdAt"`
}

type HubWGConfig struct {
	Enabled     bool               `json:"enabled"`
	NDMSIface   string             `json:"ndmsIface,omitempty"`
	KernelIface string             `json:"kernelIface,omitempty"`
	ListenPort  int                `json:"listenPort"`
	PrivateKey  string             `json:"privateKey"`
	PublicKey   string             `json:"publicKey"`
	ASCEnabled  *bool              `json:"ascEnabled,omitempty"` // nil — обратная совместимость: трактуется как ASC.IsSet()
	ASC         *ndms.WireGuardASC `json:"asc,omitempty"`        // сохранённые параметры ASC (не стираются при выключении)
	Pending     *PendingTransport  `json:"pending,omitempty"`    // активная двухфазная миграция транспорта
}

func (w *HubWGConfig) IsASCEnabled() bool {
	if w == nil {
		return false
	}
	if w.ASCEnabled != nil {
		return *w.ASCEnabled && w.ASC.IsSet()
	}
	return w.ASC.IsSet()
}

func (w *HubWGConfig) EffectiveASC() *ndms.WireGuardASC {
	if !w.IsASCEnabled() {
		return nil
	}
	return w.ASC
}

type HubNode struct {
	Services            []NodeService     `json:"services,omitempty"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Kind                string            `json:"kind,omitempty"`        // "" | "keenloom" | "device"
	ClientScope         string            `json:"clientScope,omitempty"` // для kind="device": "internet_only" | "hub_lan" | "all_hub" | "internet"
	ClientDNS           string            `json:"clientDns,omitempty"`   // для kind="device": опциональный DNS (IPv4)
	PortalAccess        *bool             `json:"portalAccess,omitempty"`
	PortalAdminLinks    *bool             `json:"portalAdminLinks,omitempty"`
	Enabled             bool              `json:"enabled"`
	Transport           string            `json:"transport"` // "ndms-wg"
	TunnelIP            string            `json:"tunnelIp"`  // статический IP, например "10.100.0.2"
	Profile             string            `json:"profile"`   // "admin_only" | "hub_to_spoke" | "bidirectional"
	AllowSpokeToSpoke   bool              `json:"allowSpokeToSpoke"`
	Token               string            `json:"token"`
	WGPublicKey         string            `json:"wgPublicKey,omitempty"`
	WGPrivateKey        string            `json:"wgPrivateKey,omitempty"` // хранится для повторной выдачи инвайта
	ApprovedSubnets     []string          `json:"approvedSubnets,omitempty"`
	PendingSubnets      []string          `json:"pendingSubnets,omitempty"`
	SubnetNames         map[string]string `json:"subnetNames,omitempty"`         // CIDR -> BridgeN
	VirtualSubnet       string            `json:"virtualSubnet,omitempty"`       // 1:1 Prefix NAT при совпадении подсетей
	VirtualSourceBridge string            `json:"virtualSourceBridge,omitempty"` // имя бриджа, смапленного в VirtualSubnet
	VirtualSourceCIDR   string            `json:"virtualSourceCidr,omitempty"`   // исходный CIDR, смапленный в VirtualSubnet
	ModelOverride       string            `json:"modelOverride,omitempty"`       // пользовательское название модели роутера
	SyncedTransportVer  string            `json:"syncedTransportVer,omitempty"`  // версия PendingTransport, подтверждённая узлом
	Meta                *NodeMeta         `json:"meta,omitempty"`
}

type NodeMeta struct {
	Model          string    `json:"model,omitempty"`
	DisplayModel   string    `json:"displayModel,omitempty"`
	OSVersion      string    `json:"osVersion,omitempty"`
	KeenloomVer    string    `json:"keenloomVer,omitempty"`
	KeenloomPort   int       `json:"keenloomPort,omitempty"`
	NDMSHTTPPort   int       `json:"ndmsHttpPort,omitempty"`
	RemoteAdmin    bool      `json:"remoteAdmin"`
	LastCheckin    time.Time `json:"lastCheckin,omitempty"`
	DisconnectedAt time.Time `json:"disconnectedAt,omitempty"`
}

// RemotePeerInfo — компактная информация о соседнем узле Spoke-to-Spoke для отображения на Узле.
type RemotePeerInfo struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	TunnelIP            string            `json:"tunnelIp"`
	Model               string            `json:"model,omitempty"`
	DisplayModel        string            `json:"displayModel,omitempty"`
	ModelOverride       string            `json:"modelOverride,omitempty"`
	OSVersion           string            `json:"osVersion,omitempty"`
	KeenloomVer         string            `json:"keenloomVer,omitempty"`
	Online              bool              `json:"online"`
	RemoteAdmin         bool              `json:"remoteAdmin"`
	KeenloomPort        int               `json:"keenloomPort,omitempty"`
	NDMSHTTPPort        int               `json:"ndmsHttpPort,omitempty"`
	Services            []NodeService     `json:"services,omitempty"`
	Subnets             []string          `json:"subnets,omitempty"`
	SubnetNames         map[string]string `json:"subnetNames,omitempty"`
	VirtualSubnet       string            `json:"virtualSubnet,omitempty"`
	VirtualSourceBridge string            `json:"virtualSourceBridge,omitempty"`
	VirtualSourceCIDR   string            `json:"virtualSourceCidr,omitempty"`
	MinutesUp           []*int            `json:"minutesUp,omitempty"`
	ObservedMin         []*int            `json:"observedMin,omitempty"`
	SyncedTransportVer  string            `json:"syncedTransportVer,omitempty"`
}

type SpokeConfig struct {
	Enabled           *bool              `json:"enabled,omitempty"` // nil трактуется как true
	HubName           string             `json:"hubName"`
	HubHost           string             `json:"hubHost"`
	HubLanIP          string             `json:"hubLanIp,omitempty"`         // подсказка LAN IP Хаба (например 192.168.10.1) для режима «Через туннель»
	ViaExitIface      string             `json:"viaExitIface,omitempty"`     // имя NDMS-интерфейса существующего туннеля (например "OpkgTun5")
	ViaExitName       string             `json:"viaExitName,omitempty"`      // человекочитаемое имя выбранного туннеля
	ViaMode           string             `json:"viaMode,omitempty"`          // "gateway" | "transit" | "custom" (пусто при прямом подключении)
	EndpointOverride  string             `json:"endpointOverride,omitempty"` // внутренний IP Хаба (для gateway кэшируется шлюз туннеля, для custom — ручной IP)
	ViaEndpointRoute  string             `json:"viaEndpointRoute,omitempty"` // применённый host-маршрут <IP>/32 -> ViaExitIface
	Transport         string             `json:"transport"`                  // "ndms-wg"
	Port              int                `json:"port"`
	HubTunIP          string             `json:"hubTunIp"`  // "10.100.0.1"
	NodeTunIP         string             `json:"nodeTunIp"` // "10.100.0.2/32"
	CtrlPort          int                `json:"ctrlPort"`
	CtrlPin           string             `json:"ctrlPin"`
	NodeToken         string             `json:"nodeToken"`
	Profile           string             `json:"profile"`
	AllowRemoteAdmin  bool               `json:"allowRemoteAdmin"`
	AllowSpokeToSpoke bool               `json:"allowSpokeToSpoke"`
	LocalSubnets      []string           `json:"localSubnets,omitempty"`
	HubSubnets        []string           `json:"hubSubnets,omitempty"`
	HubServices       []NodeService      `json:"hubServices,omitempty"`
	HubSubnetNames    map[string]string  `json:"hubSubnetNames,omitempty"`
	HubVirtualSubnet  string             `json:"hubVirtualSubnet,omitempty"` // 10.100.1.0/24 (1:1 NETMAP Хаба при конфликте)
	HubModel          string             `json:"hubModel,omitempty"`
	HubDisplayModel   string             `json:"hubDisplayModel,omitempty"`
	HubModelOverride  string             `json:"hubModelOverride,omitempty"`
	HubOSVersion      string             `json:"hubOsVersion,omitempty"`
	HubKeenloomVer    string             `json:"hubKeenloomVer,omitempty"`
	HubKeenloomPort   int                `json:"hubKeenloomPort,omitempty"`
	HubNDMSHTTPPort   int                `json:"hubNdmsHttpPort,omitempty"`
	RemoteNodeSubnets []string           `json:"remoteNodeSubnets,omitempty"`
	RemotePeers       []RemotePeerInfo   `json:"remotePeers,omitempty"`
	VirtualSubnet     string             `json:"virtualSubnet,omitempty"`
	NDMSIface         string             `json:"ndmsIface,omitempty"`
	KernelIface       string             `json:"kernelIface,omitempty"`
	WGPrivateKey      string             `json:"wgPrivateKey,omitempty"`
	WGHubPubKey       string             `json:"wgHubPubKey,omitempty"`
	ASC               *ndms.WireGuardASC `json:"asc,omitempty"`
	PendingTransport  *PendingTransport  `json:"pendingTransport,omitempty"`
	PrevPort          int                `json:"prevPort,omitempty"`
	PrevASC           *ndms.WireGuardASC `json:"prevAsc,omitempty"`
	AppliedRoutes     []string           `json:"appliedRoutes,omitempty"`
}

func (s *SpokeConfig) IsEnabled() bool {
	if s == nil {
		return false
	}
	return s.Enabled == nil || *s.Enabled
}

// EffectiveViaMode возвращает нормализованный режим подключения через туннель
// (с обратной совместимостью для конфигов без поля viaMode).
func (s *SpokeConfig) EffectiveViaMode() string {
	if s == nil || strings.TrimSpace(s.ViaExitIface) == "" {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(s.ViaMode)) {
	case ViaModeGateway:
		return ViaModeGateway
	case ViaModeTransit:
		return ViaModeTransit
	case ViaModeCustom:
		return ViaModeCustom
	default:
		if strings.TrimSpace(s.EndpointOverride) != "" {
			return ViaModeCustom
		}
		return ViaModeGateway
	}
}

// InvitePayload — полезная нагрузка ссылки-приглашения `klhub://<base64url(json)>`.
type InvitePayload struct {
	V            int                `json:"v"`
	HubName      string             `json:"hubName"`
	NodeName     string             `json:"nodeName"`
	Host         string             `json:"host"`
	HubLanIP     string             `json:"hubLanIp,omitempty"`
	Transport    string             `json:"transport"`
	Port         int                `json:"port"`
	HubTunIP     string             `json:"hubTunIp"`
	NodeTunIP    string             `json:"nodeTunIp"`
	CtrlPort     int                `json:"ctrlPort"`
	CtrlPin      string             `json:"ctrlPin"`
	NodeToken    string             `json:"nodeToken"`
	HubSubnets   []string           `json:"hubSubnets,omitempty"`
	Profile      string             `json:"profile"`
	WGPrivateKey string             `json:"wgPrivateKey,omitempty"`
	WGHubPubKey  string             `json:"wgHubPubKey,omitempty"`
	ASC          *ndms.WireGuardASC `json:"asc,omitempty"`
}

func EncodeInvite(p InvitePayload) (string, error) {
	p.V = 1
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return InviteScheme + base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeInvite(raw string) (*InvitePayload, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, InviteScheme) {
		return nil, errors.New("ссылка должна начинаться с klhub://")
	}
	b64 := strings.TrimPrefix(s, InviteScheme)
	data, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		// Fallback на стандартный base64 с padding.
		data, err = base64.URLEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("некорректная кодировка приглашения: %w", err)
		}
	}
	var p InvitePayload
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("некорректный JSON приглашения: %w", err)
	}
	if p.Host == "" || p.HubTunIP == "" || p.NodeTunIP == "" || p.NodeToken == "" {
		return nil, errors.New("в приглашении отсутствуют обязательные поля")
	}
	if p.Transport == "" {
		p.Transport = TransportNDMSWG
	}
	if p.Profile == "" {
		p.Profile = ProfileAdminOnly
	}
	return &p, nil
}

// CheckinRequest — запрос от узла к Control API Хаба.
type CheckinRequest struct {
	Model               string            `json:"model,omitempty"`
	DisplayModel        string            `json:"displayModel,omitempty"`
	OSVersion           string            `json:"osVersion,omitempty"`
	KeenloomVer         string            `json:"keenloomVer,omitempty"`
	KeenloomPort        int               `json:"keenloomPort,omitempty"`
	NDMSHTTPPort        int               `json:"ndmsHttpPort,omitempty"`
	RemoteAdmin         bool              `json:"remoteAdmin"`
	ReportedSubnets     []string          `json:"reportedSubnets,omitempty"`
	SubnetNames         map[string]string `json:"subnetNames,omitempty"`
	VirtualSubnet       string            `json:"virtualSubnet,omitempty"`
	VirtualSourceBridge string            `json:"virtualSourceBridge,omitempty"`
	VirtualSourceCIDR   string            `json:"virtualSourceCidr,omitempty"`
	SyncedTransportVer  string            `json:"syncedTransportVer,omitempty"`
}

// CheckinResponse — ответ Хаба узлу с актуальными маршрутами и политикой.
type CheckinResponse struct {
	OK                bool              `json:"ok"`
	HubName           string            `json:"hubName"`
	HubModel          string            `json:"hubModel,omitempty"`
	HubDisplayModel   string            `json:"hubDisplayModel,omitempty"`
	HubModelOverride  string            `json:"hubModelOverride,omitempty"`
	HubOSVersion      string            `json:"hubOsVersion,omitempty"`
	HubKeenloomVer    string            `json:"hubKeenloomVer,omitempty"`
	HubKeenloomPort   int               `json:"hubKeenloomPort,omitempty"`
	HubNDMSHTTPPort   int               `json:"hubNdmsHttpPort,omitempty"`
	Profile           string            `json:"profile"`
	AllowSpokeToSpoke bool              `json:"allowSpokeToSpoke"`
	HubSubnets        []string          `json:"hubSubnets,omitempty"`
	HubServices       []NodeService     `json:"hubServices,omitempty"`
	HubSubnetNames    map[string]string `json:"hubSubnetNames,omitempty"`
	HubVirtualSubnet  string            `json:"hubVirtualSubnet,omitempty"`
	RemoteNodeSubnets []string          `json:"remoteNodeSubnets,omitempty"`
	RemotePeers       []RemotePeerInfo  `json:"remotePeers,omitempty"`
	ApprovedSubnets   []string          `json:"approvedSubnets,omitempty"`
	PendingSubnets    []string          `json:"pendingSubnets,omitempty"`
	VirtualSubnet     string            `json:"virtualSubnet,omitempty"`
	PendingTransport  *PendingTransport `json:"pendingTransport,omitempty"`
}

// NodeRuntimeView — безопасное представление узла для Web UI (без секретов).
type NodeRuntimeView struct {
	Services            []NodeService     `json:"services,omitempty"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Kind                string            `json:"kind"`
	ClientScope         string            `json:"clientScope,omitempty"`
	ClientDNS           string            `json:"clientDns,omitempty"`
	PortalAccess        bool              `json:"portalAccess,omitempty"`
	PortalAdminLinks    bool              `json:"portalAdminLinks,omitempty"`
	HasPrivateKey       bool              `json:"hasPrivateKey,omitempty"`
	Enabled             bool              `json:"enabled"`
	Transport           string            `json:"transport"`
	TunnelIP            string            `json:"tunnelIp"`
	Profile             string            `json:"profile"`
	AllowSpokeToSpoke   bool              `json:"allowSpokeToSpoke"`
	ApprovedSubnets     []string          `json:"approvedSubnets,omitempty"`
	PendingSubnets      []string          `json:"pendingSubnets,omitempty"`
	SubnetNames         map[string]string `json:"subnetNames,omitempty"`
	VirtualSubnet       string            `json:"virtualSubnet,omitempty"`
	VirtualSourceBridge string            `json:"virtualSourceBridge,omitempty"`
	VirtualSourceCIDR   string            `json:"virtualSourceCidr,omitempty"`
	ModelOverride       string            `json:"modelOverride,omitempty"`
	Meta                *NodeMeta         `json:"meta,omitempty"`
	Online              bool              `json:"online"`
	LastHandshake       int64             `json:"lastHandshake,omitempty"`
	RxBytes             int64             `json:"rxBytes,omitempty"`
	TxBytes             int64             `json:"txBytes,omitempty"`
	RemoteEndpoint      string            `json:"remoteEndpoint,omitempty"`
	TransportReady      bool              `json:"transportReady,omitempty"`
	MinutesUp           []*int            `json:"minutesUp,omitempty"`
	ObservedMin         []*int            `json:"observedMin,omitempty"`
}

func normalizeProfile(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case ProfileHubToSpoke:
		return ProfileHubToSpoke
	case ProfileBidirectional:
		return ProfileBidirectional
	default:
		return ProfileAdminOnly
	}
}

func normalizeKind(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case NodeKindDevice:
		return NodeKindDevice
	default:
		return NodeKindKeenloom
	}
}

func normalizeClientScope(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case ClientScopeInternetOnly:
		return ClientScopeInternetOnly
	case ClientScopeAllHub:
		return ClientScopeAllHub
	case ClientScopeInternet:
		return ClientScopeInternet
	default:
		return ClientScopeHubLAN
	}
}

func (n HubNode) EffectiveKind() string {
	return normalizeKind(n.Kind)
}

func (n HubNode) IsManaged() bool {
	return n.EffectiveKind() == NodeKindKeenloom
}

func (n HubNode) IsDevice() bool {
	return n.EffectiveKind() == NodeKindDevice
}

func (n HubNode) EffectiveClientScope() string {
	return normalizeClientScope(n.ClientScope)
}

func (n HubNode) AllowPortalAccess() bool {
	if !n.IsDevice() || n.EffectiveClientScope() == ClientScopeInternetOnly {
		return false
	}
	return n.PortalAccess == nil || *n.PortalAccess
}

func (n HubNode) ShowPortalAdminLinks() bool {
	if !n.AllowPortalAccess() {
		return false
	}
	return n.PortalAdminLinks == nil || *n.PortalAdminLinks
}

// DerivePortalIP возвращает зарезервированный служебный IP портала в подсети Хаба
// (последний доступный адрес хоста в CIDR, например 10.100.0.254 для /24 или 10.100.0.126 для /25),
// на который вешается локальное DNS-имя и REDIRECT порта 80 -> ListenPort без конфликта с KeeneticOS на .1:80.
func DerivePortalIP(hubSubnet string) string {
	raw := strings.TrimSpace(hubSubnet)
	if _, ipNet, err := net.ParseCIDR(raw); err == nil {
		if base := ipNet.IP.To4(); base != nil {
			ones, bits := ipNet.Mask.Size()
			if bits == 32 && ones <= 30 {
				netNum := binary.BigEndian.Uint32(base)
				hostMask := ^binary.BigEndian.Uint32(ipNet.Mask)
				portalNum := (netNum | hostMask) - 1
				var out [4]byte
				binary.BigEndian.PutUint32(out[:], portalNum)
				return net.IPv4(out[0], out[1], out[2], out[3]).String()
			}
		}
	}
	if idx := strings.IndexByte(raw, '/'); idx >= 0 {
		raw = raw[:idx]
	}
	if v4 := net.ParseIP(raw).To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.254", v4[0], v4[1], v4[2])
	}
	return "10.100.0.254"
}

func normalizePortalHost(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", nil
	}
	if len(s) > 128 {
		return "", errors.New("локальное имя слишком длинное")
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.') {
			return "", errors.New("локальное имя может содержать только латинские буквы, цифры, дефис и точку (например hub.lan)")
		}
	}
	if s[0] == '.' || s[0] == '-' || s[len(s)-1] == '.' || s[len(s)-1] == '-' || strings.Contains(s, "..") {
		return "", errors.New("некорректный формат локального имени (например hub.lan)")
	}
	return s, nil
}
