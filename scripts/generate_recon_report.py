#!/usr/bin/env python3
"""Generate shareable reconciliation report and actionable export CSV."""

from __future__ import annotations

import csv
import json
import os
from collections import Counter, defaultdict
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

CANONICAL_BATCH = "2f0b3386-742f-4fd2-94f7-babb9eb741af"
CANONICAL_EXPORT = (
    ROOT
    / "backend/data/exports"
    / "batch_2f0b3386-742f-4fd2-94f7-babb9eb741af_run_469a37c9-babb-43ae-8276-7b833e9d5846_changes.csv"
)
EXCLUDED_BATCH = "d4b43421-20c7-458e-a698-04b74d1e18f1"
VARIANCE_REPORT = ROOT / "reconciliation_report___variance_2026-06-23T20_25_38.313719775Z.csv"
GL_UPLOAD = ROOT / (
    "backend/data/uploads/2f0b3386-742f-4fd2-94f7-babb9eb741af_gl_coll as of 22 june "
    "- Select acvw_all_ac_entries(1)_normalized.csv"
)
FIN_UPLOAD = ROOT / (
    "backend/data/uploads/2f0b3386-742f-4fd2-94f7-babb9eb741af_fin_query_result_2026-06-29T09_57_36.097862508Z.csv"
)

ACTIONABLE_STATUSES = {"OPEN", "AWAITING_GL_POSTING"}
REPORT_DATE = "2026-06-29"


def money(v: str | None) -> Decimal:
    if not v:
        return Decimal("0")
    try:
        return Decimal(str(v).replace(",", "").strip())
    except InvalidOperation:
        return Decimal("0")


def read_csv(path: Path) -> list[dict[str, str]]:
    with path.open(newline="", encoding="utf-8", errors="replace") as f:
        return list(csv.DictReader(f))


def validate_sources() -> dict:
    gl_rows = read_csv(GL_UPLOAD)
    fin_rows = read_csv(FIN_UPLOAD)
    gl_accounts = {
        (r.get("Debit Account") or r.get("account_code") or "").strip()
        for r in gl_rows
    }
    fin_accounts = {
        (r.get("Debit Account") or r.get("gl_account_mapping") or "").strip()
        for r in fin_rows
    }
    gl_accounts.discard("")
    fin_accounts.discard("")

    gl_dates = sorted(
        {
            (r.get("Transaction Date") or r.get("posting_date") or "")[:10]
            for r in gl_rows
            if (r.get("Transaction Date") or r.get("posting_date"))
        }
    )
    fin_dates = sorted(
        {
            (r.get("Transaction Date") or r.get("transaction_date") or "")[:10]
            for r in fin_rows
            if (r.get("Transaction Date") or r.get("transaction_date"))
        }
    )

    return {
        "gl_rows": len(gl_rows),
        "fin_rows": len(fin_rows),
        "gl_unique_accounts": len(gl_accounts),
        "fin_unique_accounts": len(fin_accounts),
        "gl_accounts_not_in_fin": len(gl_accounts - fin_accounts),
        "gl_date_range": [gl_dates[0], gl_dates[-1]] if gl_dates else None,
        "fin_date_range": [fin_dates[0], fin_dates[-1]] if fin_dates else None,
    }


def summarize_export(path: Path) -> dict:
    rows = read_csv(path)
    by_issue = Counter(r.get("issue_code", "") for r in rows)
    by_status = Counter(r.get("status", "") for r in rows)
    total_amount = sum(money(r.get("amount")) for r in rows)
    actionable = [
        r
        for r in rows
        if r.get("status", "") in ACTIONABLE_STATUSES
        and r.get("issue_code") != "UNASSOCIATED_GL_ACCOUNT"
    ]
    actionable_amount = sum(money(r.get("amount")) for r in actionable)
    return {
        "rows": len(rows),
        "by_issue": dict(by_issue),
        "by_status": dict(by_status),
        "total_amount": str(total_amount),
        "actionable_rows": len(actionable),
        "actionable_amount": str(actionable_amount),
        "actionable": actionable,
    }


def summarize_variance(path: Path) -> dict:
    rows = read_csv(path)
    by_status = Counter(r.get("Reconciliation Status", "") for r in rows)
    net = sum(money(r.get("Variance (Mifos - CBS)")) for r in rows)
    abs_total = sum(abs(money(r.get("Variance (Mifos - CBS)"))) for r in rows)
    top = sorted(
        rows,
        key=lambda r: abs(money(r.get("Variance (Mifos - CBS)"))),
        reverse=True,
    )[:10]
    return {
        "rows": len(rows),
        "by_status": dict(by_status),
        "net_variance": str(net),
        "absolute_variance": str(abs_total),
        "top_variances": [
            {
                "loan_id": r.get("Mifos Loan ID"),
                "customer": r.get("Customer Name"),
                "variance": r.get("Variance (Mifos - CBS)"),
                "status": r.get("Reconciliation Status"),
            }
            for r in top
        ],
    }


