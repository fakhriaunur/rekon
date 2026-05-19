# rekon — daily-close treasury reconciliation system
# ──────────────────────────────────────────────────────

# ── Project ────────────────────────────────────────────
project := "rekon"
go_version := "1.26.3"

# ── Dependency  commands ───────────────────────────────

# Install / tidy dependencies.
install:
    go mod tidy

# ── Build  commands ────────────────────────────────────

# Build all packages.
build:
    go build ./...

# ── Test  commands ─────────────────────────────────────

# Run all tests with race detector.
test:
    go test ./... -count=1 -race -parallel=4

# Run tests without race (faster).
test-fast:
    go test ./... -count=1 -parallel=4

# Run tests matching a pattern (e.g. `just test-pkg internal/recon`).
test-pkg pkg="...":
    go test ./{{pkg}} -count=1 -v

# ── Lint  commands ─────────────────────────────────────

# Run go vet.
lint:
    go vet ./...

# ── Run  commands ──────────────────────────────────────

# Run the application server (requires Postgres).
run:
    go run ./cmd/rekond

# Run the application server with explicit port.
run-port port="3100":
    PORT={{port}} go run ./cmd/rekond

# ── Database  commands ─────────────────────────────────

# Start Postgres via Docker Compose.
db-up:
    docker compose up -d postgres

# Stop Postgres.
db-down:
    docker compose stop postgres

# Reset Postgres (destroy data).
db-reset:
    docker compose down -v
    docker compose up -d postgres

# Wait for Postgres health check.
db-wait:
    docker compose exec postgres pg_isready -U postgres -d rekon

# ── Utility  commands ──────────────────────────────────

# Show available targets.
default:
    @just --list

# Clean build artifacts.
clean:
    go clean ./...
