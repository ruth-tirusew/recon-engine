-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TYPE batch_status AS ENUM (
    'pending',
    'validating',
    'validated',
    'recon_running',
    'recon_complete',
    'failed',
    'finalized'
);

CREATE TYPE row_source AS ENUM ('GL', 'FINERACT');

CREATE TYPE flag_status AS ENUM ('OPEN', 'RESOLVED', 'AWAITING_GL_POSTING');

CREATE TYPE auth_mode AS ENUM ('BASIC', 'OAUTH2_KEYCLOAK');

CREATE TYPE action_status AS ENUM (
    'proposed',
    'approved',
    'rejected',
    'executed',
    'failed',
    'dry_run'
);

CREATE TABLE connection_profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    base_url TEXT NOT NULL,
    auth_mode auth_mode NOT NULL,
    credentials_encrypted BYTEA NOT NULL,
    fineract_tenant_id TEXT NOT NULL,
    gl_posting_lag_threshold_hours INT NOT NULL DEFAULT 48,
    day_drift_tolerance_days INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE recon_batches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    uploaded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    gl_file_ref TEXT,
    fineract_file_ref TEXT,
    status batch_status NOT NULL DEFAULT 'pending',
    error_report JSONB,
    connection_profile_id UUID REFERENCES connection_profiles(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE recon_batch_rows (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES recon_batches(id) ON DELETE CASCADE,
    source row_source NOT NULL,
    row_number INT NOT NULL,
    raw_row JSONB NOT NULL,
    normalized_row JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_recon_batch_rows_batch ON recon_batch_rows(batch_id);
CREATE INDEX idx_recon_batch_rows_source ON recon_batch_rows(batch_id, source);

CREATE TABLE recon_flags (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES recon_batches(id) ON DELETE CASCADE,
    issue_code TEXT NOT NULL,
    severity TEXT NOT NULL DEFAULT 'medium',
    evidence_json JSONB NOT NULL,
    status flag_status NOT NULL DEFAULT 'OPEN',
    amount NUMERIC(18, 2),
    gl_reference TEXT,
    fineract_reference TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);

CREATE INDEX idx_recon_flags_batch ON recon_flags(batch_id);
CREATE INDEX idx_recon_flags_status ON recon_flags(status);
CREATE INDEX idx_recon_flags_issue ON recon_flags(issue_code);

CREATE TABLE recon_actions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    flag_id UUID NOT NULL REFERENCES recon_flags(id) ON DELETE CASCADE,
    action_type TEXT NOT NULL,
    payload_json JSONB NOT NULL,
    requires_approval BOOLEAN NOT NULL DEFAULT true,
    status action_status NOT NULL DEFAULT 'proposed',
    approved_by TEXT,
    approved_at TIMESTAMPTZ,
    fineract_response JSONB,
    executed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_recon_actions_flag ON recon_actions(flag_id);

CREATE TABLE recon_exports (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES recon_batches(id) ON DELETE CASCADE,
    file_ref TEXT NOT NULL,
    generated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_recon_exports_batch ON recon_exports(batch_id);

CREATE TABLE recon_position_daily (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    snapshot_date DATE NOT NULL,
    issue_code TEXT NOT NULL,
    open_count INT NOT NULL DEFAULT 0,
    open_value NUMERIC(18, 2) NOT NULL DEFAULT 0,
    resolved_count INT NOT NULL DEFAULT 0,
    resolved_value NUMERIC(18, 2) NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (snapshot_date, issue_code)
);

CREATE TABLE automation_rules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    issue_type TEXT NOT NULL,
    conditions JSONB NOT NULL DEFAULT '[]',
    action_type TEXT NOT NULL,
    requires_approval BOOLEAN NOT NULL DEFAULT true,
    enabled BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE loan_timelines (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES recon_batches(id) ON DELETE CASCADE,
    client_id TEXT NOT NULL,
    loan_id TEXT NOT NULL,
    status_events JSONB NOT NULL DEFAULT '[]',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_loan_timelines_batch_client ON loan_timelines(batch_id, client_id);

-- +goose Down
DROP TABLE IF EXISTS loan_timelines;
DROP TABLE IF EXISTS automation_rules;
DROP TABLE IF EXISTS recon_position_daily;
DROP TABLE IF EXISTS recon_exports;
DROP TABLE IF EXISTS recon_actions;
DROP TABLE IF EXISTS recon_flags;
DROP TABLE IF EXISTS recon_batch_rows;
DROP TABLE IF EXISTS recon_batches;
DROP TABLE IF EXISTS connection_profiles;
DROP TYPE IF EXISTS action_status;
DROP TYPE IF EXISTS auth_mode;
DROP TYPE IF EXISTS flag_status;
DROP TYPE IF EXISTS row_source;
DROP TYPE IF EXISTS batch_status;
