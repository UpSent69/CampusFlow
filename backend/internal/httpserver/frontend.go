package httpserver

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// WithFrontend serves the compiled site alongside the existing API.
func WithFrontend(api http.Handler, files fs.FS) (http.Handler, error) {
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "api" || strings.HasPrefix(name, "api/") ||
			name == "health" || strings.HasPrefix(name, "health/") ||
			(r.Method != http.MethodGet && r.Method != http.MethodHead) {
			api.ServeHTTP(w, r)
			return
		}

		info, err := fs.Stat(files, name)
		if err == nil && info.Mode().IsRegular() {
			http.ServeFileFS(w, r, files, name)
			return
		}
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, files, "index.html")
	}), nil
}
