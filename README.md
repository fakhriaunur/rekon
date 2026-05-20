# rekon

**v0.1.0** — Daily-close treasury reconciliation system for IDR deposits with XIDR linkage.

Compares one external bank statement CSV against one internal ledger CSV export using a deterministic three-pass matching engine. Separates matches from residual breaks and provides an investigation workflow for resolution. Built as an interview-ready tracer bullet.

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
| `just test-fast` | Run tests without race (faster) |
| `just test-pkg pkg="..."` | Run tests matching a pattern |
| `just lint` | Run `go vet` |
| `just run` | Start the application server |
| `just db-up` | Start Postgres via Docker Compose |
| `just db-down` | Stop Postgres |
| `just db-reset` | Destroy and recreate Postgres data |
| `just clean` | Clean build artifacts |

## Demo Fixtures

CSV fixture pairs in `testdata/` cover all reconciliation scenarios:

| Pair | Description | Expected |
|------|-------------|----------|
| `bank_all.csv` / `ledger_all.csv` | Comprehensive: all match types + break types | 4 matched, 3 breaks, ~67% match rate |
| `bank_perfect.csv` / `ledger_perfect.csv` | Two fully matching records | 2 matched, 0 breaks, 100% |
| `bank.csv` / `ledger.csv` | Partial coverage with orphans | 1 matched, 4 breaks, 20% |

Upload these through the intake UI (`/intake`) to verify the reconciliation pipeline end-to-end.

## Tracer Bullet Story

1. Treasury analyst opens rekon and navigates to **New Reconciliation Run**
2. Uploads a bank statement CSV and an internal ledger CSV — schema validation surfaces rejections inline
3. When both files are valid, clicks **Start Reconciliation**
4. Engine executes three deterministic passes and produces immutable results
5. Run detail page shows match rate KPI, matched pairs with rule attribution, and residual breaks with reasons
6. Analyst investigates each break: assigns owners, transitions status, adds timestamped comments
7. Run history lists all completed runs; any run's snapshot can be re-inspected

## Architecture

```
cmd/rekond/          — Process entrypoint (chi router, htmx UI)
internal/
  money/             — Financial value types (Amount, Currency) using decimal arithmetic
  recon/             — Pure reconciliation core (FCIS) — zero I/O
  ingest/            — CSV intake, schema validation, record normalization
  app/               — Application orchestration (sessions, run creation, summary formatting)
  api/               — HTTP handlers and embedded HTML templates
  repo/              — In-memory persistence adapters
  investigation/     — Break workflow state machine
web/
  static/            — Pinned assets (htmx)
db/
  migrations/        — Postgres schema (001_initial.sql)
testdata/            — Demo CSV fixture pairs
```

### Key Design Decisions

- **FCIS (Functional Core, Imperative Shell)** — `internal/recon` contains no I/O. No database calls, no HTTP handlers, no file reads. All inputs arrive as normalized typed records. All outputs are deterministic given identical inputs and rule configuration. Verified with rapid property tests.

- **Deterministic matching** — Three-pass priority pipeline: (1) exact reference match, (2) amount + configurable date window match, (3) tolerance match by absolute amount and basis points. Each record appears in exactly one outcome bucket — match or break seed, never both, never zero.

- **Immutable run snapshots** — Reconciliation outcomes are historical facts that never rewrite. Input and rule fingerprints (SHA-256) provide auditability. Subsequent runs don't affect prior snapshots.

- **Break workflow state machine** — Statuses: open → under review → resolved → closed (with reopen paths). Owner assignment, timestamped comments, validated transitions.

- **htmx-driven UI** — Server-rendered HTML with htmx for progressive enhancement. No JavaScript framework. CSV report download.

## Scope

- Single **source pair**: IDR bank statement ↔ IDR internal ledger (XIDR linkage documented in config)
- CSV ingestion with schema validation, row-level rejection accounting, and inline error display
- Configurable matching rules (exact ref, date window, absolute tolerance, BPS tolerance)
- Break classification: orphan external, orphan internal, amount mismatch
- Break investigation: owner assignment, status transitions, timestamped comments
- Immutable run snapshots with input/rule fingerprints
- Minimal dashboard centered on match rate
- Run history with newest-first listing
- CSV report download per run

## Non-Goals (v0.1.0)

- BigQuery or dbt reporting stack
- Live blockchain RPC ingestion
- Maker-checker approval flow
- ERP posting or journal export
- Multi-entity support
- Redis caching
- Authentication or multi-tenancy

## Project Conventions

- **SemVer** starting at `0.1.0`
- **Conventional Commits**
- **FCIS** — pure matching core stays free of I/O
- **Rule priority**: exact reference → amount+date window → tolerance
- Application port: `3100` · Postgres port: `55432`
- Module path: `github.com/fakhriaunur/rekon`

## License

Proprietary — internal use.
