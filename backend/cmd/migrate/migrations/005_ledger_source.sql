-- +goose Up
-- +goose NO TRANSACTION
ALTER TYPE row_source ADD VALUE IF NOT EXISTS 'LEDGER';

ALTER TYPE run_type ADD VALUE IF NOT EXISTS 'three_way_recon';

ALTER TABLE recon_batches ADD COLUMN IF NOT EXISTS ledger_file_ref TEXT;

-- +goose Down
ALTER TABLE recon_batches DROP COLUMN IF EXISTS ledger_file_ref;
-- Note: PostgreSQL does not support removing enum values; LEDGER remains on row_source.
