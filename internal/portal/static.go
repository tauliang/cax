package portal

import (
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
)

// Static content is confined to the configured build directory; directories,
// dotfiles, and unknown application/API routes never expose a file listing.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	for _, prefix := range []string{"/api", "/auth", "/launch", "/internal", "/operator"} {
		if r.URL.Path == prefix || strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
	}
	if s.opts.WebDir == "" {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			http.NotFound(w, r)
			return
		}
	}
	if name == "" {
		name = "index.html"
	}
	root, err := os.OpenRoot(s.opts.WebDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil && path.Ext(name) == "" {
		name = "index.html"
		file, err = root.Open(name)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(name, "assets/") && (path.Ext(name) == ".js" || path.Ext(name) == ".css") {
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Header.Get("Range") == "" && acceptsGzip(r.Header.Get("Accept-Encoding")) {
			if compressed, err := root.Open(name + ".gz"); err == nil {
				defer compressed.Close()
				if metadata, err := compressed.Stat(); err == nil && metadata.Mode().IsRegular() {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
					http.ServeContent(w, r, name, metadata.ModTime(), compressed)
					return
				}
			}
		}
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func acceptsGzip(header string) bool {
	for _, item := range strings.Split(header, ",") {
		parts := strings.Split(item, ";")
		if strings.TrimSpace(strings.ToLower(parts[0])) != "gzip" {
			continue
		}
		q := 1.0
		for _, param := range parts[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || key != "q" {
				q = 0
				break
			}
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil || parsed < 0 || parsed > 1 {
				q = 0
				break
			}
			q = parsed
		}
		return q > 0
	}
	return false
}
