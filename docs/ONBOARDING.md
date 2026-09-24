# Reconciliation Engine - Onboarding & Handover Document

> **Note:** The Reconciliation Engine service is still in its early stages of development and will require further iterations and refinements.

## 1. Domain & Project Overview
The **Reconciliation Engine** operates in the **Financial Operations & Ledger Reconciliation Domain**. 

Banks and microfinance institutions (MFIs) run loan books in **Fineract** (Loan Management System) and post accounting entries to a separate **General Ledger (GL)**. Since these systems update on different schedules and through different pipelines, discrepancies (breaks) are routine. This service provides a robust, systematic way for loan operations teams to perform GL ↔ Fineract reconciliation.

## 2. Usage & Key Features
The primary usage of this tool is to automate and standardize the reconciliation process without risking accidental damage to production data. 

**Core Workflows:**
- **Detect Breaks Systematically**: Compares GL and Fineract exports in immutable batches to identify discrepancies.
- **Classify Issues with Evidence**: Flags carry structured evidence (dates, amounts, loan IDs) for easy triage.
- **Safe Remediation**: Fineract-side fixes are executed through Fineract loan APIs with dry-run and manual approval by default. The service **never** writes journal entries to the GL.
- **Audit-ready Exports**: Generates mandatory CSV reports documenting open/resolved items and actions taken.
- **Track Exposure**: Provides a cumulative position and aging view to track stalled breaks over time.

## 3. System Architecture
The project is built with a modern, decoupled stack:
- **Backend**: **Go** (powers the core recon engine, API, and worker processes).
- **Frontend**: **SvelteKit** (provides the interactive dashboard for operations teams).
- **Database**: **PostgreSQL** (stores immutable batch data, audit logs, and tracking positions).

**Key Architectural Principles:**
- **Visibility before automation**: The system focuses on read-only reporting and manual approvals before any writes occur.
- **Stateless engine**: The core reconciliation logic compares batch rows immutably and logs variances. 

## 4. Known Limitations & Technical Debt
- **Early Stages**: The service is newly built and will require active iteration based on real-world edge cases in Fineract data.
- **Fineract-Only Remediation**: The action layer is explicitly designed to only write to Fineract. Any required GL-side fixes must be performed manually outside this tool.
- **Automation Rules**: The automation rule engine supports bulk previews and actions, but it is disabled by default to prevent unintended bulk modifications. Manual oversight is heavily recommended in these early stages.
- **File-based Ingestion**: Currently, the system relies on manual CSV uploads for GL and Fineract transactions, meaning ingestion is not fully automated via direct API streams from the source systems yet.
