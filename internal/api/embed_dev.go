//go:build !embed_frontend

package api

import (
	"net/http"
)

func frontendHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("keenloom API running (dev build without -tags embed_frontend; run `npm run dev` in frontend/)\n"))
	})
}
