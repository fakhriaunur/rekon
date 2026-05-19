# rekon Demo Fixtures

Curated CSV fixture pairs for demo and validation of reconciliation scenarios.

## Fixture Pairs

### `bank_all.csv` / `ledger_all.csv`

Comprehensive fixture covering all match types with 6 records each:

| Record | Type | Expected Outcome |
|--------|------|------------------|
| INV-001 (100K, 2026-05-01) | Exact reference match (same ref, same amt) | Matched — exact reference |
| INV-002 (200K, 2026-05-02) | Bank-only, no matching ledger record | Break — orphan external |
| B001 (150K, 2026-05-01) / L001 (150K, 2026-05-03) | Same amount, dates within 3-day window | Matched — amount + date window |
| Tx01 (100K, 2026-05-01) / Tx99 (100500, 2026-05-10) | Different refs, diff amount within 1000 IDR tolerance | Matched — tolerance |
| O001 (250K) | Same ref on both sides (exact ref should take priority over date-window) | Matched — exact reference |
| AMT-001 (bank: 100K / ledger: 102K, 2026-05-01) | Same ref but amounts differ by 2000 (> 1000 tolerance) | Break — amount mismatch |
| INV-004 (250K, 2026-05-04) | Ledger-only, no matching bank record | Break — orphan internal |

**Expected summary (default config — exact ref, 3-day window, 1000 IDR tolerance, 10 bps):**
- 4 matched pairs (INV-001 exact, B001/L001 date-window, Tx01/Tx99 tolerance, O001 exact)
- 3 breaks (INV-002 orphan external, INV-004 orphan internal, AMT-001 amount mismatch)
- Match rate: 8 matched / (6 ext + 6 int) = 66.7%

### `bank_perfect.csv` / `ledger_perfect.csv`

Two fully matching record pairs for zero-break testing:

| Bank Ref | Ledger Ref | Amount | Date | Outcome |
|----------|------------|--------|------|---------|
| INV-001 | INV-001 | 100,000 | 2026-05-01 | Matched — exact reference |
| INV-002 | INV-002 | 200,000 | 2026-05-02 | Matched — exact reference |

**Expected:** 2 matched pairs, 0 breaks, 100% match rate.

### `bank.csv` / `ledger.csv`

Basic 3-record pair with partial match coverage:

| Bank Ref | Ledger Ref | Amount | Date | Outcome |
|----------|------------|--------|------|---------|
| INV-001 | INV-001 | 100,000 | 2026-05-01 | Matched — exact reference |
| INV-002 | — | 200,000 | 2026-05-02 | Break — orphan external |
| INV-003 | — | 150,000 | 2026-05-03 | Break — orphan external |
| — | INV-004 | 250,000 | 2026-05-04 | Break — orphan internal |
| — | INV-005 | 300,000 | 2026-05-05 | Break — orphan internal |

**Expected:** 1 matched pair, 4 breaks, 2 orphan external, 2 orphan internal, 20% match rate.
