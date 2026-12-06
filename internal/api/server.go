package api

import (
	"net/http"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/turnbroker"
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
}

type Server struct {
	handler  http.Handler
	sse      *SSEHub
	sessions *auth.SessionStore
}

func NewServer(cfg ServerConfig) *Server {
	sessions := auth.NewSessionStore(auth.DefaultSessionTTL)
	sse := NewSSEHub()
	authH := NewAuthHandlers(cfg.Authenticator, sessions, cfg.RouterLimiterFile, cfg.DevNoAuth)
	sysH := NewSystemHandlers(cfg.Settings, sse, cfg.NDMS, cfg.OpkgTun, cfg.Exits, cfg.HooksInstalled, cfg.MemInfoFn)
	accH := NewAccountHandlers(cfg.Vault, cfg.Broker, sse)

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/system/info", sysH.Info)
	protected.HandleFunc("GET /api/ndms/policies", sysH.Policies)
	protected.HandleFunc("GET /api/settings", sysH.GetSettings)
	protected.HandleFunc("PATCH /api/settings", sysH.PatchSettings)
	protected.HandleFunc("GET /api/accounts", accH.List)
	protected.HandleFunc("POST /api/accounts/import", accH.Import)
	protected.HandleFunc("POST /api/accounts/{id}/check", accH.Check)
	protected.HandleFunc("PATCH /api/accounts/{id}", accH.Patch)
	protected.HandleFunc("DELETE /api/accounts/{id}", accH.Delete)
	protected.HandleFunc("GET /api/extension/download", accH.DownloadExtension)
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
