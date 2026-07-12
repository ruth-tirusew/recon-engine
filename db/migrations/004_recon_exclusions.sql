-- +goose Up
-- +goose NO TRANSACTION
ALTER TYPE flag_status ADD VALUE IF NOT EXISTS 'INFORMATIONAL';

ALTER TABLE connection_profiles
    ADD COLUMN IF NOT EXISTS recon_exclusions JSONB NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE connection_profiles DROP COLUMN IF EXISTS recon_exclusions;
