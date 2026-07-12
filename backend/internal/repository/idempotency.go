package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kifiya/recon/internal/models"
)

func (s *Store) WithTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) CreateRun(ctx context.Context, batchID uuid.UUID, runType models.RunType) (*models.ReconRun, error) {
	var run models.ReconRun
	err := s.pool.QueryRow(ctx, `
		INSERT INTO recon_runs (batch_id, run_type, status)
		VALUES ($1, $2, 'running')
		RETURNING id, batch_id, run_type, status, started_at, finished_at, counts, error_summary, created_at
	`, batchID, runType).Scan(
		&run.ID, &run.BatchID, &run.RunType, &run.Status, &run.StartedAt, &run.FinishedAt,
		&run.Counts, &run.ErrorSummary, &run.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *Store) CompleteRun(ctx context.Context, runID uuid.UUID, status models.RunStatus, counts json.RawMessage, errSummary *string) error {
	now := time.Now().UTC()
	if counts == nil {
		counts = json.RawMessage("{}")
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_runs
		SET status = $2, finished_at = $3, counts = $4, error_summary = $5
		WHERE id = $1
	`, runID, status, now, counts, errSummary)
	return err
}

type UpsertFlagsResult struct {
	Inserted int
	Updated  int
}

func (s *Store) UpsertFlagsForRun(ctx context.Context, runID uuid.UUID, flags []models.ReconFlag) (*UpsertFlagsResult, error) {
	result := &UpsertFlagsResult{}
	for _, f := range flags {
		if f.Fingerprint == "" {
			return nil, fmt.Errorf("flag missing fingerprint")
		}
		var existingStatus models.FlagStatus
		err := s.pool.QueryRow(ctx, `
			SELECT status FROM recon_flags
			WHERE batch_id = $1 AND issue_code = $2 AND fingerprint = $3
		`, f.BatchID, f.IssueCode, f.Fingerprint).Scan(&existingStatus)
		if err == pgx.ErrNoRows {
			_, err = s.pool.Exec(ctx, `
				INSERT INTO recon_flags (
					batch_id, issue_code, fingerprint, severity, evidence_json, status,
					amount, gl_reference, fineract_reference, run_id
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			`, f.BatchID, f.IssueCode, f.Fingerprint, f.Severity, f.EvidenceJSON, f.Status,
				f.Amount, f.GLReference, f.FineractReference, runID)
			if err != nil {
				return nil, err
			}
			result.Inserted++
			continue
		}
		if err != nil {
			return nil, err
		}

		newStatus := f.Status
		if models.StatusPreservedOnReconUpsert(existingStatus) {
			newStatus = existingStatus
		}

		_, err = s.pool.Exec(ctx, `
			UPDATE recon_flags
			SET severity = $4, evidence_json = $5, status = $6, amount = $7,
				gl_reference = $8, fineract_reference = $9, run_id = $10
			WHERE batch_id = $1 AND issue_code = $2 AND fingerprint = $3
		`, f.BatchID, f.IssueCode, f.Fingerprint, f.Severity, f.EvidenceJSON, newStatus,
			f.Amount, f.GLReference, f.FineractReference, runID)
		if err != nil {
			return nil, err
		}
		result.Updated++
	}
	return result, nil
}

func (s *Store) FlagIDsWithOpenActions(ctx context.Context, batchID uuid.UUID) (map[uuid.UUID]struct{}, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT a.flag_id
		FROM recon_actions a
		INNER JOIN recon_flags f ON f.id = a.flag_id
		WHERE f.batch_id = $1
		  AND a.status IN ('dry_run', 'proposed', 'approved', 'executing')
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[uuid.UUID]struct{})
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func (s *Store) SupersedeFlagsNotInFingerprints(ctx context.Context, batchID uuid.UUID, issueCodes []string, fingerprints map[string]struct{}) ([]uuid.UUID, error) {
	if len(issueCodes) == 0 {
		return nil, nil
	}
	existing, err := s.ListFlags(ctx, batchID, "")
	if err != nil {
		return nil, err
	}
	openActions, err := s.FlagIDsWithOpenActions(ctx, batchID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]struct{}, len(issueCodes))
	for _, code := range issueCodes {
		allowed[code] = struct{}{}
	}

	var supersededIDs []uuid.UUID
	for _, f := range existing {
		if _, ok := allowed[f.IssueCode]; !ok {
			continue
		}
		if _, ok := fingerprints[f.Fingerprint]; ok {
			continue
		}
		if models.StatusPreservedOnReconUpsert(f.Status) {
			continue
		}
		if f.Status != models.FlagOpen && f.Status != models.FlagAwaitingGLPosting {
			continue
		}
		if _, ok := openActions[f.ID]; ok {
			continue
		}
		if err := s.UpdateFlagStatus(ctx, f.ID, models.FlagSuperseded); err != nil {
			return supersededIDs, err
		}
		supersededIDs = append(supersededIDs, f.ID)
	}
	return supersededIDs, nil
}

func (s *Store) UpsertLoanTimelines(ctx context.Context, timelines []models.LoanTimeline) error {
	for _, t := range timelines {
		_, err := s.pool.Exec(ctx, `
			INSERT INTO loan_timelines (batch_id, client_id, loan_id, status_events)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (batch_id, loan_id) DO UPDATE SET
				client_id = EXCLUDED.client_id,
				status_events = EXCLUDED.status_events
		`, t.BatchID, t.ClientID, t.LoanID, t.StatusEvents)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) FindActionByIdempotencyKey(ctx context.Context, flagID uuid.UUID, actionType, key string) (*models.ReconAction, error) {
	var a models.ReconAction
	err := s.pool.QueryRow(ctx, `
		SELECT id, flag_id, action_type, idempotency_key, payload_json, requires_approval, status,
			approved_by, approved_at, fineract_response, executed_at, run_id, created_at
		FROM recon_actions
		WHERE flag_id = $1 AND action_type = $2 AND idempotency_key = $3
	`, flagID, actionType, key).Scan(
		&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval,
		&a.Status, &a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) CreateActionWithKey(ctx context.Context, a *models.ReconAction) (*models.ReconAction, error) {
	err := s.pool.QueryRow(ctx, `
		INSERT INTO recon_actions (
			flag_id, action_type, idempotency_key, payload_json, requires_approval, status,
			approved_by, approved_at, fineract_response, executed_at, run_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, created_at
	`, a.FlagID, a.ActionType, a.IdempotencyKey, a.PayloadJSON, a.RequiresApproval, a.Status,
		a.ApprovedBy, a.ApprovedAt, a.FineractResponse, a.ExecutedAt, a.RunID).Scan(&a.ID, &a.CreatedAt)
	return a, err
}

func (s *Store) ClaimActionForExecution(ctx context.Context, actionID uuid.UUID) (*models.ReconAction, error) {
	var a models.ReconAction
	err := s.pool.QueryRow(ctx, `
		UPDATE recon_actions
		SET status = 'executing'
		WHERE id = $1 AND status IN ('dry_run', 'proposed', 'failed', 'unknown', 'approved')
		RETURNING id, flag_id, action_type, idempotency_key, payload_json, requires_approval, status,
			approved_by, approved_at, fineract_response, executed_at, run_id, created_at
	`, actionID).Scan(
		&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval,
		&a.Status, &a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt,
	)
	if err == pgx.ErrNoRows {
		return s.GetAction(ctx, actionID)
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) CreateActionAttempt(ctx context.Context, attempt *models.ActionAttempt) (*models.ActionAttempt, error) {
	err := s.pool.QueryRow(ctx, `
		INSERT INTO action_attempts (
			action_id, execution_run_id, idempotency_key, status, request_payload
		) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (action_id, idempotency_key) DO UPDATE SET
			status = EXCLUDED.status,
			request_payload = EXCLUDED.request_payload,
			started_at = NOW(),
			finished_at = NULL,
			response_body = NULL,
			error_message = NULL
		RETURNING id, started_at
	`, attempt.ActionID, attempt.ExecutionRunID, attempt.IdempotencyKey, attempt.Status, attempt.RequestPayload,
	).Scan(&attempt.ID, &attempt.StartedAt)
	if err != nil {
		return nil, err
	}
	return attempt, nil
}

func (s *Store) CompleteActionAttempt(ctx context.Context, attemptID uuid.UUID, status models.AttemptStatus, response json.RawMessage, errMsg *string) error {
	now := time.Now().UTC()
	_, err := s.pool.Exec(ctx, `
		UPDATE action_attempts
		SET status = $2, response_body = $3, error_message = $4, finished_at = $5
		WHERE id = $1
	`, attemptID, status, response, errMsg, now)
	return err
}

func (s *Store) FindExportByScopeHash(ctx context.Context, batchID uuid.UUID, scopeKey, contentHash string) (*models.ReconExport, error) {
	var e models.ReconExport
	err := s.pool.QueryRow(ctx, `
		SELECT id, batch_id, file_ref, export_type, scope_key, content_hash, run_id, generated_at
		FROM recon_exports
		WHERE batch_id = $1 AND scope_key = $2 AND content_hash = $3
	`, batchID, scopeKey, contentHash).Scan(
		&e.ID, &e.BatchID, &e.FileRef, &e.ExportType, &e.ScopeKey, &e.ContentHash, &e.RunID, &e.GeneratedAt,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) GetLatestExportByScope(ctx context.Context, batchID uuid.UUID, scopeKey string) (*models.ReconExport, error) {
	var e models.ReconExport
	err := s.pool.QueryRow(ctx, `
		SELECT id, batch_id, file_ref, export_type, scope_key, content_hash, run_id, generated_at
		FROM recon_exports
		WHERE batch_id = $1 AND scope_key = $2
		ORDER BY generated_at DESC
		LIMIT 1
	`, batchID, scopeKey).Scan(
		&e.ID, &e.BatchID, &e.FileRef, &e.ExportType, &e.ScopeKey, &e.ContentHash, &e.RunID, &e.GeneratedAt,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) CreateExportRecord(ctx context.Context, batchID uuid.UUID, fileRef, exportType, scopeKey, contentHash string, runID *uuid.UUID) (*models.ReconExport, error) {
	var e models.ReconExport
	err := s.pool.QueryRow(ctx, `
		INSERT INTO recon_exports (batch_id, file_ref, export_type, scope_key, content_hash, run_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, batch_id, file_ref, export_type, scope_key, content_hash, run_id, generated_at
	`, batchID, fileRef, exportType, scopeKey, contentHash, runID).Scan(
		&e.ID, &e.BatchID, &e.FileRef, &e.ExportType, &e.ScopeKey, &e.ContentHash, &e.RunID, &e.GeneratedAt,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) ListDryRunReviewItems(ctx context.Context, batchID uuid.UUID) ([]DryRunReviewItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT f.id, f.batch_id, f.issue_code, f.fingerprint, f.severity, f.evidence_json, f.status, f.amount,
			f.gl_reference, f.fineract_reference, f.run_id, f.created_at, f.resolved_at,
			a.id, a.flag_id, a.action_type, a.idempotency_key, a.payload_json, a.requires_approval, a.status,
			a.approved_by, a.approved_at, a.fineract_response, a.executed_at, a.run_id, a.created_at
		FROM recon_actions a
		INNER JOIN recon_flags f ON f.id = a.flag_id
		WHERE f.batch_id = $1
		ORDER BY f.created_at, a.created_at DESC
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type keyed struct {
		flag    models.ReconFlag
		actions []models.ReconAction
	}
	byFlag := make(map[uuid.UUID]*keyed)
	var order []uuid.UUID

	for rows.Next() {
		var f models.ReconFlag
		var a models.ReconAction
		if err := rows.Scan(
			&f.ID, &f.BatchID, &f.IssueCode, &f.Fingerprint, &f.Severity, &f.EvidenceJSON, &f.Status, &f.Amount,
			&f.GLReference, &f.FineractReference, &f.RunID, &f.CreatedAt, &f.ResolvedAt,
			&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval, &a.Status,
			&a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		if _, ok := byFlag[f.ID]; !ok {
			byFlag[f.ID] = &keyed{flag: f}
			order = append(order, f.ID)
		}
		byFlag[f.ID].actions = append(byFlag[f.ID].actions, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	items := make([]DryRunReviewItem, 0, len(order))
	for _, id := range order {
		entry := byFlag[id]
		items = append(items, DryRunReviewItem{Flag: entry.flag, Actions: entry.actions})
	}
	return items, nil
}

type DryRunReviewItem struct {
	Flag    models.ReconFlag
	Actions []models.ReconAction
}

func (s *Store) ListActionableDryRunActions(ctx context.Context, batchID uuid.UUID) ([]models.ReconAction, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.flag_id, a.action_type, a.idempotency_key, a.payload_json, a.requires_approval, a.status,
			a.approved_by, a.approved_at, a.fineract_response, a.executed_at, a.run_id, a.created_at
		FROM recon_actions a
		INNER JOIN recon_flags f ON f.id = a.flag_id
		WHERE f.batch_id = $1
		  AND a.status IN ('dry_run', 'proposed', 'failed', 'unknown')
		ORDER BY a.created_at
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActions(rows)
}

func (s *Store) ListApprovedActions(ctx context.Context, batchID uuid.UUID) ([]models.ReconAction, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.flag_id, a.action_type, a.idempotency_key, a.payload_json, a.requires_approval, a.status,
			a.approved_by, a.approved_at, a.fineract_response, a.executed_at, a.run_id, a.created_at
		FROM recon_actions a
		INNER JOIN recon_flags f ON f.id = a.flag_id
		WHERE f.batch_id = $1 AND a.status IN ('approved', 'failed', 'unknown')
		ORDER BY a.created_at
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanActions(rows)
}

func scanActions(rows pgx.Rows) ([]models.ReconAction, error) {
	var out []models.ReconAction
	for rows.Next() {
		var a models.ReconAction
		if err := rows.Scan(
			&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval,
			&a.Status, &a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetRun(ctx context.Context, runID uuid.UUID) (*models.ReconRun, error) {
	var run models.ReconRun
	err := s.pool.QueryRow(ctx, `
		SELECT id, batch_id, run_type, status, started_at, finished_at, counts, error_summary, created_at
		FROM recon_runs WHERE id = $1
	`, runID).Scan(
		&run.ID, &run.BatchID, &run.RunType, &run.Status, &run.StartedAt, &run.FinishedAt,
		&run.Counts, &run.ErrorSummary, &run.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *Store) ListFlagsByRunID(ctx context.Context, batchID, runID uuid.UUID) ([]models.ReconFlag, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE batch_id = $1 AND run_id = $2
		ORDER BY issue_code, created_at
	`, batchID, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFlags(rows)
}

func (s *Store) GetFlagsByIDs(ctx context.Context, ids []uuid.UUID) ([]models.ReconFlag, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE id = ANY($1)
		ORDER BY issue_code, created_at
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFlags(rows)
}
