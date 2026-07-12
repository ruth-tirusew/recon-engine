# Reconciliation Engine

GL ↔ Fineract reconciliation service for loan operations teams.

**Stack:** Go (backend + recon engine) · SvelteKit (dashboard) · Postgres (recon store, audit log, position tracking)

---

## Why This Exists

Banks and MFIs run loan books in **Fineract** and post accounting entries to a separate **General Ledger (GL)**. Those two systems are updated on different schedules and through different pipelines, so discrepancies are routine: a repayment may appear in the GL before Fineract (or vice versa), dates may drift by a day, or a client may end up with overlapping loan records.

This tool exists to:

1. **Detect breaks systematically** — compare GL and Fineract exports in immutable batches instead of ad-hoc spreadsheet work.
2. **Classify issues with evidence** — every flag carries structured evidence (dates, amounts, loan IDs, assignment logic) so operators can triage without guessing.
3. **Remediate safely on the Fineract side only** — Fineract is the loan management system, not the GL. This service **never writes journal entries**. GL fixes happen outside this tool; Fineract-side fixes go through Fineract loan APIs with dry-run and manual approval by default.
4. **Produce audit-ready exports** — every batch can generate a mandatory CSV documenting open and resolved items, actions taken, and approvers.
5. **Track unresolved exposure over time** — a cumulative position and aging view surfaces breaks that are stalling, not just per-batch totals.

The design follows a deliberate trust order: **visibility and exports first, automation last**. Recon tooling earns trust in its detection layer before anyone lets it touch production loan records.

See `plan.md` for the full architecture rationale and phased build plan.

---

## What Has Been Built

All five planned phases are implemented:

| Phase | Scope | Status |
|-------|--------|--------|
| **1 — Ingestion** | CSV upload, schema validation, normalization, immutable batch storage | Done |
| **2 — Core recon** | Existence matching, day drift, loan-period assignment, read-only dashboard | Done |
| **3 — Loan integrity** | Multi-loan/client timeline analysis and classification | Done |
| **4 — Action layer** | Fineract API integration (dry-run + approval), batch export generation | Done |
| **5 — Position & rules** | Cumulative exposure, aging report, approval-gated automation rules (disabled by default) | Done |

Additional deliverables:

- **Connection profiles** — per-environment Fineract credentials (Basic or OAuth2/Keycloak), encrypted at rest, with configurable GL posting lag and day-drift tolerance.
- **SvelteKit dashboard** — upload, batch detail, flag register, position view, rules preview, and settings UI.
- **CLI utilities** — `make recon-batch` to re-run reconciliation on an existing batch; `make migrate` for schema migrations.
- **Backend tests** — ingestion parsing, recon engine, loan integrity, Fineract client, and crypto packages.

---

## How It Works

### End-to-end workflow

```
Upload GL + Fineract CSVs
        ↓
Validate & store immutable batch rows
        ↓
Run reconciliation (existence + day drift + loan assignment)
        ↓
Run loan integrity checks (duplicate / erroneous reopen)
        ↓
Review flags in dashboard → propose dry-run actions → approve & execute (optional)
        ↓
Generate export CSV → finalize batch → snapshot position
```

Upload automatically triggers recon and loan-integrity checks; the UI lands on the batch detail page when complete.

### Reconciliation engine

**Detailed documentation:** [docs/recon-engine.md](docs/recon-engine.md) — architecture, pass-by-pass behavior, aggregate matching rationale, issue codes, evidence, and variance conservation.

**Composite matching** — GL entries are matched to Fineract transactions on reference/transaction ID + amount + account mapping (not reference alone, to reduce false positives).

**Day drift** — when a pair matches but `posting_date` vs `transaction_date` exceeds tolerance (default 1 day, configurable per connection profile), a `DAY_DRIFT` flag is raised.

**Existence checks (both directions)**

- **GL → Fineract (`MISSING_IN_FINERACT`)** — GL entries with no matching Fineract transaction, including aggregate daily totals per client/loan/date when individual reference matching fails.
- **Fineract → GL (`MISSING_IN_GL`)** — Fineract transactions with no GL entry. Recent transactions younger than the GL posting lag threshold (default 48 hours) are flagged as `AWAITING_GL_POSTING` rather than confirmed breaks, because GL posting is often batch/delayed (T+1). Older items are reversal-eligible confirmed breaks.

**Loan-period assignment** — when GL and Fineract reference IDs differ, the engine assigns GL entries to loans using GL account mapping, client, and disbursement-date windows derived from the Fineract batch.

