# rekon

**v0.1.0** — Daily-close treasury reconciliation system for IDR deposits with XIDR linkage.

Reconciles one external bank statement CSV against one internal ledger CSV export using deterministic matching rules. Built as an interview-ready tracer bullet.

## Quick Start

### Prerequisites

- Go 1.26.3+
- Docker & Docker Compose
- `just` command runner

### Setup

```bash
# 1. Install dependencies
just install

# 2. Start Postgres (port 55432)
just db-up

# 3. Run the application (port 3100)
just run
```

Open [http://localhost:3100](http://localhost:3100).

### Available Commands

| Command | Description |
|---------|-------------|
| `just install` | Tidy Go module dependencies |
| `just build` | Build all packages |
| `just test` | Run all tests with race detector |
| `just lint` | Run `go vet` |
| `just run` | Start the application server |
| `just db-up` | Start Postgres via Docker Compose |
| `just db-down` | Stop Postgres |
| `just db-reset` | Destroy and recreate Postgres data |
| `just clean` | Clean build artifacts |

## Architecture

```
cmd/rekond/          — Process entrypoint
internal/
  money/             — Financial value types (Amount, Currency)
  recon/             — Pure reconciliation core (FCIS)
  ingest/            — CSV intake and normalization
  app/               — Application orchestration
  api/               — HTTP handlers
  repo/              — Persistence adapters
  investigation/     — Break workflow state
web/
  static/            — Pinned assets (htmx)
db/
  migrations/        — SQL migration files
```

## Project Conventions

- **SemVer** starting at `0.1.0`
- **Conventional Commits**
- **FCIS** — pure matching core in `internal/recon` stays free of I/O
- **Rule priority**: exact reference → amount+date window → tolerance
- **Immutable run snapshots** — historical facts never rewritten

## Mission Boundaries

- Application port: `3100`
- Postgres port: `55432`
- No Redis
- No multi-entity support in v0.1.0

## License

Proprietary — internal use.
