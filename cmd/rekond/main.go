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

	"github.com/fakhriaunur/rekon/internal/api"
	"github.com/fakhriaunur/rekon/internal/app"
	"github.com/fakhriaunur/rekon/internal/repo"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "3100"
	}

	// ── Services ──────────────────────────────────────────────

	intakeSvc := app.NewIntakeService("IDR")
	runStore := repo.NewRunStore()
	runSvc := app.NewRunService(runStore, "IDR")
	breakStore := repo.NewBreakStore()
	investigationSvc := app.NewAppInvestigationService(breakStore)

	handler, err := api.NewHandler(intakeSvc, runSvc, investigationSvc)
	if err != nil {
		log.Fatalf("cannot create handler: %v", err)
	}

	// ── Router ────────────────────────────────────────────────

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

	// Home page — landing point / dashboard.
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		tmpl := template.Must(template.New("home").Parse(homeTemplate))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = tmpl.Execute(w, nil)
	})

	// Intake flow routes.
	handler.RegisterIntakeRoutes(r)
	// Run detail routes.
	handler.RegisterRunRoutes(r)
	// Break investigation routes.
	handler.RegisterBreakRoutes(r)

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
  <style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #f5f5f5; color: #333; padding: 2rem; }
    .container { max-width: 800px; margin: 0 auto; }
    h1 { font-size: 1.5rem; margin-bottom: 0.25rem; }
    .subtitle { color: #666; font-size: 0.9rem; margin-bottom: 1.5rem; }
    .card { background: #fff; border: 1px solid #ddd; border-radius: 8px; padding: 1rem 1.5rem; margin-bottom: 1rem; }
    .card h2 { font-size: 1.1rem; margin-bottom: 0.5rem; }
    .card p { font-size: 0.85rem; color: #555; }
    .nav-list { list-style: none; }
    .nav-list li { margin-bottom: 0.5rem; }
    .nav-list a { display: block; padding: 0.75rem 1rem; background: #f8f9fa; border: 1px solid #e9ecef; border-radius: 6px; color: #0066cc; text-decoration: none; font-size: 0.9rem; }
    .nav-list a:hover { background: #e9ecef; }
  </style>
</head>
<body>
  <div class="container">
    <h1>rekon</h1>
    <p class="subtitle">Daily-close treasury reconciliation system — v0.1.0</p>

    <div class="card">
      <h2>Dashboard</h2>
      <p>No reconciliation runs yet. Create your first run to get started.</p>
    </div>

    <ul class="nav-list">
      <li><a href="/intake">+ New Reconciliation Run</a></li>
    </ul>

    <div class="card" style="margin-top:1rem;">
      <p><a href="/health" style="color:#888;font-size:0.8rem;">Health Check</a></p>
    </div>
  </div>
</body>
</html>`
