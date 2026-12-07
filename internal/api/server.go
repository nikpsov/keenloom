package api

import (
	"net/http"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/instances"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/turnbroker"
	"github.com/nikpsov/keenloom/internal/updater"
)

type ServerConfig struct {
	Settings          *config.SettingsStore
	Authenticator     auth.Authenticator
	RouterLimiterFile string
	DevNoAuth         bool
	MemInfoFn         func() (totalMB, freeMB int)
	NDMS              *ndms.Client
	OpkgTun           *ndms.OpkgTunManager
	Exits             *exitreg.Registry
	HooksInstalled    bool
	Vault             *accounts.Vault
	Broker            *turnbroker.Broker
	Cores             *cores.Manager
	Instances         *instances.Manager
	Updater           *updater.Updater
	SSE               *SSEHub
}

type Server struct {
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
	sysH := NewSystemHandlers(cfg.Settings, sse, cfg.NDMS, cfg.OpkgTun, cfg.Exits, cfg.Updater, cfg.HooksInstalled, cfg.MemInfoFn)
	accH := NewAccountHandlers(cfg.Vault, cfg.Broker, sse)
	coreH := NewCoreHandlers(cfg.Cores, cfg.Settings, sse)
	instH := NewInstanceHandlers(cfg.Instances)

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/system/info", sysH.Info)
	protected.HandleFunc("GET /api/system/external-host", sysH.ExternalHost)
	protected.HandleFunc("GET /api/ndms/policies", sysH.Policies)
	protected.HandleFunc("GET /api/settings", sysH.GetSettings)
	protected.HandleFunc("PATCH /api/settings", sysH.PatchSettings)
	protected.HandleFunc("GET /api/system/update", sysH.CheckUpdate)
	protected.HandleFunc("GET /api/system/update/branches", sysH.ListUpdateBranches)
	protected.HandleFunc("POST /api/system/update/apply", sysH.ApplyUpdate)
	protected.HandleFunc("POST /api/system/restart", sysH.RestartService)
	protected.HandleFunc("GET /api/accounts", accH.List)
	protected.HandleFunc("POST /api/accounts/import", accH.Import)
	protected.HandleFunc("POST /api/accounts/vk-qr/start", accH.VKQRStart)
	protected.HandleFunc("GET /api/accounts/vk-qr/{sid}", accH.VKQRPoll)
	protected.HandleFunc("POST /api/accounts/vk-qr/{sid}/validate", accH.VKQRValidate)
	protected.HandleFunc("POST /api/accounts/vkteams/test", accH.TestVKTeams)
	protected.HandleFunc("POST /api/accounts/{id}/check", accH.Check)
	protected.HandleFunc("PATCH /api/accounts/{id}", accH.Patch)
	protected.HandleFunc("DELETE /api/accounts/{id}", accH.Delete)
	protected.HandleFunc("GET /api/extension/download", accH.DownloadExtension)
	protected.HandleFunc("GET /api/cores", coreH.List)
	protected.HandleFunc("POST /api/cores/refresh", coreH.Refresh)
	protected.HandleFunc("POST /api/cores/{engine}/install", coreH.Install)
	protected.HandleFunc("POST /api/cores/{engine}/upload", coreH.Upload)
	protected.HandleFunc("DELETE /api/cores/{engine}", coreH.Delete)
	protected.HandleFunc("POST /api/links/decode", instH.DecodeLink)
	protected.HandleFunc("GET /api/instances", instH.List)
	protected.HandleFunc("GET /api/instances/suggest", instH.Suggest)
	protected.HandleFunc("POST /api/instances", instH.Create)
	protected.HandleFunc("PATCH /api/instances/{id}", instH.Update)
	protected.HandleFunc("DELETE /api/instances/{id}", instH.Delete)
	protected.HandleFunc("POST /api/instances/{id}/start", instH.Start)
	protected.HandleFunc("POST /api/instances/{id}/stop", instH.Stop)
	protected.HandleFunc("POST /api/instances/{id}/restart", instH.Restart)
	protected.HandleFunc("GET /api/instances/{id}/logs", instH.Logs)
	protected.HandleFunc("POST /api/instances/{id}/users", instH.AddUser)
	protected.HandleFunc("PATCH /api/instances/{id}/users/{uid}", instH.UpdateUser)
	protected.HandleFunc("POST /api/instances/{id}/users/{uid}/rotate-key", instH.RotateUserKey)
	protected.HandleFunc("DELETE /api/instances/{id}/users/{uid}", instH.DeleteUser)
	protected.HandleFunc("GET /api/instances/{id}/users/{uid}/link", instH.UserLink)
	protected.Handle("GET /api/events", sse)

	root := http.NewServeMux()
	root.HandleFunc("GET /api/auth/status", authH.Status)
	root.HandleFunc("POST /api/auth/login", authH.Login)
	root.HandleFunc("POST /api/auth/logout", authH.Logout)
	root.Handle("/api/", auth.RequireSession(sessions, cfg.DevNoAuth, protected))
	root.Handle("/", frontendHandler())

	return &Server{
		handler:  root,
		sse:      sse,
		sessions: sessions,
	}
}

func (s *Server) Handler() http.Handler { return s.handler }
func (s *Server) SSE() *SSEHub          { return s.sse }
func (s *Server) Close()                { s.sse.Close() }