**Unassociated GL accounts (`UNASSOCIATED_GL_ACCOUNT`)** — GL entries on account codes that do not appear in any Fineract `gl_account_mapping` in the batch.

### Loan integrity

Client-level analysis (not transaction-level):

1. Build loan timelines from Fineract transaction data.
2. For clients with multiple loans, compare closure vs next-loan opening dates.
3. Classify into `DUPLICATE_ACTIVE_LOAN`, `ERRONEOUS_REOPEN`, `needs_manual_review`, or `genuine_sequential_loans` (informational; only suspicious cases become flags).

### Action layer

All write actions use Fineract loan APIs only — no `/journalentries` calls.

| Issue | Typical action | Approval |
|-------|----------------|----------|
| `DAY_DRIFT` | Adjust posting date in Fineract | Configurable |
| `MISSING_IN_FINERACT` | Record / re-trigger transaction | Required |
| `MISSING_IN_GL` | Reverse transaction (`undo`) | **Always manual** |
| `DUPLICATE_ACTIVE_LOAN` | Close / merge loan | **Always manual** |
| `ERRONEOUS_REOPEN` | Re-close / correct status | **Always manual** |

- **Dry-run by default** — batch-level dry-run review shows proposed payloads before execution.
- **Full audit trail** — each action records proposer, approver, payload, Fineract response, and timestamps.
- **Batch dry-run execute** — approve and execute all eligible dry-run actions in one step (requires a configured connection profile on the batch).

### Exports

Every batch can produce a standard CSV stored in `EXPORTS_DIR` and referenced in `recon_exports`:

`batch_id, issue_code, loan_id, possible_loan_id, gl_reference, fineract_reference, evidence_summary, action_taken, action_payload_summary, approved_by, approved_at, fineract_response_status, resolved_at, status`

Open items appear with `action_taken = NONE`. Finalizing a batch generates the export and snapshots daily position metrics.

### Position tracking

Not a balance sheet — a **break report / proof** of unresolved recon exposure:

- **Per-batch summary** — flag counts and values by issue type, open vs resolved, net variance, unassociated account totals.
- **Cumulative position** — rolling open count and value by issue type across all batches.
- **Aging report** — open items bucketed by age (0–7, 8–30, 30+ days).

### Automation rules

A small rule engine supports bulk preview by issue type and conditions (e.g. drift ≤ 2 days). Default rules are seeded on server startup but **disabled by default**. `MISSING_IN_GL` reversals and loan status corrections always require approval regardless of rule settings.

---

## Frontend

| Route | Purpose |
|-------|---------|
| `/` | Dashboard — open breaks, variance exposure, aging, recent batches |
| `/upload` | Create batch, attach connection profile, upload CSVs |
| `/batches` | Batch list |
| `/batches/[id]` | Batch detail — summary, paginated flag register, dry-run, export, finalize |
| `/flags/[id]` | Single flag detail with evidence and action history |
| `/position` | Full cumulative position and aging |
| `/rules` | Automation rule registry and bulk preview |
| `/settings` | Connection profile CRUD (Fineract URL, auth, lag/drift thresholds) |

The sidebar tagline reflects the core principle: *visibility before write-back; all actions are dry-run by default.*

---

## Quick Start

```bash
# Copy environment config
cp .env.example .env

# Start Postgres
make db-up

# Run migrations
make migrate

# Backend (terminal 1)
make backend

# Frontend (terminal 2)
cd frontend && npm install && npm run dev
```

- Frontend: http://localhost:5173
- Backend API: http://localhost:8080
- Health check: http://localhost:8080/health

### Environment variables

| Variable | Description |
|----------|-------------|
| `DATABASE_URL` | Postgres connection string |
| `PORT` | API server port (default 8080) |
| `ENCRYPTION_KEY` | 32-byte key for encrypting connection profile credentials |
| `EXPORTS_DIR` | Directory for generated export CSVs |
| `UPLOADS_DIR` | Directory for uploaded source files |
| `CORS_ORIGIN` | Allowed frontend origin |

---

## CSV Schemas

### GL transaction CSV (required columns)

`reference_id, account_code, amount, posting_date`

Optional: `entry_id, currency, value_date, narration`

### Fineract transaction CSV (required columns)

`loan_id, client_id, transaction_id, amount, transaction_date, loan_disbursement_date, gl_account_mapping`

Optional: `transaction_type`, `reversed`

The parser accepts **canonical column names** (above) and **common export aliases** (e.g. `Transaction Ref No` → `reference_id`, `Debit Account` → `account_code` / `gl_account_mapping`, `Disbursement Date` → `loan_disbursement_date`, `manuallyReversed` / `is_reversed` → `reversed`). Malformed rows produce a row-level error report; the batch is rejected rather than partially processed.