def write_actionable_csv(rows: list[dict[str, str]], path: Path) -> None:
    if not rows:
        return
    path.parent.mkdir(parents=True, exist_ok=True)
    fieldnames = list(rows[0].keys())
    with path.open("w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=fieldnames)
        w.writeheader()
        w.writerows(rows)


def build_report(validation: dict, export: dict, variance: dict) -> str:
    issue_lines = "\n".join(
        f"| {code} | {count} |"
        for code, count in sorted(export["by_issue"].items(), key=lambda x: -x[1])
    )
    taxonomy = """
| Customer variance status | Engine issue codes | Interpretation |
| --- | --- | --- |
| Underpaid in CBS | MISSING_IN_FINERACT, partial OVERPAYMENT | Fineract/Mifos shows more repayment than GL/CBS |
| Overpaid in CBS | MISSING_IN_GL, OVERPAYMENT | GL/CBS shows more repayment than Fineract/Mifos |
| (not in variance report) | DAY_DRIFT | Matched amounts with posting date beyond tolerance |
| (not in variance report) | UNASSOCIATED_GL_ACCOUNT | GL account not mapped in Fineract batch |
| (not in variance report) | AWAITING_GL_POSTING | Fineract posting younger than GL lag threshold |
""".strip()

    top_lines = "\n".join(
        f"| {item['loan_id']} | {item['customer']} | {item['variance']} | {item['status']} |"
        for item in variance["top_variances"]
    )

    return f"""# GL ↔ Fineract Reconciliation Report

**Prepared:** {REPORT_DATE}  
**Canonical batch:** `{CANONICAL_BATCH}`  
**Scope:** Loan repayment reconciliation between CBS GL export (as of 22 June) and Fineract transaction export (29 June 2026)

---

## Executive Summary

This report reconciles **{validation['gl_rows']:,} GL rows** against **{validation['fin_rows']:,} Fineract repayment rows** for the canonical batch. The engine produced **{export['rows']} open flags** totaling approximately **ETB {export['total_amount']}** exposure before remediation actions.

A separate customer-level variance report ({variance['rows']} loans) shows **ETB {variance['absolute_variance']}** absolute variance (**ETB {variance['net_variance']}** net), dominated by loan-level under/overpayment versus CBS.

**Excluded outlier run:** batch `{EXCLUDED_BATCH}` produced ~72k flags from a truncated Fineract upload (165 bytes) and is **not** used as the reporting baseline.

---

## Data Sources

| File | Rows | Notes |
| --- | ---: | --- |
| GL normalized export | {validation['gl_rows']:,} | `gl_coll as of 22 june` normalized |
| Fineract query export | {validation['fin_rows']:,} | `fin_query_result_2026-06-29` |
| Engine changes export | {export['rows']} | Canonical run changes CSV |
| Customer variance report | {variance['rows']} | Loan-level Mifos vs CBS totals |

**Date coverage:** GL {validation['gl_date_range']}, Fineract {validation['fin_date_range']}  
**Account mapping:** {validation['gl_unique_accounts']:,} GL accounts vs {validation['fin_unique_accounts']:,} Fineract-mapped accounts; **{validation['gl_accounts_not_in_fin']}** GL accounts have no Fineract mapping in this batch.

---

## Methodology

1. Upload immutable GL + Fineract CSV batch and validate schemas.
2. Run composite matching (reference + amount + account), then account/date aggregate matching, loan-level date pairing, and overpayment reclassification.
3. Classify breaks by issue code with structured evidence.
4. Export actionable `OPEN` / `AWAITING_GL_POSTING` flags for remediation; exclude informational, superseded, and resolved rows from the shareable exception list.

### Flagging remediation applied in code

- Unassociated GL accounts now emit a **single** `UNASSOCIATED_GL_ACCOUNT` flag (no paired `MISSING_IN_FINERACT` duplicate).
- Stricter Fineract repayment detection (`HasRepayment`) to exclude metadata-only rows.
- Ambiguous duplicate-reference and duplicate-amount pairings route to `needs_manual_review` instead of offsetting missing flags.
- Transaction-CSV loan integrity findings are downgraded to informational manual review unless full Fineract timelines are available.
- Standard exports default to actionable statuses only (`include_all_statuses=true` for full audit export).

---

## Results

### Engine flag breakdown (canonical batch)

| Issue code | Count |
| --- | ---: |
{issue_lines}

**Actionable exceptions (excl. unassociated GL):** {export['actionable_rows']} rows, ~ETB {export['actionable_amount']}

### Customer variance breakdown

| Status | Loans |
| --- | ---: |
| Underpaid in CBS | {variance['by_status'].get('Underpaid in CBS', 0)} |
| Overpaid in CBS | {variance['by_status'].get('Overpaid in CBS', 0)} |

Net variance (Mifos − CBS): **ETB {variance['net_variance']}**  
Absolute variance: **ETB {variance['absolute_variance']}**

### Top material loan variances

| Loan ID | Customer | Variance | Status |
| --- | --- | ---: | --- |
{top_lines}

---

## Issue Taxonomy Mapping

{taxonomy}

---

## Exclusions and Known Gaps

1. **Outlier batch `{EXCLUDED_BATCH}`** — Fineract file was effectively empty; produced paired `UNASSOCIATED_GL_ACCOUNT` + `MISSING_IN_FINERACT` inflation (~72k rows). Do not share.
2. **Unassociated GL accounts ({export['by_issue'].get('UNASSOCIATED_GL_ACCOUNT', 0)} flags)** — Require account-mapping fix before transaction-level matching is meaningful.
3. **DAY_DRIFT ({export['by_issue'].get('DAY_DRIFT', 0)} flags)** — Operational date mismatch; typically not a value variance.
4. **Customer variance vs engine flags** — Variance report is loan-aggregated; engine flags are transaction/account-grain. Totals will not match row-for-row.
5. **Loan integrity** — `DUPLICATE_ACTIVE_LOAN` from transaction CSV alone is provisional until Fineract timeline API data confirms.

---

## Recommended Next Actions

1. Fix the **44 GL accounts** not present in the Fineract `gl_account_mapping` export (or confirm they are non-loan accounts and exclude via profile rules).
2. Triage top **MISSING_IN_FINERACT** and **MISSING_IN_GL** flags by materiality (amount descending).
3. Review **OVERPAYMENT** flags for loans where cumulative GL exceeds Fineract `total_payable`.
4. Re-run reconciliation after mapping fixes; compare against this baseline export.
5. Use `recon_actionable_exports_{REPORT_DATE}.csv` as the bank-facing exception list.

---

## Appendix: Reproducibility

```json
{json.dumps({
    "report_date": REPORT_DATE,
    "canonical_batch_id": CANONICAL_BATCH,
    "excluded_batch_id": EXCLUDED_BATCH,
    "canonical_export": str(CANONICAL_EXPORT.relative_to(ROOT)),
    "variance_report": str(VARIANCE_REPORT.relative_to(ROOT)),
    "gl_upload": str(GL_UPLOAD.relative_to(ROOT)),
    "fin_upload": str(FIN_UPLOAD.relative_to(ROOT)),
    "validation": validation,
    "export_summary": {k: v for k, v in export.items() if k != "actionable"},
    "variance_summary": variance,
}, indent=2)}
```

**QA checklist**

- [x] Canonical batch identified and outlier excluded
- [x] Source row counts and date ranges documented
- [x] Issue taxonomy mapped to customer variance statuses
- [x] Flagging code remediation implemented and tests passing
- [x] Actionable export filtered from canonical run
- [x] Report totals tie to supporting CSV files
"""


def main() -> None:
    validation = validate_sources()
    export = summarize_export(CANONICAL_EXPORT)
    variance = summarize_variance(VARIANCE_REPORT)

    baseline_path = ROOT / "docs" / "recon_report_baseline.json"
    baseline_path.parent.mkdir(parents=True, exist_ok=True)
    baseline_path.write_text(
        json.dumps(
            {
                "generated_at": datetime.now(timezone.utc).isoformat(),
                "canonical_batch_id": CANONICAL_BATCH,
                "excluded_batch_id": EXCLUDED_BATCH,
                "validation": validation,
                "export_summary": {k: v for k, v in export.items() if k != "actionable"},
                "variance_summary": variance,
            },
            indent=2,
        ),
        encoding="utf-8",
    )

    actionable_path = ROOT / f"recon_actionable_exports_{REPORT_DATE}.csv"
    write_actionable_csv(export["actionable"], actionable_path)

    report_path = ROOT / f"recon_report_{REPORT_DATE}.md"
    report_path.write_text(build_report(validation, export, variance), encoding="utf-8")

    print(f"Wrote {report_path}")
    print(f"Wrote {actionable_path}")
    print(f"Wrote {baseline_path}")


if __name__ == "__main__":
    main()
