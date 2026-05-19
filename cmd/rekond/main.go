package main

import (
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3100"
	}

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)

	// Health check.
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"status":"ok"}`)
	})

	// Pinned htmx asset — served from web/static.
	staticDir := findStaticDir()
	r.Get("/static/htmx.min.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(staticDir, "htmx.min.js"))
	})

	// Home page — landing point for smoke test.
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		tmpl := template.Must(template.New("home").Parse(homeTemplate))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = tmpl.Execute(w, nil)
	})

	addr := fmt.Sprintf(":%s", port)
	log.Printf("rekon starting on %s (Go %s)", addr, runtime.Version())
	if err := http.ListenAndServe(addr, r); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

// findStaticDir locates the web/static directory relative to the binary or
// the CWD so the server works both during development (go run) and after
// installation.
func findStaticDir() string {
	// Look relative to CWD first (common during development).
	if st, err := os.Stat("web/static"); err == nil && st.IsDir() {
		abs, _ := filepath.Abs("web/static")
		return abs
	}
	// Fallback: relative to the executable.
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("cannot locate executable: %v", err)
	}
	candidate := filepath.Join(filepath.Dir(exe), "..", "web", "static")
	if st, err := os.Stat(candidate); err == nil && st.IsDir() {
		abs, _ := filepath.Abs(candidate)
		return abs
	}
	log.Fatal("web/static directory not found")
	return ""
}

const homeTemplate = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>rekon</title>
  <script src="/static/htmx.min.js"></script>
</head>
<body>
  <h1>rekon</h1>
  <p>Daily-close treasury reconciliation system — v0.1.0</p>
  <p><a href="/health">health</a></p>
</body>
</html>`
