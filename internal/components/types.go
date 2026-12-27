package components

import (
	"context"
	"net/http"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

type Category string

const (
	CategoryTunnels Category = "tunnels"
	CategoryRouting Category = "routing"
	CategoryTools   Category = "tools"
)

type State string

const (
	StateNotInstalled State = "not_installed"
	StateInstalling   State = "installing"
	StateActive       State = "active"
	StateDisabled     State = "disabled"
	StateError        State = "error"
)

// NavItem описывает пункт бокового меню, который отображается ТОЛЬКО когда компонент активен.
type NavItem struct {
	Group         Category `json:"group"`
	Order         int      `json:"order"`
	Label         string   `json:"label"`
	Href          string   `json:"href"`
	Icon          string   `json:"icon"`
	MatchPrefixes []string `json:"matchPrefixes"`
}

// Descriptor — статические метаданные компонента для каталога «Настройки → Компоненты».
type Descriptor struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Category        Category `json:"category"`
	Status          string   `json:"status"` // "stable" | "beta" | "experimental"
	Badge           string   `json:"badge,omitempty"`
	RequiresOSMajor int      `json:"requiresOsMajor,omitempty"`
	Dependencies    []string `json:"dependencies,omitempty"`
	ArtifactIDs     []string `json:"artifactIds,omitempty"`
	Nav             *NavItem `json:"nav,omitempty"`
}

// RuntimeSummary — краткая сводка активного компонента для бейджей меню, вкладок и Dashboard.
type RuntimeSummary struct {
	BadgeText   string         `json:"badgeText,omitempty"`
	UpdateCount int            `json:"updateCount,omitempty"`
	ActiveCount int            `json:"activeCount"`
	TotalCount  int            `json:"totalCount"`
	Health      string         `json:"health"` // "ok" | "degraded" | "idle" | "error"
	Counts      map[string]int `json:"counts,omitempty"`
}

// PlatformContext — платформенные сервисы, передаваемые модулю при инициализации.
type PlatformContext struct {
	Paths        config.Paths
	Settings     *config.SettingsStore
	NDMS         *ndms.Client
	OpkgTun      *ndms.OpkgTunManager
	IPv4Gate     *ndms.IPv4Gate
	Exits        *exitreg.Registry
	Firewall     *netctrl.FirewallManager
	WANBind      *netctrl.WANBindManager
	Cores        *cores.Manager
	PublishEvent func(event string, payload any)
}

// Module — единый контракт подключаемого компонента KeenLoom.
type Module interface {
	Descriptor() Descriptor
	Init(ctx context.Context, p PlatformContext) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	PurgeData(ctx context.Context) error
	MountAPI(mux *http.ServeMux)
	Summary() RuntimeSummary
}

// PublicAPIMounter — опциональный интерфейс для модулей, публикующих
// ограниченные read-only маршруты с собственной проверкой доступа (например, портал Хаба).
type PublicAPIMounter interface {
	MountPublicAPI(mux *http.ServeMux, isAdmin func(*http.Request) bool)
}

// CoreSummaryReporter reuses the already collected, read-only status of the module's cores.
type CoreSummaryReporter interface {
	SummaryWithCores([]cores.CoreStatus) RuntimeSummary
}

// ProcessRef описывает дочерний процесс, управляемый модулем KeenLoom (для мониторинга CPU/RAM).
type ProcessRef struct {
	PID       int    `json:"pid"`
	Component string `json:"component"`
	Role      string `json:"role"`
	Name      string `json:"name"`
}

// ProcessReporter — опциональный интерфейс модуля, сообщающий список своих запущенных процессов.
type ProcessReporter interface {
	RunningProcesses() []ProcessRef
}

// ComponentRecord — персистентное состояние компонента в components.json.
type ComponentRecord struct {
	Installed   bool      `json:"installed"`
	Enabled     bool      `json:"enabled"`
	InstalledAt time.Time `json:"installedAt,omitempty"`
}

// ComponentView — представление компонента для REST API и Web UI.
type ComponentView struct {
	Descriptor
	State       State              `json:"state"`
	Installed   bool               `json:"installed"`
	Enabled     bool               `json:"enabled"`
	InstalledAt *time.Time         `json:"installedAt,omitempty"`
	LastError   string             `json:"lastError,omitempty"`
	Cores       []cores.CoreStatus `json:"cores,omitempty"`
	Summary     *RuntimeSummary    `json:"summary,omitempty"`
}
