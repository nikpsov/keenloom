package engines

import (
	"context"
	"encoding/json"
	"io"
	"sync"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/runtime"
)

const (
	RoleClient = "client"
	RoleServer = "server"

	AuthServerBinding = "server_binding"
	AuthLocalAccount  = "local_account"
	AuthVKTeams       = "vk_teams"

	VKTeamsAccountSentinel = "__vkteams__"

	AccessModeFull     = "full"
	AccessModeInternet = "internet"

	ActivationAlways = "always"
	ActivationAuto   = "auto"
)

type bindIfaceCtxKey struct{}

// WithBindIface передаёт Linux-имя WAN-интерфейса для -bind-iface в BuildClientSpec.
func WithBindIface(ctx context.Context, iface string) context.Context {
	return context.WithValue(ctx, bindIfaceCtxKey{}, iface)
}

// BindIfaceFromContext извлекает Linux-имя WAN-интерфейса, установленное через WithBindIface.
func BindIfaceFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(bindIfaceCtxKey{}).(string)
	return v
}

type Instance struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Role         string          `json:"role"`   // "client" | "server"
	Engine       string          `json:"engine"` // "mrtt" | "qwdtt"
	Enabled      bool            `json:"enabled"`
	IfaceMode    string          `json:"ifaceMode"` // "rawtun"
	NDMSIface    string          `json:"ndmsIface,omitempty"`
	KernelIface  string          `json:"kernelIface,omitempty"`
	ExposeInNDMS   *bool           `json:"exposeInNdms,omitempty"`
	BindWAN        string          `json:"bindWan,omitempty"`        // NDMS ID базового WAN/модема (например UsbLte0)
	HealthCheck    bool            `json:"healthCheck,omitempty"`    // опциональный сквозной watchdog туннеля
	ActivationMode string          `json:"activationMode,omitempty"` // "always" (default) | "auto" (при ограничениях)
	Policies       []string        `json:"policies,omitempty"`
	AuthMode     string          `json:"authMode"` // "server_binding" | "local_account"
	AccountIDs   []string        `json:"accountIds,omitempty"`
	Provider     string          `json:"provider,omitempty"` // "vk" | "max"
	Config       json.RawMessage `json:"config"`
	Users        []ServerUser    `json:"users,omitempty"`
}

// IsExposedInNDMS возвращает true (по умолчанию), если клиентский OpkgTun
// должен быть виден в «Приоритетах подключений» KeeneticOS (public + ip global).
func (i Instance) IsExposedInNDMS() bool {
	if i.ExposeInNDMS == nil {
		return true
	}
	return *i.ExposeInNDMS
}

// EffectiveActivationMode возвращает нормализованный режим активации клиента ("always" | "auto").
func (i Instance) EffectiveActivationMode() string {
	if i.Role == RoleClient && i.ActivationMode == ActivationAuto {
		return ActivationAuto
	}
	return ActivationAlways
}

type ServerUser struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Password   string `json:"password"`
	Enabled    bool   `json:"enabled"`
	MaxWorkers int    `json:"maxWorkers"`
	AccountPin string `json:"accountPin,omitempty"`
	VKHash     string `json:"vkHash,omitempty"`
}

type DecodedLink struct {
	Engine              string          `json:"engine"`
	Name                string          `json:"name"`
	Host                string          `json:"host"`
	PeerPort            int             `json:"peerPort"`
	HasServerBinding    bool            `json:"hasServerBinding"`
	BindingProvider     string          `json:"bindingProvider,omitempty"`
	HasMDTT             bool            `json:"hasMdtt"`
	NeedsLocalAccount   bool            `json:"needsLocalAccount"`
	SuggestedAuthMode   string          `json:"suggestedAuthMode"`
	SuggestedClientConf json.RawMessage `json:"suggestedClientConf"`
}

type RuntimeStatus struct {
	ID          string `json:"id"`
	State       string `json:"state"` // "up" | "connecting" | "degraded" | "standby" | "stopped" | "error"
	PID         int    `json:"pid,omitempty"`
	IP          string `json:"ip,omitempty"`
	MTU         int    `json:"mtu,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	UptimeSec   int64  `json:"uptimeSec,omitempty"`
	Health      string `json:"health,omitempty"`      // "ok" | "degraded" | "paused"
	LastProbeAt int64  `json:"lastProbeAt,omitempty"` // unix timestamp последней сквозной пробы
	AutoReason  string `json:"autoReason,omitempty"`  // пояснение состояния режима «Авто (при ограничениях)»
}

type AccountWithSecret struct {
	Meta   accounts.AccountMeta
	Secret accounts.AccountSecret
}

type BinaryLookup func(engine, binName string) string

type TurnFetcher func(ctx context.Context, accountID string, bypassCache bool) (u, p string, urls []string, err error)

// EngineAdapter — единый контракт для протокольных движков (mrtt, qwdtt).
type EngineAdapter interface {
	Name() string
	RequiredBinaries(role string, cfg json.RawMessage) []string
	DecodeLink(raw string) (*DecodedLink, error)
	EncodeUserLink(inst *Instance, user *ServerUser, stateDir string) (string, error)
	BuildClientSpec(ctx context.Context, inst *Instance, tunSockPath, runDir string, bins BinaryLookup, fetchTurn TurnFetcher) (*runtime.ProcessSpec, error)
	BuildServerSpec(ctx context.Context, inst *Instance, stateDir string, bins BinaryLookup, accs []AccountWithSecret) (*runtime.ProcessSpec, ServerFirewallPorts, error)
	HandleControlLine(ctx context.Context, inst *Instance, line string, stdin io.Writer, fetchTurn TurnFetcher, onRawConf func(ip, dns string, mtu int)) error
	FatalLogSignatures() []string
}

type ServerFirewallPorts struct {
	UDPPort          int
	ExtraUDPPorts    []int
	InternalUDPPorts []int // локальные loopback-порты процесса (например WG 127.0.0.1:56001) — НЕ открываются в INPUT, но исключаются при проверке занятости
	TCPPort          int
	MTU              int // MTU серверного OpkgTunN (0 = 1300 по умолчанию)
	Subnet           string
	NATOutIface      string
	AccessMode       string // "full" (default) | "internet" (изоляция LAN 192.168.0.0/16, 172.16.0.0/12)
	DNSMode          string // "auto" | "custom" | "passthrough"
	DNSTarget        string // "IP:port" (в auto пусто — подставляется Bridge0:53 или gwIP:53)
	DNSIntercept     *bool  // nil = true
}

type Registry struct {
	mu       sync.RWMutex
	adapters map[string]EngineAdapter
}

func NewRegistry(adapters ...EngineAdapter) *Registry {
	r := &Registry{adapters: make(map[string]EngineAdapter)}
	for _, a := range adapters {
		r.adapters[a.Name()] = a
	}
	return r
}

func (r *Registry) Get(name string) (EngineAdapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[name]
	return a, ok
}

func (r *Registry) DecodeAny(raw string) (*DecodedLink, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var lastErr error
	for _, a := range r.adapters {
		if dec, err := a.DecodeLink(raw); err == nil {
			return dec, nil
		} else {
			lastErr = err
		}
	}
	return nil, lastErr
}
