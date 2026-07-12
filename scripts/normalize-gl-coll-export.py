#!/usr/bin/env python3
"""Normalize acvw_all_ac_entries GL export for recon upload."""

from __future__ import annotations

import csv
import re
import sys
from datetime import datetime
from pathlib import Path

# Same Julian-date pattern as backend/internal/ingestion/parser.go
REF_DATE = re.compile(r"^\d+[A-Za-z]+(\d{2})(\d{3})\d+$")

OUTPUT_HEADER = [
    "Source File",
    "Transaction Ref No",
    "Transaction Date",
    "Debit Account",
    "Credit Account",
    "Amount",
    "Currency",
    "Trn Code",
]


def parse_dd_mm_yyyy(s: str) -> str | None:
    s = s.strip()
    for fmt in ("%d/%m/%Y", "%Y-%m-%d", "%m/%d/%Y"):
        try:
            return datetime.strptime(s, fmt).strftime("%Y-%m-%d")
        except ValueError:
            continue
    return None


def date_from_ref(ref: str) -> str | None:
    m = REF_DATE.match(ref.strip())
    if not m:
        return None
    yy, ddd = int(m.group(1)), int(m.group(2))
    if ddd < 1 or ddd > 366:
        return None
    year = 2000 + yy
    dt = datetime(year, 1, 1) + __import__("datetime").timedelta(days=ddd - 1)
    if dt.year != year:
        return None
    return dt.strftime("%Y-%m-%d")


def normalize_debit_account(raw: str) -> str:
    acct = raw.strip().replace(",", "")
    if acct.isdigit() and len(acct) < 13:
        return acct.zfill(13)
    return acct


def normalize_row(row: dict[str, str]) -> dict[str, str]:
    ref = (row.get("Transaction Ref No") or "").strip()
    entry_id = (
        (row.get("Source File") or row.get("entry_id") or row.get("id") or "").strip()
    )
    debit = normalize_debit_account(
        row.get("Debit Account") or row.get("Debit Account ") or ""
    )
    tx_date = parse_dd_mm_yyyy(row.get("Transaction Date") or "")
    if not tx_date:
        tx_date = date_from_ref(ref) or (row.get("Transaction Date") or "").strip()

    return {
        "Source File": entry_id,
        "Transaction Ref No": ref,
        "Transaction Date": tx_date,
        "Debit Account": debit,
        "Credit Account": (row.get("Credit Account") or "").strip(),
        "Amount": (row.get("Amount") or "").strip(),
        "Currency": (row.get("Currency") or "ETB").strip(),
        "Trn Code": (row.get("Trn Code") or "").strip(),
    }


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    src = root / "coll as of 22 june - Select acvw_all_ac_entries(1).csv"
    if len(sys.argv) > 1:
        src = Path(sys.argv[1])
    dst = src.with_name(src.stem + "_normalized.csv")

    stats = {
        "rows": 0,
        "missing_entry_id": 0,
        "dates_from_column": 0,
        "dates_from_ref": 0,
        "bad_dates": 0,
        "padded_accounts": 0,
    }

    with src.open(newline="", encoding="utf-8") as inf, dst.open(
        "w", newline="", encoding="utf-8"
    ) as outf:
        reader = csv.DictReader(inf)
        writer = csv.DictWriter(outf, fieldnames=OUTPUT_HEADER)
        writer.writeheader()

        for row in reader:
            stats["rows"] += 1
            raw_debit = (row.get("Debit Account") or row.get("Debit Account ") or "").strip()
            out = normalize_row(row)

            if not out["Source File"]:
                stats["missing_entry_id"] += 1
            if parse_dd_mm_yyyy(row.get("Transaction Date") or ""):
                stats["dates_from_column"] += 1
            elif date_from_ref(out["Transaction Ref No"]):
                stats["dates_from_ref"] += 1
            elif not re.match(r"^\d{4}-\d{2}-\d{2}$", out["Transaction Date"]):
                stats["bad_dates"] += 1

            if raw_debit.isdigit() and len(raw_debit) < 13:
                stats["padded_accounts"] += 1

            writer.writerow(out)

    print(f"Wrote {dst}")
    print(f"  rows:              {stats['rows']}")
    print(f"  missing entry id:  {stats['missing_entry_id']}")
    print(f"  dates (column):    {stats['dates_from_column']}")
    print(f"  dates (from ref):  {stats['dates_from_ref']}")
    print(f"  bad dates left:    {stats['bad_dates']}")
    print(f"  padded accounts:   {stats['padded_accounts']}")
    return 0 if stats["missing_entry_id"] == 0 and stats["bad_dates"] == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
