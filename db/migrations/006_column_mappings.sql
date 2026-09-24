-- +goose Up
CREATE TABLE column_mappings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    source row_source NOT NULL,
    columns JSONB NOT NULL DEFAULT '{}',
    defaults JSONB NOT NULL DEFAULT '{}',
    is_default BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (source, name)
);

-- At most one default mapping per source.
CREATE UNIQUE INDEX idx_column_mappings_default ON column_mappings(source) WHERE is_default;

ALTER TABLE recon_batches ADD COLUMN IF NOT EXISTS mapping_ids JSONB NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE recon_batches DROP COLUMN IF EXISTS mapping_ids;
DROP TABLE IF EXISTS column_mappings;
