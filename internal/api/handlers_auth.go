package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/auth"
)

const loginFailureDelay = 300 * time.Millisecond

type AuthHandlers struct {
	authenticator auth.Authenticator
	sessions      *auth.SessionStore
	ipThrottle    *auth.LoginThrottle
	routerLimit   *auth.RouterLimiter
	devNoAuth     bool
	failureDelay  time.Duration
}

func NewAuthHandlers(
	authenticator auth.Authenticator,
	sessions *auth.SessionStore,
	routerLimiterFile string,
	devNoAuth bool,
) *AuthHandlers {
	return &AuthHandlers{
		authenticator: authenticator,
		sessions:      sessions,
		ipThrottle:    auth.NewLoginThrottle(),
		routerLimit:   auth.NewRouterLimiter(routerLimiterFile),
		devNoAuth:     devNoAuth,
		failureDelay:  loginFailureDelay,
	}
}

func (h *AuthHandlers) Status(w http.ResponseWriter, r *http.Request) {
	if h.devNoAuth {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"login":         "dev",
			"devMode":       true,
		})
		return
	}
	if ck, err := r.Cookie(auth.SessionCookieName); err == nil {
		if sess, ok := h.sessions.Get(ck.Value); ok {
			writeJSON(w, http.StatusOK, map[string]any{
				"authenticated": true,
				"login":         sess.Login,
				"expiresIn":     int(time.Until(sess.ExpiresAt).Seconds()),
			})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": false,
	})
}

func (h *AuthHandlers) Login(w http.ResponseWriter, r *http.Request) {
	ip := remoteIP(r)
	if retryAfter, blocked := h.ipThrottle.Begin(ip); blocked {
		writeRateLimited(w, retryAfter)
		return
	}
	defer h.ipThrottle.Done(ip)

	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректное тело запроса", "BAD_REQUEST")
		return
	}
	req.Login = strings.TrimSpace(req.Login)
	if req.Login == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "введите логин и пароль роутера", "BAD_REQUEST")
		return
	}

	if !h.devNoAuth {
		if retryAfter, blocked := h.routerLimit.Begin(); blocked {
			writeRateLimited(w, retryAfter)
			return
		}
		defer h.routerLimit.Done()

		if err := h.authenticator.Authenticate(r.Context(), req.Login, req.Password); err != nil {
			if errors.Is(err, auth.ErrInvalidCredentials) {
				h.routerLimit.Fail()
				h.ipThrottle.Fail(ip)
				if h.failureDelay > 0 {
					time.Sleep(h.failureDelay)
				}
				writeError(w, http.StatusUnauthorized, "неверный логин или пароль роутера", "AUTH_FAILED")
				return
			}
			writeError(w, http.StatusServiceUnavailable, "не удалось связаться с роутером: "+err.Error(), "ROUTER_UNAVAILABLE")
			return
		}
	}

	h.ipThrottle.Success(ip)
	token, err := h.sessions.Create(req.Login)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ошибка создания сессии", "INTERNAL")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(h.sessions.TTL().Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"login":   req.Login,
	})
}

func (h *AuthHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(auth.SessionCookieName); err == nil {
		h.sessions.Delete(ck.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func writeRateLimited(w http.ResponseWriter, retryAfter time.Duration) {
	secs := int(retryAfter.Seconds() + 0.999)
	if secs < 1 {
		secs = 1
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":      fmt.Sprintf("слишком много попыток, повторите через %d с", secs),
		"code":       "TOO_MANY_ATTEMPTS",
		"retryAfter": secs,
	})
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
