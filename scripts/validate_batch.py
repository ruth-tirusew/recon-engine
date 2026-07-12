#!/usr/bin/env python3
"""Validate a GL↔Fineract batch against variance CSV and source exports."""
from __future__ import annotations

import csv
import json
import subprocess
import sys
import urllib.request
from collections import Counter, defaultdict
from dataclasses import dataclass, field
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def psql(q: str) -> str:
    return subprocess.check_output(
        [
            "docker",
            "exec",
            "recon_jun20-postgres-1",
            "psql",
            "-U",
            "recon",
            "-d",
            "recon",
            "-t",
            "-A",
            "-F",
            "|",
            "-c",
            q,
        ],
        text=True,
    )


def api(path: str) -> dict:
    with urllib.request.urlopen(f"http://localhost:8080{path}") as r:
        return json.load(r)


def money(s: str) -> float:
    return float(str(s).replace(",", "").strip() or "0")


def load_variance(path: Path) -> dict[str, dict]:
    out = {}
    with path.open(newline="", encoding="utf-8-sig") as f:
        for row in csv.DictReader(f):
            lid = row["Mifos Loan ID"].replace(",", "").strip()
            out[lid] = {
                "mifos_total": money(row["Mifos Total Repayment"]),
                "cbs_total": money(row["CBS Total Repayment"]),
                "variance": money(row["Variance (Mifos - CBS)"]),
                "status": row["Reconciliation Status"].strip(),
                "account": row["Customer Bank Account"].replace(",", "").strip(),
            }
    return out


def load_fin_by_loan(path: Path) -> dict[str, float]:
    totals: dict[str, float] = defaultdict(float)
    counts: dict[str, int] = defaultdict(int)
    with path.open(newline="", encoding="utf-8-sig") as f:
        for row in csv.DictReader(f):
            lid = row["loan_id"].replace(",", "").strip()
            totals[lid] += money(row["Amount"])
            counts[lid] += 1
    return dict(totals), dict(counts)


def fin_path_for_batch(batch_id: str) -> Path:
    q = f"SELECT fineract_file_ref FROM recon_batches WHERE id='{batch_id}'"
    ref = psql(q).strip()
    if ref:
        p = Path(ref)
        if not p.is_absolute():
            p = ROOT / "backend" / ref.lstrip("./")
        if p.exists():
            return p
    return ROOT / "query_result_2026-06-23T20_52_11.5831308Z.csv"


def load_gl_repayments(path: Path) -> tuple[float, int, dict[str, float]]:
    """Sum GL rows included by engine (excl ADJ/COM/000)."""
    excluded = {"ADJ", "COM", "000"}
    total = 0.0
    n = 0
    with path.open(newline="", encoding="utf-8-sig") as f:
        for row in csv.DictReader(f):
            trn = (row.get("Trn Code") or row.get("trn_code") or "").strip().upper()
            if trn in excluded:
                continue
            amt = money(row.get("Amount") or row.get("amount") or "0")
            total += amt
            n += 1
    return total, n, {}


def load_batch_flags(batch_id: str) -> list[dict]:
    q = f"""
    SELECT f.issue_code, f.status, f.amount,
           f.evidence_json->>'loan_id' AS loan_id,
           f.evidence_json->>'possible_loan_id' AS possible_loan_id,
           f.evidence_json->>'account_code' AS account_code,
           f.evidence_json->>'reference_id' AS reference_id
    FROM recon_flags f
    JOIN recon_runs r ON f.run_id = r.id
    WHERE f.batch_id = '{batch_id}' AND r.run_type = 'recon'
      AND (f.run_id IS NULL OR NOT EXISTS (
        SELECT 1 FROM recon_runs rr WHERE rr.id = f.run_id AND rr.run_type = 'three_way_recon'))
    """
    rows = []
    for line in psql(q).strip().splitlines():
        if not line.strip():
            continue
        parts = line.split("|")
        if len(parts) < 7:
            continue
        issue, status, amt, loan, possible, acct, ref = parts[:7]
        loan_id = (loan or possible or "").strip()
        rows.append(
            {
                "issue_code": issue,
                "status": status,
                "amount": float(amt or 0),
                "loan_id": loan_id,
                "account_code": acct,
                "reference_id": ref,
            }
        )
    return rows


