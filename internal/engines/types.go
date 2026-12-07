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
)

type Instance struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Role        string          `json:"role"`      // "client" | "server"
	Engine      string          `json:"engine"`    // "mrtt" | "qwdtt"
	Enabled     bool            `json:"enabled"`
	IfaceMode   string          `json:"ifaceMode"` // "rawtun"
	NDMSIface    string          `json:"ndmsIface,omitempty"`
	KernelIface  string          `json:"kernelIface,omitempty"`
	ExposeInNDMS *bool           `json:"exposeInNdms,omitempty"`
	Policies     []string        `json:"policies,omitempty"`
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
	ID        string `json:"id"`
	State     string `json:"state"` // "up" | "connecting" | "degraded" | "stopped" | "error"
	PID       int    `json:"pid,omitempty"`
	IP        string `json:"ip,omitempty"`
	MTU       int    `json:"mtu,omitempty"`
	LastError string `json:"lastError,omitempty"`
	UptimeSec int64  `json:"uptimeSec,omitempty"`
}

type AccountWithSecret struct {
	Meta   accounts.AccountMeta
	Secret accounts.AccountSecret
}

type ServerNetInfo struct {
	ExternalHost string
	StateDir     string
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
	UDPPort       int
	ExtraUDPPorts []int
	TCPPort       int
	Subnet        string
	NATOutIface   string
	AccessMode    string // "full" (default) | "internet" (изоляция LAN 192.168.0.0/16, 172.16.0.0/12)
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
