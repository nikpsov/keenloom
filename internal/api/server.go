package api

import (
	"net/http"

	"github.com/nikpsov/keenloom/internal/auth"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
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

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/system/info", sysH.Info)
	protected.HandleFunc("GET /api/ndms/policies", sysH.Policies)
	protected.HandleFunc("GET /api/settings", sysH.GetSettings)
	protected.HandleFunc("PATCH /api/settings", sysH.PatchSettings)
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
