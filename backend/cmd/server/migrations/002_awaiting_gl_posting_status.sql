-- +goose Up
-- +goose NO TRANSACTION
ALTER TYPE flag_status ADD VALUE IF NOT EXISTS 'AWAITING_GL_POSTING';

-- +goose StatementBegin
UPDATE recon_flags
SET issue_code = 'MISSING_IN_GL',
    status = 'AWAITING_GL_POSTING'
WHERE issue_code = 'PENDING_GL_CONFIRMATION'
   OR status::text = 'PENDING_GL_CONFIRMATION';
-- +goose StatementEnd

-- +goose Down
UPDATE recon_flags
SET issue_code = 'PENDING_GL_CONFIRMATION',
    status = 'PENDING_GL_CONFIRMATION'
WHERE status::text = 'AWAITING_GL_POSTING'
  AND issue_code = 'MISSING_IN_GL';
