-- rekon v0.1.0 — initial schema
-- ────────────────────────────────────────────────────────────────
-- Run facts (immutable after write).
-- Mutable break workflow state is stored separately.

CREATE TABLE IF NOT EXISTS runs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at  TIMESTAMPTZ,
    status        TEXT NOT NULL DEFAULT 'validating'
        CHECK (status IN ('validating', 'ready', 'running', 'completed', 'failed')),
    bank_file     TEXT NOT NULL,
    ledger_file   TEXT NOT NULL
);

-- Immutable snapshot of reconciliation outcomes for a run.
CREATE TABLE IF NOT EXISTS snapshots (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id          UUID NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    captured_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    match_rate      NUMERIC(5,2) NOT NULL,
    matched_amount  NUMERIC(20,2) NOT NULL,
    unmatched_amount NUMERIC(20,2) NOT NULL,
    total_external  INT NOT NULL,
    total_internal  INT NOT NULL,
    matched_count   INT NOT NULL,
    break_count     INT NOT NULL,
    input_fingerprint  TEXT NOT NULL,
    rule_fingerprint   TEXT NOT NULL,
    outcomes        JSONB NOT NULL DEFAULT '[]',
    break_seeds     JSONB NOT NULL DEFAULT '[]'
);

-- Mutable break workflow cases.
CREATE TABLE IF NOT EXISTS breaks (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id        UUID NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    seed_id       TEXT NOT NULL,
    break_type    TEXT NOT NULL
        CHECK (break_type IN ('orphan_external', 'orphan_internal', 'amount_mismatch')),
    status        TEXT NOT NULL DEFAULT 'open'
        CHECK (status IN ('open', 'under_review', 'resolved', 'closed')),
    owner         TEXT,
    external_ref  TEXT,
    internal_ref  TEXT,
    external_amount NUMERIC(20,2),
    internal_amount NUMERIC(20,2),
    reason        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (run_id, seed_id)
);

-- Timestamped comments on break cases.
CREATE TABLE IF NOT EXISTS break_comments (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    break_id   UUID NOT NULL REFERENCES breaks(id) ON DELETE CASCADE,
    author     TEXT NOT NULL,
    message    TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_snapshots_run_id ON snapshots(run_id);
CREATE INDEX idx_breaks_run_id ON breaks(run_id);
CREATE INDEX idx_break_comments_break_id ON break_comments(break_id);
