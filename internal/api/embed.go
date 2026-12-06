//go:build embed_frontend

package api

import (
	"compress/gzip"
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:web
var embeddedWeb embed.FS

func frontendHandler() http.Handler {
	sub, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		rel := strings.TrimPrefix(clean, "/")
		if rel == "" {
			rel = "index.html"
		}
		if serveEmbeddedFile(w, r, sub, rel) {
			return
		}
		// SPA fallback для клиентских маршрутов (/clients, /servers, /accounts, /cores, /settings).
		if !strings.Contains(path.Base(rel), ".") {
			if serveEmbeddedFile(w, r, sub, "index.html") {
				return
			}
		}
		http.NotFound(w, r)
	})
}

func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, rel string) bool {
	acceptGzip := strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")

	// Предсжатый .gz вариант (основной путь).
	if gzFile, err := fsys.Open(rel + ".gz"); err == nil {
		defer gzFile.Close()
		setContentHeaders(w, rel)
		if acceptGzip {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			_, _ = io.Copy(w, gzFile)
			return true
		}
		gr, err := gzip.NewReader(gzFile)
		if err != nil {
			return false
		}
		defer gr.Close()
		_, _ = io.Copy(w, gr)
		return true
	}

	// Несжатый файл (если есть).
	f, err := fsys.Open(rel)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	setContentHeaders(w, rel)
	_, _ = io.Copy(w, f)
	return true
}

func setContentHeaders(w http.ResponseWriter, rel string) {
	if ct := mime.TypeByExtension(filepath.Ext(rel)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if strings.HasPrefix(rel, "_app/immutable/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
}