@dataclass
class LoanBridge:
    loan_id: str
    variance_status: str = ""
    variance_amt: float = 0.0
    mifos_lifetime: float = 0.0
    cbs_lifetime: float = 0.0
    fin_export: float = 0.0
    flags: list = field(default_factory=list)
    open_mif: float = 0.0
    open_mig: float = 0.0
    open_ovp: float = 0.0
    open_unassoc: float = 0.0

    @property
    def open_actionable(self) -> float:
        return self.open_mif + self.open_mig + self.open_ovp

    @property
    def explain_tag(self) -> str:
        if not self.variance_status:
            return "not_in_variance_csv"
        if self.variance_status == "Overpaid in CBS" and self.fin_export <= 0.01:
            return "variance_overpaid_cbs_zero_fin_export"
        if self.variance_status == "Underpaid in CBS":
            if self.open_mig > 0 and self.open_mif <= 0:
                return "fin_ahead_of_gl_txn_level"
            if self.open_mif > 0 and self.open_mig <= 0:
                return "gl_ahead_of_fin_txn_level"
            if self.open_mif > 0 and self.open_mig > 0:
                return "mixed_txn_breaks_both_directions"
            if self.open_ovp > 0:
                return "fin_overpayment_linked"
            if abs(self.variance_amt - self.fin_export + self.cbs_lifetime) < 1000:
                return "lifetime_fin_vs_cbs_no_txn_flag"
            return "underpaid_unflagged_or_unassociated"
        if self.variance_status == "Overpaid in CBS":
            if self.open_ovp > 0:
                return "engine_overpayment"
            return "overpaid_unflagged"
        if self.variance_status == "Matched":
            return "matched"
        return "other"


