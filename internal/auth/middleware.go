package auth

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

type ctxKey string

const sessionLoginKey ctxKey = "keenloom_login"

func LoginFromContext(ctx context.Context) string {
	v, _ := ctx.Value(sessionLoginKey).(string)
	return v
}

// IsAdminRequest возвращает true, если запрос авторизован валидной сессией администратора
// или включён режим devNoAuth.
func IsAdminRequest(sessions *SessionStore, devNoAuth bool, r *http.Request) bool {
	if devNoAuth {
		return true
	}
	if sessions == nil {
		return false
	}
	ck, err := r.Cookie(SessionCookieName)
	if err != nil {
		return false
	}
	_, ok := sessions.Get(ck.Value)
	return ok
}

// RequireSession проверяет cookie сессии и базовую CSRF-защиту Origin для мутаций.
func RequireSession(sessions *SessionStore, devNoAuth bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) && !sameOriginAllowed(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden origin","code":"FORBIDDEN_ORIGIN"}`))
			return
		}
		if devNoAuth {
			ctx := context.WithValue(r.Context(), sessionLoginKey, "dev")
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		ck, err := r.Cookie(SessionCookieName)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"требуется авторизация","code":"UNAUTHORIZED"}`))
			return
		}
		sess, ok := sessions.Get(ck.Value)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"сессия истекла","code":"UNAUTHORIZED"}`))
			return
		}
		ctx := context.WithValue(r.Context(), sessionLoginKey, sess.Login)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func sameOriginAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