**Reversed transactions:** if the Fineract export includes a `reversed` (or `manuallyReversed`) column, rows flagged truthy (`true`/`yes`/`1`) are excluded from all repayment aggregates. This is important because Fineract reversed repayments have no GL counterpart — counting them produces false `MISSING_IN_GL` flags and inflated `MISSING_IN_FINERACT` totals. Include this column in the export so reconciliation matches the ledger.

### Sample data

Sample CSVs in the repo root:

- `gl_repayment.csv`
- `fineract_transactions_with_ids.csv`

---

## API Reference

### Connection profiles

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/profiles` | List profiles |
| POST | `/api/v1/profiles` | Create profile |
| GET | `/api/v1/profiles/{id}` | Get profile |
| PUT | `/api/v1/profiles/{id}` | Update profile |

### Batches

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/batches` | List batches |
| POST | `/api/v1/batches` | Create batch (optional `connection_profile_id`) |
| GET | `/api/v1/batches/{id}` | Get batch |
| POST | `/api/v1/batches/{id}/upload` | Upload `gl_csv` + `fineract_csv` (multipart) |
| POST | `/api/v1/batches/{id}/run-recon` | Run reconciliation |
| POST | `/api/v1/batches/{id}/run-loan-integrity` | Run loan integrity checks |
| GET | `/api/v1/batches/{id}/summary` | Batch summary metrics |
| GET | `/api/v1/batches/{id}/flags` | List flags (supports `issue_code`, `limit`, `offset`, `sort`, `sort_dir`) |
| POST | `/api/v1/batches/{id}/dry-run` | Run batch dry-run review |
| GET | `/api/v1/batches/{id}/dry-run` | Get stored dry-run review |
| POST | `/api/v1/batches/{id}/dry-run/execute` | Approve and execute batch dry-run |
| POST | `/api/v1/batches/{id}/export` | Generate export (`?exclude_unassociated=true` optional) |
| POST | `/api/v1/batches/{id}/finalize` | Generate export, mark finalized, snapshot position |
| GET | `/api/v1/batches/{id}/exports` | List exports for batch |

### Flags & actions

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/flags/{id}` | Flag detail with action history |
| POST | `/api/v1/flags/{id}/propose-action` | Propose action (dry-run by default) |
| POST | `/api/v1/actions/{id}/approve` | Approve action (`execute: true` to call Fineract) |
| POST | `/api/v1/actions/{id}/reject` | Reject proposed action |

### Exports & position

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/exports/{id}/download` | Download export CSV |
| GET | `/api/v1/position/cumulative` | Cumulative open exposure by issue type |
| GET | `/api/v1/position/aging` | Aging buckets for open flags |
| POST | `/api/v1/position/snapshot` | Manually trigger daily position snapshot |

### Automation rules

| Method | Path | Description |
|--------|------|-------------|
| GET | `/api/v1/rules` | List rules |
| POST | `/api/v1/rules` | Create rule |
| GET | `/api/v1/rules/{id}/preview` | Preview flags matched by rule |

---

## Data Model (Postgres)

Core tables: `connection_profiles`, `recon_batches`, `recon_batch_rows`, `recon_flags`, `recon_actions`, `recon_exports`, `recon_position_daily`, `automation_rules`, `loan_timelines`.

Migrations live in `db/migrations/` and are applied via `make migrate`.

---

## CLI Utilities

```bash
# Re-run reconciliation for an existing batch
make recon-batch BATCH=<uuid>

# Run all backend tests
make test
```

---

## Project Layout

```
backend/
  cmd/server/       HTTP API server
  cmd/migrate/      Database migrations
  cmd/recon-batch/  One-shot recon re-run
  internal/
    ingestion/      CSV parsing and validation
    recon/          Matching engine and loan integrity
    actions/        Dry-run and Fineract execution
    exports/        Mandatory batch CSV generation
    position/       Cumulative exposure and aging
    rules/          Bulk automation rule engine
    fineract/       Fineract API client (Basic + OAuth2)
    api/            HTTP handlers
    repository/     Postgres data access
frontend/
  src/routes/       SvelteKit pages
  src/lib/          API client, dashboard components, UI primitives
db/migrations/      Goose SQL migrations
plan.md             Architecture and build plan (design reference)
```

---

## Tests

```bash
cd backend && go test ./...
```

Covered packages: `internal/ingestion`, `internal/recon`, `internal/fineract`, `internal/crypto`.
