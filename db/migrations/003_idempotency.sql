-- +goose Up
-- +goose NO TRANSACTION
ALTER TYPE flag_status ADD VALUE IF NOT EXISTS 'SUPERSEDED';

-- +goose StatementBegin
DO $$ BEGIN
    ALTER TYPE action_status ADD VALUE IF NOT EXISTS 'executing';
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
DO $$ BEGIN
    ALTER TYPE action_status ADD VALUE IF NOT EXISTS 'unknown';
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
-- +goose StatementEnd

CREATE TYPE run_type AS ENUM ('recon', 'loan_integrity', 'dry_run', 'execute', 'export', 'finalize');
CREATE TYPE run_status AS ENUM ('running', 'completed', 'failed', 'partial');
CREATE TYPE attempt_status AS ENUM ('running', 'executed', 'failed', 'unknown', 'skipped');

CREATE TABLE recon_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id UUID NOT NULL REFERENCES recon_batches(id) ON DELETE CASCADE,
    run_type run_type NOT NULL,
    status run_status NOT NULL DEFAULT 'running',
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    counts JSONB NOT NULL DEFAULT '{}',
    error_summary TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_recon_runs_batch ON recon_runs(batch_id);

ALTER TABLE recon_flags ADD COLUMN IF NOT EXISTS fingerprint TEXT;
ALTER TABLE recon_flags ADD COLUMN IF NOT EXISTS run_id UUID REFERENCES recon_runs(id);

UPDATE recon_flags SET fingerprint = id::text WHERE fingerprint IS NULL;
ALTER TABLE recon_flags ALTER COLUMN fingerprint SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_recon_flags_fingerprint ON recon_flags(batch_id, issue_code, fingerprint);

-- Dedupe loan timelines before unique constraint
DELETE FROM loan_timelines a
USING loan_timelines b
WHERE a.batch_id = b.batch_id
  AND a.loan_id = b.loan_id
  AND a.created_at < b.created_at;

CREATE UNIQUE INDEX IF NOT EXISTS idx_loan_timelines_batch_loan ON loan_timelines(batch_id, loan_id);

ALTER TABLE recon_actions ADD COLUMN IF NOT EXISTS idempotency_key TEXT;
ALTER TABLE recon_actions ADD COLUMN IF NOT EXISTS run_id UUID REFERENCES recon_runs(id);

UPDATE recon_actions SET idempotency_key = id::text WHERE idempotency_key IS NULL;
ALTER TABLE recon_actions ALTER COLUMN idempotency_key SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_recon_actions_idempotency ON recon_actions(flag_id, action_type, idempotency_key);

CREATE TABLE action_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    action_id UUID NOT NULL REFERENCES recon_actions(id) ON DELETE CASCADE,
    execution_run_id UUID NOT NULL REFERENCES recon_runs(id) ON DELETE CASCADE,
    idempotency_key TEXT NOT NULL,
    status attempt_status NOT NULL DEFAULT 'running',
    request_payload JSONB,
    response_body JSONB,
    error_message TEXT,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    UNIQUE (action_id, idempotency_key)
);

CREATE INDEX idx_action_attempts_action ON action_attempts(action_id);
CREATE INDEX idx_action_attempts_run ON action_attempts(execution_run_id);

ALTER TABLE recon_exports ADD COLUMN IF NOT EXISTS export_type TEXT NOT NULL DEFAULT 'all';
ALTER TABLE recon_exports ADD COLUMN IF NOT EXISTS scope_key TEXT NOT NULL DEFAULT 'all';
ALTER TABLE recon_exports ADD COLUMN IF NOT EXISTS content_hash TEXT;
ALTER TABLE recon_exports ADD COLUMN IF NOT EXISTS run_id UUID REFERENCES recon_runs(id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_recon_exports_scope_hash
    ON recon_exports(batch_id, scope_key, content_hash)
    WHERE content_hash IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_recon_exports_scope_hash;
ALTER TABLE recon_exports DROP COLUMN IF EXISTS run_id;
ALTER TABLE recon_exports DROP COLUMN IF EXISTS content_hash;
ALTER TABLE recon_exports DROP COLUMN IF EXISTS scope_key;
ALTER TABLE recon_exports DROP COLUMN IF EXISTS export_type;

DROP TABLE IF EXISTS action_attempts;

DROP INDEX IF EXISTS idx_recon_actions_idempotency;
ALTER TABLE recon_actions DROP COLUMN IF EXISTS run_id;
ALTER TABLE recon_actions DROP COLUMN IF EXISTS idempotency_key;

DROP INDEX IF EXISTS idx_loan_timelines_batch_loan;

DROP INDEX IF EXISTS idx_recon_flags_fingerprint;
ALTER TABLE recon_flags DROP COLUMN IF EXISTS run_id;
ALTER TABLE recon_flags DROP COLUMN IF EXISTS fingerprint;

DROP TABLE IF EXISTS recon_runs;
DROP TYPE IF EXISTS attempt_status;
DROP TYPE IF EXISTS run_status;
DROP TYPE IF EXISTS run_type;
