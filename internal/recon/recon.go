// Package recon is the pure reconciliation core for rekon.
//
// This package must remain free of I/O: no database calls, no HTTP handlers,
// no file reads, no CSV parsing. All inputs arrive as normalized typed records.
// All outputs are deterministic given identical inputs and rule configuration.
//
// Rule priority (fixed for v0.1.0):
//  1. Exact reference     — matching reference strings
//  2. Amount + date window — matching amounts and dates within a window
//  3. Tolerance            — matching amounts within absolute + bps tolerance
//
// Residual records classify into:
//   - orphan external   — unmatched external record
//   - orphan internal   — unmatched internal record
//   - amount mismatch   — linked records with amount difference beyond tolerance
package recon
