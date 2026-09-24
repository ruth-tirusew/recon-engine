# Reconciliation Engine — Architecture & Behavior

This document describes the **two-way GL ↔ Fineract reconciliation engine** implemented in `backend/internal/recon/`. It is the core detection layer that runs after CSV ingestion and produces structured **flags** (breaks) for operators to review.

For the broader product (ingestion, dashboard, actions, exports, position tracking), see the root [README](../README.md). For ledger triangulation when a third **repayments ledger** file is uploaded, see [Three-way engine](#related-engines) below.

---

## Table of contents

1. [Purpose and design principles](#purpose-and-design-principles)
2. [Architecture overview](#architecture-overview)
3. [Inputs and configuration](#inputs-and-configuration)
4. [Why matching uses account + date totals](#why-matching-uses-account--date-totals)
5. [Execution pipeline](#execution-pipeline)
6. [Issue codes and flag statuses](#issue-codes-and-flag-statuses)
7. [Evidence payloads](#evidence-payloads)
8. [Loan assignment](#loan-assignment)
9. [Variance conservation](#variance-conservation)
10. [Post-processing](#post-processing)
11. [Persistence and re-runs](#persistence-and-re-runs)
12. [Related engines](#related-engines)
13. [Source files](#source-files)

---

## Purpose and design principles

The engine answers one question for each batch:

> **Does every repayment posted in the GL have a corresponding Fineract transaction (and vice versa), after accounting for timing, split postings, and known operational patterns?**

Design constraints:

| Principle | Implication |
|-----------|-------------|
| **Detection only on the GL side** | The engine never writes journal entries. GL corrections happen outside this tool. |
| **Fineract is the loan system of record** | Remediation actions (when used) call Fineract loan APIs only. |
| **Aggregate truth, not row illusion** | A single customer repayment often appears as multiple GL lines (principal / interest / fee) and one Fineract line (or the reverse). Matching at row level produces tens of thousands of false breaks. |
| **Structured evidence** | Every flag carries JSON evidence (amounts, dates, loan IDs, matching basis) so triage does not depend on spreadsheet archaeology. |
| **Stable identity across re-runs** | Flags are fingerprinted and upserted so re-running recon on the same batch updates in place instead of duplicating rows. |

---

## Architecture overview

```
┌─────────────────┐     ┌──────────────────┐     ┌─────────────────────┐
│  GL CSV rows    │     │ Fineract CSV rows│     │ Connection profile  │
│  (batch store)  │     │  (batch store)   │     │ (tolerances,        │
└────────┬────────┘     └────────┬─────────┘     │  exclusions)        │
         │                         │               └──────────┬──────────┘
         └────────────┬────────────┘                          │
                      ▼                                        │
              ┌───────────────┐◄───────────────────────────────┘
              │  recon.Engine │
              │  .Run()       │
              └───────┬───────┘
                      │
         ┌────────────┼────────────┐
         ▼            ▼            ▼
   Pass 1–2      Pass 3a–3d     Pass 4–5
   (reference,   (account+date  (residual
    unassoc)      aggregates)    breaks,
                                 overpay)
                      │
                      ▼
              ┌───────────────┐
              │  []ReconFlag  │
              └───────┬───────┘
                      │
                      ▼
              ┌───────────────┐
              │  RunService   │  AssignFlagFingerprints → UpsertFlagsForRun
              └───────────────┘
```

### Package layout

| Package / file | Role |
|----------------|------|
| `recon/engine.go` | Main two-way engine: `Engine.Run()` |
| `recon/loan_assignment.go` | Loan-period index and GL→loan attribution |
| `recon/loan_level_match.go` | Pass 3d: cross-date pairing within a loan |
| `recon/fingerprint.go` | Stable flag identity for upsert |
| `recon/run_service.go` | Persists flags, supersedes stale ones |
| `recon/loan_integrity.go` | Separate pass: duplicate/erroneous reopen (not transaction recon) |
| `recon/threeway/` | Optional ledger + GL + Fineract triangulation |

The two-way engine and loan-integrity classifier share the `ReconFlag` model but run as separate batch jobs with disjoint issue-code sets.

---

## Inputs and configuration

### Entry point

```go
func (e *Engine) Run(
    batchID uuid.UUID,
    glRows, finRows []models.ReconBatchRow,
    now time.Time,
) (RunResult, error)
```

- **`glRows` / `finRows`**: Normalized JSON rows from ingestion (`NormalizedRow` unmarshals to `GLTransaction` / `FineractTransaction`).
- **`now`**: Reference clock for GL posting lag (`MISSING_IN_GL` → `AWAITING_GL_POSTING` vs confirmed break).

### Configuration (`recon.Config`)

| Field | Default | Source |
|-------|---------|--------|
| `DayDriftToleranceDays` | `1` | Connection profile |
| `GLPostingLagThresholdHours` | `48` | Connection profile |
| `Exclusions` | empty | Connection profile (`ReconExclusions`) |

Built via `ConfigFromProfile(*models.ConnectionProfile)`.

### GL pre-filter (before matching)

`filterGLRows` drops GL rows whose transaction code is out of scope:

- **Allowlist**: `IncludedGLTrnCodes` — only listed codes pass (if non-empty).
- **Blocklist**: `ExcludedGLTrnCodes` — listed codes are dropped.
- **Effective code**: `TrnCode` field, or `Narration` if `TrnCode` is blank (`EffectiveGLTrnCode`).

Excluded rows are counted in `RunResult.GLExcludedByTrnCode` and never enter matching.

### Column mappings (ingestion)

The engine only sees canonical fields. How CSV headers become those fields is data, not code:

- `ingestion/schema.go` defines the canonical fields per source (GL, Fineract, Ledger), which are required, and the built-in header candidates used for **auto-detect**.
- A **column mapping** (`column_mappings` table, managed on the *Mappings* page or `/api/v1/mappings`) maps each field to a CSV header and can supply a constant default value. A header left unmapped falls back to one named exactly like the field. When a mapping is used, the built-in candidates are ignored.
- On upload, each file uses the mapping ID sent in `gl_mapping_id` / `fineract_mapping_id` / `ledger_mapping_id`. The value `auto` forces auto-detect, and omitting the field uses the source's default mapping (auto-detect if none is set). The mapping used is recorded in `recon_batches.mapping_ids`.
- The raw row is stored with its original headers, for audit.

To onboard a new export layout, create a mapping. A new *canonical field* still needs a schema entry plus normalizer support.

### Key data fields used in matching

**GL (`GLTransaction`)**

| Field | Use |
|-------|-----|
| `AccountCode` | Join key to Fineract `gl_account_mapping`; aggregate bucket key |
| `ReferenceID` | Pass 1 reference match (with amount + account) |
| `EntryID` | Fallback reference for Pass 1 |
| `Amount` | All matching passes |
| `PostingDate` | Date bucket; day-drift calculation |

**Fineract (`FineractTransaction`)**

| Field | Use |
|-------|-----|
| `GLAccountMapping` | Join key to GL `account_code` |
| `TransactionID` | Pass 1 reference match; Fineract dedup |
| `Amount` | All matching passes |
| `TransactionDate` | Date bucket; day-drift calculation |
| `LoanID`, `ClientID` | Evidence and loan assignment |
| `LoanDisbursementDate` | Loan-period index |
| `TotalPayable` | Pass 5 overpayment detection |

### Amount comparison

All amount equality uses `amountEpsilon = 0.01` (see `loan_assignment.go`).

---

## Why matching uses account + date totals

### The split-posting problem

In production data, a single logical repayment routinely maps to:

- **Multiple GL lines** — e.g. principal (ANP) + interest/fee (APF) with different `reference_id`s and amounts.
- **One Fineract transaction** — total repayment amount with a single `transaction_id`.

Naive **row-by-row** matching treats each unmatched GL line as `MISSING_IN_FINERACT` and each unmatched Fineract line as `MISSING_IN_GL`, even when daily totals agree. On real exports this inflated `MISSING_IN_FINERACT` into the **tens of thousands** (see `TestEngineOnSampleData` guardrail: expect &lt; 5,000 after aggregate matching).

### The aggregate key

Because each GL account maps to one customer/loan in practice, the engine groups unmatched rows by:

```go
type acctDateKey struct {
    Account string  // GL account_code == Fineract gl_account_mapping
    Date    string  // YYYY-MM-DD calendar date
}
```

Evidence marks this basis as `"matching_basis": "customer_loan_date_total"`.

**Example** (from `TestSplitGLRowsMatchFineractDailyTotal`):

| Source | Lines | Total |
|--------|-------|-------|
| GL | 800 + 109 on same account/date | 909 |
| Fineract | one tx for 909 | 909 |

Result: **zero flags** — not two opposing missing flags.

When totals differ, only the **residual** is flagged (e.g. GL 1,000 vs Fineract 909 → one `MISSING_IN_FINERACT` for **91**, not separate flags for 800 and 200).

---

## Execution pipeline

Passes run in a fixed order. Rows matched in an earlier pass are excluded from later passes.

```
Pass 0   GL trn-code filter (exclusions)
Pass 1   Reference-level exact match
Pass 2   Unassociated GL accounts
         ── build glAgg / finAgg maps ──
Pass 3a  Same-day aggregate match
Pass 3b  Aggregate match with day drift
Pass 3d  Loan-level cross-date amount match
Pass 3c  Residual GL excess → MISSING_IN_FINERACT
Pass 4   Residual Fineract excess → MISSING_IN_GL
Pass 5   Loan lifecycle overpayment
Post     Informational date exclusions
```

> **Note:** Pass 3d runs before 3c in code so cross-date loan pairs are resolved before daily residual flags are raised.

---

### Pass 1 — Reference-level exact match

**When it helps:** GL `reference_id` (or `entry_id`) equals Fineract `transaction_id`, with the same amount and account.

**Match key:** `(reference, amount, account)`

**Behavior:**

- Marks both sides matched.
- If `|posting_date − transaction_date| > DayDriftToleranceDays`, raises **`DAY_DRIFT`** (severity medium, status OPEN).
- Does **not** raise missing flags — the pair is considered reconciled aside from drift.

Pass 1 is intentionally narrow. When references do not align (common for split GL lines), it is a no-op and Pass 3 handles the rows.

---

### Pass 2 — Unassociated GL accounts

For each unmatched GL row whose `account_code` does **not** appear in any Fineract `gl_account_mapping` in the batch:

1. Raises **`UNASSOCIATED_GL_ACCOUNT`** (high, OPEN).
2. Raises **`MISSING_IN_FINERACT`** with `assignment_status: unassigned`.
3. Marks the GL row matched so it **does not** enter account/date aggregates.

These are data-scope or mapping problems, not split-line artifacts.

---

### Aggregate construction

Remaining unmatched GL rows are summed into `glAgg[acctDateKey]`. Remaining unmatched Fineract transactions are summed into `finAgg[acctDateKey]`, tracking:

- `total`
- contributing `txIDs`, `loans`, `clients`
- underlying GL `entries` (for evidence)

---

### Pass 3a — Same-day aggregate match

For each GL aggregate bucket, if a Fineract aggregate exists on the **same** `(account, date)` with an **equal total**:

- Mark the GL group matched (`grp.indices = nil`).
- Mark Fineract consumed.
- **No flag** — clean match despite row-level splits.

---

### Pass 3b — Aggregate match with day drift

For GL groups still unmatched after 3a, search Fineract aggregates on the **same account** within ± `(DayDriftToleranceDays + 2)` calendar days for an equal total.

- On match: consume Fineract side, clear GL group.
- If drift distance **exceeds** tolerance: raise **`DAY_DRIFT`** with `matching_basis: customer_loan_date_total`, listing all matched GL entries and Fineract transaction IDs.

The extra +2 day search window allows pairing before deciding a break; only pairs beyond tolerance produce a drift flag.

---

### Pass 3d — Loan-level cross-date amount match

**File:** `loan_level_match.go`

Handles cases where **daily** totals disagree but the **loan** totals align because GL and Fineract recorded payments on different dates.

**Algorithm:**

1. Collect pending unmatched GL rows (still in unmatched aggregate groups).
2. Assign each to a loan via disbursement-period index (`assignLoan`).
3. Group pending Fineract txs by `loan_id` (same account, not yet consumed).
4. For each loan where **sum(GL) == sum(Fin)** and counts allow, pair rows **one-to-one by equal amount**.
5. Remove paired rows from aggregates; for pairs with drift beyond tolerance, raise **`DAY_DRIFT`** with `matching_basis: loan_level_amount`.

This prevents offsetting `MISSING_IN_FINERACT` + `MISSING_IN_GL` flags when the customer paid correctly but dates diverged.

---

### Pass 3c — Residual GL excess (`MISSING_IN_FINERACT`)

For each **still-unmatched** GL aggregate group:

```
diff = daily_gl_total − daily_fineract_total   (Fineract total on same account/date, if any)
```

| Condition | Action |
|-----------|--------|
| `diff ≤ ε` | Skip — Fineract excess handled in Pass 4 |
| `diff > ε` | Flag **`MISSING_IN_FINERACT`** for amount = `diff` |

**Loan attribution:**

| Fineract on same account/date? | Assignment |
|-------------------------------|------------|
| Yes, single loan | `loan_id` from Fineract; `assignment_status: assigned` |
| Yes, multiple loans | `assignment_status: ambiguous` + `candidate_loans` |
| No | Best-effort via disbursement-period index (`assignLoan`) |

If partial Fineract exists, the Fineract side is **consumed** — the matched portion is netted; only the excess is flagged.

Evidence always includes `daily_gl_total`, `daily_fineract_total`, `daily_difference`, and `matched_gl_entries`.

---

### Pass 4 — Residual Fineract excess (`MISSING_IN_GL`)

For each Fineract aggregate **not consumed**:

```
glTotal = daily GL total on same account/date (if GL group still unmatched)
diff    = daily_fineract_total − glTotal
```

| Condition | Action |
|-----------|--------|
| `diff ≤ ε` | Skip |
| `diff > ε`, age &lt; `GLPostingLagThresholdHours` | **`MISSING_IN_GL`**, status **`AWAITING_GL_POSTING`** (medium) |
| `diff > ε`, age ≥ threshold | **`MISSING_IN_GL`**, status **`OPEN`** (high), `reversal_eligible: true` |

When GL exists on the same date but is lower, Pass 3c already flagged the GL excess; Pass 4 nets against the full GL total and flags only the Fineract-side remainder.

---

### Pass 5 — Loan lifecycle overpayment (`OVERPAYMENT`)

After existence flags are built, the engine scans **all** Fineract transactions per loan:

```
total_paid    = sum(transaction amounts)
fin_overpaid  = total_paid − total_payable
mif_by_loan   = sum(MISSING_IN_FINERACT flag amounts) grouped by loan_id
```

| Scenario | Result |
|----------|--------|
| Loan fully paid in Fineract (`fin_overpaid ≤ ε`) but GL still has excess (`mif_by_loan > 0`) | Raise **`OVERPAYMENT`** (GL overpayment on closed loan); **drop** linked `MISSING_IN_FINERACT` flags for that loan |
| Fineract overpaid (`fin_overpaid > 0`) and linked MIF exists | Raise **`OVERPAYMENT`** for Fineract overpayment; drop redundant MIF |
| Fineract overpaid, no linked MIF | Raise **`OVERPAYMENT`** only |

This reclassifies “missing Fineract posting” into “customer/GL paid more than the loan cycle allows” when lifecycle data supports it.

---

### Post-processing — Informational exclusions

If the connection profile defines `ExcludedReconPeriods`, flags whose break dates fall in an excluded range are reclassified to status **`INFORMATIONAL`** with `excluded_recon_period: true` in evidence. They remain visible but are not actionable breaks.

---

## Issue codes and flag statuses

### Issue codes produced by the two-way engine

| Code | Direction / meaning | Typical severity | Typical status |
|------|---------------------|------------------|----------------|
| `DAY_DRIFT` | Matched pair, dates beyond tolerance | medium | OPEN |
| `MISSING_IN_FINERACT` | GL aggregate exceeds Fineract | high | OPEN |
| `MISSING_IN_GL` | Fineract aggregate exceeds GL | medium / high | AWAITING_GL_POSTING or OPEN |
| `UNASSOCIATED_GL_ACCOUNT` | GL account absent from Fineract batch | high | OPEN |
| `OVERPAYMENT` | Cumulative payments exceed `total_payable` | high | OPEN |

Managed issue-code list: `models.ReconEngineIssueCodes`.

### Flag statuses

| Status | Meaning |
|--------|---------|
| `OPEN` | Confirmed break requiring attention |
| `AWAITING_GL_POSTING` | Fineract tx likely ahead of GL batch posting |
| `RESOLVED` | Operator resolved (preserved on re-run upsert) |
| `SUPERSEDED` | Replaced by a newer run’s fingerprint set |
| `INFORMATIONAL` | Excluded period or non-actionable |

---

## Evidence payloads

Evidence is stored as JSON on each flag. Common fields by pass:

### Reference match / day drift (Pass 1)

- `gl_posting_date`, `fineract_tx_date`, `drift_days`, `tolerance_days`
- `reference_id`, `transaction_id`, `loan_id`, `client_id`, `amount`, `account_code`

### Aggregate match (Pass 3b / 3c / 4)

- `matching_basis`: `"customer_loan_date_total"`
- `daily_gl_total`, `daily_fineract_total`, `daily_difference`
- `matched_gl_entries` (array of GL line refs)
- `fineract_transaction_ids` (Pass 4)
- `assignment_status`, `assignment_reason`, `loan_id`, `candidate_loans`

### Loan-level drift (Pass 3d)

- `matching_basis`: `"loan_level_amount"`

### Missing in GL (Pass 4)

- `transaction_standing`: `"awaiting_gl_posting"` or `"confirmed_break"`
- `age_hours`, `lag_threshold_hours`
- `reversal_eligible` (when confirmed)

### Overpayment (Pass 5)

- `total_paid`, `total_payable`, `overpaid_amount`
- `converted_from_missing_in_fineract` when applicable
- `payments` / `transaction_ids`

The dashboard and export CSV surface a human-readable `evidence_summary` derived from these fields.

---

## Loan assignment

When GL rows cannot be tied to a Fineract transaction ID, the engine infers the loan from **disbursement periods** built from the Fineract batch.

### Building the index (`buildLoanPeriodIndex`)

1. For each loan in Fineract data, record `(loan_id, client_id, gl_account_mapping, disbursement_date)`.
2. Group loans by `(gl_account_mapping, client_id)`.
3. Sort by disbursement date; each loan’s **period** runs from its disbursement until the next loan’s disbursement (last loan is open-ended).

### Assigning a GL posting (`assignLoan`)

Given `(account, posting_date)`:

| Outcome | `assignment_status` |
|---------|---------------------|
| Exactly one period covers the date | `assigned` + `loan_id` |
| No period covers the date | `unassigned` |
| Multiple periods overlap | `ambiguous` + `candidate_loans` |

Assignment is used in Pass 3c (no Fineract on date) and Pass 3d (loan-level matching).

---

## Variance conservation

For each `(account, date)` bucket after matching, flag amounts obey a conservation identity:

```
Σ(MISSING_IN_FINERACT amounts) − Σ(MISSING_IN_GL amounts)
    = Σ(GL totals) − Σ(Fineract totals)
```

per bucket (excluding rows matched cleanly, unassociated accounts, overpayment reclassifications, and drift-only pairs).

**Intuition:**

- GL &gt; Fin on a date → one MIF flag for the difference.
- Fin &gt; GL on a date → one MIG flag for the difference.
- GL = Fin on a date → no missing flags (splits net to zero).

This is the sanity check used to verify that aggregate matching measures **true variance**, not **granularity mismatch**. Independent account-total diffs should reconcile to this net.

---

## Post-processing

| Step | Effect |
|------|--------|
| Overpayment reclassification | Converts redundant MIF → OVERPAYMENT; drops absorbed MIF flags |
| Date exclusions | OPEN → INFORMATIONAL for excluded calendar ranges |
| Fingerprint assignment | Stable hash before DB upsert |

---

## Persistence and re-runs

`RunService.UpsertReconFlags`:

1. `AssignFlagFingerprints` — SHA-256 over issue code, refs, amount, and evidence keys (excluding `reason`).
2. `UpsertFlagsForRun` — insert or update flags for the new run.
3. `SupersedeFlagsNotInFingerprints` — prior OPEN/AWAITING flags whose fingerprint disappeared are marked SUPERSEDED.

Resolved, superseded, and informational flags are **preserved** on upsert (`StatusPreservedOnReconUpsert`).

Re-running recon on the same batch is idempotent at the flag-identity level: unchanged breaks keep the same fingerprint; new data produces new or updated flags.

---

## Related engines

### Loan integrity (`loan_integrity.go`)

**Separate job** — not part of `Engine.Run`. Analyzes **client-level** loan timelines (multiple loans per client):

- `DUPLICATE_ACTIVE_LOAN`
- `ERRONEOUS_REOPEN`
- `needs_manual_review`

Does not compare GL amounts; complements transaction recon.

### Three-way engine (`recon/threeway/`)

When a **repayments ledger** CSV is uploaded alongside GL and Fineract:

- Anchors on ledger repayment events.
- Matches ledger ↔ Fineract ↔ GL on `(debit_account, amount, date window)`.
- Produces `MISSING_IN_LEDGER`, `ORPHAN_IN_*`, `THREE_WAY_AMOUNT_MISMATCH`.
- Can supersede conflicting two-way `MISSING_IN_FINERACT` flags for the same loan/amount when ledger evidence is authoritative.

Uses account+date GL aggregation similar to the two-way engine but with ledger as the third leg.

---

## Source files

| File | Responsibility |
|------|----------------|
| `engine.go` | Main pipeline, passes 1–5, exclusions |
| `loan_assignment.go` | Period index, `assignLoan`, `amountsEqual` |
| `loan_level_match.go` | Pass 3d |
| `fingerprint.go` | Flag fingerprinting |
| `run_service.go` | DB upsert, supersede, three-way dedupe |
| `loan_integrity.go` | Client loan timeline classifier |
| `engine_test.go` | Behavioral tests including split-line and aggregate cases |
| `threeway/engine.go` | Ledger triangulation |

---

## Quick reference — pass outcomes

| Situation | Outcome |
|-----------|---------|
| GL 800 + 109, Fin 909, same account/date | No flags (3a) |
| GL 1000, Fin 909, same account/date | MIF for 91 (3c) |
| GL 400, Fin 909, same account/date | MIG for 509 (4); no MIF |
| GL 909 on Dec 4, Fin 909 on Dec 6, same account | Match in 3b; DAY_DRIFT if beyond tolerance |
| GL and Fin equal per loan but different dates | Paired in 3d; possible DAY_DRIFT |
| Fin tx &lt; 48h old, no GL | MIG, AWAITING_GL_POSTING |
| GL account not in Fineract batch | UNASSOCIATED + MIF (Pass 2) |
| Loan paid off in Fineract, GL still posting | OVERPAYMENT; MIF dropped (Pass 5) |

---

*Last updated to reflect the engine as implemented in `backend/internal/recon/` (June 2026).*
