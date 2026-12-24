package api

import (
	"net/http"

	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/backup"
	"github.com/nikpsov/keenloom/internal/components"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/keendnscloud"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
	"github.com/nikpsov/keenloom/internal/updateproxy"
	"github.com/nikpsov/keenloom/internal/updater"
)

type ServerConfig struct {
	UpdateProxies     updateproxy.Registry
	Settings          *config.SettingsStore
	Authenticator     auth.Authenticator
	RouterLimiterFile string
	DevNoAuth         bool
	MemInfoFn         func() (totalMB, freeMB int)
	NDMS              *ndms.Client
	OpkgTun           *ndms.OpkgTunManager
	Exits             *exitreg.Registry
	HooksInstalled    bool
	Components        *components.Manager
	Updater           *updater.Updater
	Backups            *backup.Manager
	KeenDNSCloud       *keendnscloud.Manager
	UpdateRouteTracker *netctrl.UpdateRouteTracker
	SSE                *SSEHub
	LogsDir           string
	EntwareArch       string
}

type Server struct {
	system   *SystemHandlers
	handler  http.Handler
	sse      *SSEHub
	sessions *auth.SessionStore
}

func NewServer(cfg ServerConfig) *Server {
	sessions := auth.NewSessionStore(auth.DefaultSessionTTL)
	sse := cfg.SSE
	if sse == nil {
		sse = NewSSEHub()
	}
	authH := NewAuthHandlers(cfg.Authenticator, sessions, cfg.RouterLimiterFile, cfg.DevNoAuth)
	authH.SetNDMS(cfg.NDMS)
	sysH := NewSystemHandlers(cfg.Settings, sse, cfg.NDMS, cfg.OpkgTun, cfg.Exits, cfg.Updater, cfg.HooksInstalled, cfg.MemInfoFn)
	sysH.SetDiagnostics(cfg.Components, cfg.LogsDir, cfg.EntwareArch)
	sysH.proxies = cfg.UpdateProxies
	sysH.SetBackups(cfg.Backups)
	sysH.SetKeenDNSCloud(cfg.KeenDNSCloud)
	sysH.SetUpdateRouteTracker(cfg.UpdateRouteTracker)
	compH := NewComponentHandlers(cfg.Components)

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/system/info", sysH.Info)
	protected.HandleFunc("GET /api/system/resources", sysH.Resources)
	protected.HandleFunc("GET /api/system/recording", sysH.Recording)
	protected.HandleFunc("POST /api/system/recording/{action}", sysH.Recording)
	protected.HandleFunc("GET /api/system/recording/report", sysH.Recording)
	protected.HandleFunc("GET /api/system/logs", sysH.ServiceLogs)
	protected.HandleFunc("GET /api/system/diagnostics/logs", sysH.DownloadDiagnostics)
	protected.HandleFunc("GET /api/system/external-host", sysH.ExternalHost)
	protected.HandleFunc("GET /api/system/dns-info", sysH.DNSInfo)
	protected.HandleFunc("GET /api/ndms/policies", sysH.Policies)
	protected.HandleFunc("GET /api/settings", sysH.GetSettings)
	protected.HandleFunc("PATCH /api/settings", sysH.PatchSettings)
	protected.HandleFunc("GET /api/system/keendns-cloud", sysH.GetKeenDNSCloud)
	protected.HandleFunc("PUT /api/system/keendns-cloud", sysH.PutKeenDNSCloud)
	protected.HandleFunc("GET /api/system/update", sysH.CheckUpdate)
	protected.HandleFunc("GET /api/system/update/connections", sysH.ListUpdateConnections)
	protected.HandleFunc("GET /api/system/update/route-status", sysH.GetUpdateRouteStatus)
	protected.HandleFunc("GET /api/system/update/branches", sysH.ListUpdateBranches)
	protected.HandleFunc("GET /api/system/update/changelog", sysH.UpdateChangelog)
	protected.HandleFunc("POST /api/system/update/apply", sysH.ApplyUpdate)
	protected.HandleFunc("POST /api/system/restart", sysH.RestartService)
	protected.HandleFunc("GET /api/system/backups/sections", sysH.BackupSections)
	protected.HandleFunc("POST /api/system/backups/export", sysH.BackupExport)
	protected.HandleFunc("POST /api/system/backups/inspect", sysH.BackupInspect)
	protected.HandleFunc("POST /api/system/backups/restore", sysH.BackupRestore)
	protected.HandleFunc("GET /api/system/snapshots", sysH.ListSnapshots)
	protected.HandleFunc("GET /api/system/snapshots/{id}/download", sysH.DownloadSnapshot)
	protected.HandleFunc("DELETE /api/system/snapshots/{id}", sysH.DeleteSnapshot)
	protected.HandleFunc("GET /api/components", compH.List)
	protected.HandleFunc("POST /api/components/refresh", compH.Refresh)
	protected.HandleFunc("POST /api/components/{id}/install", compH.Install)
	protected.HandleFunc("POST /api/components/{id}/uninstall", compH.Uninstall)
	protected.HandleFunc("POST /api/components/{id}/enable", compH.Enable)
	protected.HandleFunc("POST /api/components/{id}/disable", compH.Disable)
	protected.HandleFunc("POST /api/components/{id}/artifacts/{engine}/install", compH.InstallArtifact)
	protected.HandleFunc("POST /api/components/{id}/artifacts/{engine}/upload", compH.UploadArtifact)
	protected.HandleFunc("DELETE /api/components/{id}/artifacts/{engine}", compH.DeleteArtifact)
	protected.Handle("GET /api/events", sse)

	if cfg.Components != nil {
		cfg.Components.MountAPIs(protected, func(modID string, next http.Handler) http.Handler {
			return requireComponentActive(cfg.Components, modID, next)
		})
	}

	root := http.NewServeMux()
	root.HandleFunc("GET /api/auth/status", authH.Status)
	root.HandleFunc("POST /api/auth/login", authH.Login)
	root.HandleFunc("POST /api/auth/logout", authH.Logout)
	if cfg.Components != nil {
		isAdmin := func(r *http.Request) bool {
			return auth.IsAdminRequest(sessions, cfg.DevNoAuth, r)
		}
		cfg.Components.MountPublicAPIs(root, isAdmin, func(modID string, next http.Handler) http.Handler {
			return requireComponentActive(cfg.Components, modID, next)
		})
	}
	root.Handle("/api/", auth.RequireSession(sessions, cfg.DevNoAuth, protected))
	root.Handle("/", frontendHandler())

	return &Server{
		system:   sysH,
		handler:  root,
		sse:      sse,
		sessions: sessions,
	}
}

func (s *Server) Handler() http.Handler { return s.handler }
func (s *Server) SSE() *SSEHub          { return s.sse }
func (s *Server) Close()                { s.system.recorder.Close(); s.sse.Close() }