def main() -> int:
    batch_id = sys.argv[1] if len(sys.argv) > 1 else Path("/tmp/recon_validate_batch.txt").read_text().strip()
    var_path = ROOT / "reconciliation_report___variance_2026-06-23T20_25_38.313719775Z.csv"
    fin_path = fin_path_for_batch(batch_id)
    gl_path = ROOT / "backend/data/uploads/e90dddf1-c9e9-4034-b953-763d09b2cc47_gl_coll as of 22 june - Select acvw_all_ac_entries(1)_normalized.csv"

    summary = api(f"/api/v1/batches/{batch_id}/summary")
    variance = load_variance(var_path)
    fin_by_loan, fin_counts = load_fin_by_loan(fin_path)
    gl_total, gl_n, _ = load_gl_repayments(gl_path)
    flags = load_batch_flags(batch_id)

    fin_portfolio = sum(fin_by_loan.values())

    by_loan: dict[str, LoanBridge] = {}
    for lid, v in variance.items():
        by_loan[lid] = LoanBridge(
            loan_id=lid,
            variance_status=v["status"],
            variance_amt=v["variance"],
            mifos_lifetime=v["mifos_total"],
            cbs_lifetime=v["cbs_total"],
            fin_export=fin_by_loan.get(lid, 0.0),
        )

    issue_totals = Counter()
    issue_amt = Counter()
    for fl in flags:
        issue_totals[fl["issue_code"]] += 1
        issue_amt[fl["issue_code"]] += fl["amount"]
        lid = fl["loan_id"]
        if not lid:
            continue
        if lid not in by_loan:
            by_loan[lid] = LoanBridge(loan_id=lid, fin_export=fin_by_loan.get(lid, 0.0))
        b = by_loan[lid]
        b.flags.append(fl)
        if fl["status"] != "OPEN" and fl["status"] != "AWAITING_GL_POSTING":
            continue
        k = fl["issue_code"]
        if k == "MISSING_IN_FINERACT":
            b.open_mif += fl["amount"]
        elif k == "MISSING_IN_GL":
            b.open_mig += fl["amount"]
        elif k == "OVERPAYMENT":
            b.open_ovp += fl["amount"]
        elif k == "UNASSOCIATED_GL_ACCOUNT":
            b.open_unassoc += fl["amount"]

    tag_counts = Counter()
    tag_variance = Counter()
    for b in by_loan.values():
        if not b.variance_status:
            continue
        tag_counts[b.explain_tag] += 1
        tag_variance[b.explain_tag] += abs(b.variance_amt)

    print("=" * 72)
    print(f"BATCH {batch_id}")
    print("=" * 72)
    print("\n## Portfolio totals (source files)")
    print(f"  Fineract export ({fin_path.name}): {fin_portfolio:,.2f}  ({sum(fin_counts.values())} txns)")
    print(f"  GL all rows (excl ADJ/COM/000): {gl_total:,.2f}  ({gl_n} rows)")
    print(f"  File-level Fin − GL: {fin_portfolio - gl_total:+,.2f}")
    print(f"  Variance CSV Mifos lifetime sum: {sum(v['mifos_total'] for v in variance.values()):,.2f}")
    print(f"  Variance CSV CBS lifetime sum:     {sum(v['cbs_total'] for v in variance.values()):,.2f}")
    print(f"  Variance CSV net (Mifos−CBS):      {sum(v['variance'] for v in variance.values()):,.2f}")

    vb = summary["variance_breakdown"]
    print("\n## Batch open GL↔Fin variance (engine)")
    print(f"  MISSING_IN_FINERACT: {vb['missing_in_fineract']:,.2f}")
    print(f"  MISSING_IN_GL:        {vb['missing_in_gl']:,.2f}")
    print(f"  OVERPAYMENT:          {vb['overpayment']:,.2f}")
    print(f"  NET (mif+mig+ovp):    {summary['net_variance']:,.2f}")
    print(f"  UNASSOCIATED (excluded from net): {summary['unassociated_account_value']:,.2f}")
    print(f"  Open flags: {summary['open_count']}  total flag rows: {summary['total_flags']}")

    print("\n## Flag counts by issue")
    for code in sorted(issue_totals.keys()):
        print(f"  {code:28} n={issue_totals[code]:4}  amt={issue_amt[code]:,.2f}")

    print("\n## Variance CSV × batch bridge (537 loans)")
    status_counts = Counter(v["status"] for v in variance.values())
    for st, n in status_counts.most_common():
        print(f"  {st}: {n}")

    print("\n## Explainability tags (variance loans only)")
    for tag, n in tag_counts.most_common():
        print(f"  {tag:40} loans={n:4}  |variance| sum={tag_variance[tag]:,.2f}")

    # Top underpaid: compare variance vs open MIG
    print("\n## Top 15 Underpaid-in-CBS loans: lifetime variance vs txn flags")
    under = [b for b in by_loan.values() if b.variance_status == "Underpaid in CBS"]
    under.sort(key=lambda x: x.variance_amt, reverse=True)
    print(f"{'loan':>6} {'variance':>10} {'fin_exp':>10} {'cbs_life':>10} {'open_MIG':>10} {'open_MIF':>10} tag")
    for b in under[:15]:
        print(
            f"{b.loan_id:>6} {b.variance_amt:10,.0f} {b.fin_export:10,.0f} {b.cbs_lifetime:10,.0f} "
            f"{b.open_mig:10,.0f} {b.open_mif:10,.0f} {b.explain_tag}"
        )

    # Reconciliation of top driver: fin export - cbs lifetime ≈ variance?
    fin_minus_cbs = sum(b.fin_export - b.cbs_lifetime for b in under)
    open_mig_sum = sum(b.open_mig for b in under)
    print(f"\n  Underpaid loans: Σ(fin_export − cbs_lifetime) = {fin_minus_cbs:,.2f}")
    print(f"  Underpaid loans: Σ(open MISSING_IN_GL)         = {open_mig_sum:,.2f}")
    print(f"  Underpaid loans: Σ(lifetime variance)            = {sum(b.variance_amt for b in under):,.2f}")

    over = [b for b in by_loan.values() if b.variance_status == "Overpaid in CBS"]
    zero_fin = [b for b in over if b.fin_export <= 0.01]
    print(f"\n## Overpaid in CBS: {len(over)} loans, {len(zero_fin)} with zero Fineract export rows")

    flagged = sum(1 for b in by_loan.values() if b.variance_status and (b.open_mif + b.open_mig + b.open_ovp) > 0)
    print(f"\n## Coverage: {flagged}/{len(variance)} variance loans have open mif/mig/ovp flags")

    unflagged_under = [b for b in under if b.open_mig + b.open_mif + b.open_ovp <= 0]
    print(f"  Underpaid but no mif/mig/ovp flag: {len(unflagged_under)} loans")
    if unflagged_under[:5]:
        print("  Examples:", ", ".join(b.loan_id for b in unflagged_under[:10]))

    # Write detail CSV
    out_path = ROOT / f"batch_{batch_id}_validation_bridge.csv"
    with out_path.open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(
            [
                "loan_id",
                "variance_status",
                "lifetime_variance",
                "mifos_lifetime",
                "cbs_lifetime",
                "fin_export_total",
                "open_missing_in_gl",
                "open_missing_in_fineract",
                "open_overpayment",
                "open_unassociated",
                "explain_tag",
            ]
        )
        for lid in sorted(by_loan.keys(), key=lambda x: int(x) if x.isdigit() else x):
            b = by_loan[lid]
            if not b.variance_status:
                continue
            w.writerow(
                [
                    lid,
                    b.variance_status,
                    f"{b.variance_amt:.2f}",
                    f"{b.mifos_lifetime:.2f}",
                    f"{b.cbs_lifetime:.2f}",
                    f"{b.fin_export:.2f}",
                    f"{b.open_mig:.2f}",
                    f"{b.open_mif:.2f}",
                    f"{b.open_ovp:.2f}",
                    f"{b.open_unassoc:.2f}",
                    b.explain_tag,
                ]
            )
    print(f"\nWrote {out_path}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
