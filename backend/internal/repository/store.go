package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kifiya/recon/internal/models"
)

type Store struct {
	pool *pgxpool.Pool
}

const (
	flagBreakDateSQL = `COALESCE(
		NULLIF(evidence_json->>'posting_date', '')::date,
		NULLIF(evidence_json->>'transaction_date', '')::date,
		NULLIF(evidence_json->>'gl_posting_date', '')::date,
		NULLIF(evidence_json->>'fineract_tx_date', '')::date,
		created_at::date
	)`
	flagLoanIDSQL = `COALESCE(
		NULLIF(evidence_json->>'loan_id', ''),
		NULLIF(evidence_json->>'possible_loan_id', ''),
		NULLIF(evidence_json->>'loan_a', '')
	)`
	unresolvedFlagStatusSQL = `status::text IN ('OPEN', 'AWAITING_GL_POSTING', 'PENDING_GL_CONFIRMATION')`
	normalizedIssueCodeSQL   = `CASE WHEN issue_code = 'PENDING_GL_CONFIRMATION' THEN 'MISSING_IN_GL' ELSE issue_code END`
	// Excludes flags produced by the ledger three-way pass (they reuse two-way issue codes).
	excludeThreeWayRunSQL = ` AND (run_id IS NULL OR NOT EXISTS (
		SELECT 1 FROM recon_runs r WHERE r.id = recon_flags.run_id AND r.run_type = 'three_way_recon'
	))`
)

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) CreateConnectionProfile(ctx context.Context, name, baseURL string, authMode models.AuthMode, credsEncrypted []byte, tenantID string, lagHours, driftDays int, exclusions models.ReconExclusions) (*models.ConnectionProfile, error) {
	exclusionsJSON, err := json.Marshal(exclusions)
	if err != nil {
		return nil, err
	}
	var p models.ConnectionProfile
	err = s.pool.QueryRow(ctx, `
		INSERT INTO connection_profiles (name, base_url, auth_mode, credentials_encrypted, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, name, base_url, auth_mode, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions, created_at, updated_at
	`, name, baseURL, authMode, credsEncrypted, tenantID, lagHours, driftDays, exclusionsJSON).Scan(
		&p.ID, &p.Name, &p.BaseURL, &p.AuthMode, &p.FineractTenantID,
		&p.GLPostingLagThresholdHours, &p.DayDriftToleranceDays, &exclusionsJSON, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(exclusionsJSON, &p.ReconExclusions)
	return &p, nil
}

func (s *Store) UpdateConnectionProfile(ctx context.Context, id uuid.UUID, name, baseURL string, authMode models.AuthMode, credsEncrypted []byte, tenantID string, lagHours, driftDays int, exclusions models.ReconExclusions, updateCreds bool) (*models.ConnectionProfile, error) {
	exclusionsJSON, err := json.Marshal(exclusions)
	if err != nil {
		return nil, err
	}
	var p models.ConnectionProfile
	if updateCreds {
		err := s.pool.QueryRow(ctx, `
			UPDATE connection_profiles
			SET name = $2, base_url = $3, auth_mode = $4, credentials_encrypted = $5,
				fineract_tenant_id = $6, gl_posting_lag_threshold_hours = $7, day_drift_tolerance_days = $8,
				recon_exclusions = $9, updated_at = NOW()
			WHERE id = $1
			RETURNING id, name, base_url, auth_mode, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions, created_at, updated_at
		`, id, name, baseURL, authMode, credsEncrypted, tenantID, lagHours, driftDays, exclusionsJSON).Scan(
			&p.ID, &p.Name, &p.BaseURL, &p.AuthMode, &p.FineractTenantID,
			&p.GLPostingLagThresholdHours, &p.DayDriftToleranceDays, &exclusionsJSON, &p.CreatedAt, &p.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(exclusionsJSON, &p.ReconExclusions)
		return &p, nil
	}

	err = s.pool.QueryRow(ctx, `
		UPDATE connection_profiles
		SET name = $2, base_url = $3, auth_mode = $4,
			fineract_tenant_id = $5, gl_posting_lag_threshold_hours = $6, day_drift_tolerance_days = $7,
			recon_exclusions = $8, updated_at = NOW()
		WHERE id = $1
		RETURNING id, name, base_url, auth_mode, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions, created_at, updated_at
	`, id, name, baseURL, authMode, tenantID, lagHours, driftDays, exclusionsJSON).Scan(
		&p.ID, &p.Name, &p.BaseURL, &p.AuthMode, &p.FineractTenantID,
		&p.GLPostingLagThresholdHours, &p.DayDriftToleranceDays, &exclusionsJSON, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(exclusionsJSON, &p.ReconExclusions)
	return &p, nil
}

func (s *Store) GetConnectionProfile(ctx context.Context, id uuid.UUID) (*models.ConnectionProfile, error) {
	var p models.ConnectionProfile
	var exclusionsJSON []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, base_url, auth_mode, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions, created_at, updated_at
		FROM connection_profiles WHERE id = $1
	`, id).Scan(&p.ID, &p.Name, &p.BaseURL, &p.AuthMode, &p.FineractTenantID,
		&p.GLPostingLagThresholdHours, &p.DayDriftToleranceDays, &exclusionsJSON, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(exclusionsJSON, &p.ReconExclusions)
	return &p, nil
}

func (s *Store) GetConnectionProfileCredentials(ctx context.Context, id uuid.UUID) ([]byte, error) {
	var creds []byte
	err := s.pool.QueryRow(ctx, `SELECT credentials_encrypted FROM connection_profiles WHERE id = $1`, id).Scan(&creds)
	return creds, err
}

func (s *Store) ListConnectionProfiles(ctx context.Context) ([]models.ConnectionProfile, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, base_url, auth_mode, fineract_tenant_id, gl_posting_lag_threshold_hours, day_drift_tolerance_days, recon_exclusions, created_at, updated_at
		FROM connection_profiles ORDER BY name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ConnectionProfile
	for rows.Next() {
		var p models.ConnectionProfile
		var exclusionsJSON []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &p.AuthMode, &p.FineractTenantID,
			&p.GLPostingLagThresholdHours, &p.DayDriftToleranceDays, &exclusionsJSON, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(exclusionsJSON, &p.ReconExclusions)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateBatch(ctx context.Context, profileID *uuid.UUID) (*models.ReconBatch, error) {
	var b models.ReconBatch
	err := s.pool.QueryRow(ctx, `
		INSERT INTO recon_batches (connection_profile_id) VALUES ($1)
		RETURNING id, uploaded_at, gl_file_ref, fineract_file_ref, status, error_report, connection_profile_id, created_at, updated_at
	`, profileID).Scan(&b.ID, &b.UploadedAt, &b.GLFileRef, &b.FineractFileRef, &b.Status, &b.ErrorReport, &b.ConnectionProfileID, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *Store) UpdateBatchStatus(ctx context.Context, id uuid.UUID, status models.BatchStatus, errorReport json.RawMessage) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_batches SET status = $2, error_report = $3, updated_at = NOW() WHERE id = $1
	`, id, status, errorReport)
	return err
}

func (s *Store) UpdateBatchFiles(ctx context.Context, id uuid.UUID, glRef, fineractRef string, ledgerRef *string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_batches SET gl_file_ref = $2, fineract_file_ref = $3, ledger_file_ref = $4, updated_at = NOW() WHERE id = $1
	`, id, glRef, fineractRef, ledgerRef)
	return err
}

// SetBatchMappings merges the given source -> mapping IDs into the batch's
// recorded mappings; a nil ID clears that source (auto-detected).
func (s *Store) SetBatchMappings(ctx context.Context, id uuid.UUID, mappings map[models.RowSource]*uuid.UUID) error {
	set := map[models.RowSource]uuid.UUID{}
	clear := []string{}
	for src, mid := range mappings {
		if mid == nil {
			clear = append(clear, string(src))
		} else {
			set[src] = *mid
		}
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_batches SET mapping_ids = (mapping_ids - $3::text[]) || $2::jsonb, updated_at = NOW() WHERE id = $1
	`, id, set, clear)
	return err
}

func (s *Store) UpdateBatchLedgerFile(ctx context.Context, id uuid.UUID, ledgerRef string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_batches SET ledger_file_ref = $2, updated_at = NOW() WHERE id = $1
	`, id, ledgerRef)
	return err
}

// GetGLMaxDate returns the latest posting_date across all GL rows for a batch.
// This is used as the ceiling when comparing live Fineract totals so that
// repayments posted in Fineract after the GL export was cut are excluded.
func (s *Store) GetGLMaxDate(ctx context.Context, batchID uuid.UUID) (time.Time, error) {
	var maxDate time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT MAX((normalized_row->>'posting_date')::date)
		FROM recon_batch_rows
		WHERE batch_id = $1 AND source = 'GL'
	`, batchID).Scan(&maxDate)
	return maxDate, err
}

func (s *Store) DeleteBatchRowsBySource(ctx context.Context, batchID uuid.UUID, source models.RowSource) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM recon_batch_rows WHERE batch_id = $1 AND source = $2
	`, batchID, source)
	return err
}

func (s *Store) GetBatch(ctx context.Context, id uuid.UUID) (*models.ReconBatch, error) {
	var b models.ReconBatch
	err := s.pool.QueryRow(ctx, `
		SELECT id, uploaded_at, gl_file_ref, fineract_file_ref, ledger_file_ref, status, error_report, connection_profile_id, mapping_ids, created_at, updated_at
		FROM recon_batches WHERE id = $1
	`, id).Scan(&b.ID, &b.UploadedAt, &b.GLFileRef, &b.FineractFileRef, &b.LedgerFileRef, &b.Status, &b.ErrorReport, &b.ConnectionProfileID, &b.MappingIDs, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *Store) ListBatches(ctx context.Context, filter models.BatchListFilter) ([]models.ReconBatch, error) {
	// Omit error_report — failed batches can store megabytes of per-row validation errors.
	query := `
		SELECT id, uploaded_at, gl_file_ref, fineract_file_ref, ledger_file_ref, status, connection_profile_id, created_at, updated_at
		FROM recon_batches WHERE 1=1`
	args := []any{}
	argN := 1
	if filter.Status != nil {
		query += fmt.Sprintf(" AND status = $%d", argN)
		args = append(args, *filter.Status)
		argN++
	}
	if filter.ProfileID != nil {
		query += fmt.Sprintf(" AND connection_profile_id = $%d", argN)
		args = append(args, *filter.ProfileID)
		argN++
	}
	if filter.UploadedAfter != nil {
		query += fmt.Sprintf(" AND uploaded_at >= $%d", argN)
		args = append(args, *filter.UploadedAfter)
		argN++
	}
	if filter.UploadedBefore != nil {
		query += fmt.Sprintf(" AND uploaded_at < $%d", argN)
		args = append(args, *filter.UploadedBefore)
		argN++
	}
	query += " ORDER BY created_at DESC"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconBatch
	for rows.Next() {
		var b models.ReconBatch
		if err := rows.Scan(&b.ID, &b.UploadedAt, &b.GLFileRef, &b.FineractFileRef, &b.LedgerFileRef, &b.Status, &b.ConnectionProfileID, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) InsertBatchRows(ctx context.Context, rows []models.ReconBatchRow) error {
	if len(rows) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, r := range rows {
		batch.Queue(`
			INSERT INTO recon_batch_rows (batch_id, source, row_number, raw_row, normalized_row)
			VALUES ($1, $2, $3, $4, $5)
		`, r.BatchID, r.Source, r.RowNumber, r.RawRow, r.NormalizedRow)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range rows {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetBatchRows(ctx context.Context, batchID uuid.UUID, source models.RowSource) ([]models.ReconBatchRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, batch_id, source, row_number, raw_row, normalized_row, created_at
		FROM recon_batch_rows WHERE batch_id = $1 AND source = $2 ORDER BY row_number
	`, batchID, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconBatchRow
	for rows.Next() {
		var r models.ReconBatchRow
		if err := rows.Scan(&r.ID, &r.BatchID, &r.Source, &r.RowNumber, &r.RawRow, &r.NormalizedRow, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFlagsForBatch(ctx context.Context, batchID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM recon_flags WHERE batch_id = $1`, batchID)
	return err
}

func (s *Store) InsertFlags(ctx context.Context, flags []models.ReconFlag) error {
	if len(flags) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, f := range flags {
		fp := f.Fingerprint
		if fp == "" {
			fp = f.ID.String()
		}
		batch.Queue(`
			INSERT INTO recon_flags (batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		`, f.BatchID, f.IssueCode, fp, f.Severity, f.EvidenceJSON, f.Status, f.Amount, f.GLReference, f.FineractReference, f.RunID)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range flags {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CountFlags(ctx context.Context, batchID uuid.UUID, issueCode string) (int, error) {
	q := `SELECT COUNT(*) FROM recon_flags WHERE batch_id = $1` + excludeThreeWayRunSQL
	args := []any{batchID}
	if issueCode != "" {
		q += ` AND issue_code = $2`
		args = append(args, issueCode)
	}
	var count int
	err := s.pool.QueryRow(ctx, q, args...).Scan(&count)
	return count, err
}

func (s *Store) ListFlagsPage(ctx context.Context, batchID uuid.UUID, issueCode string, limit, offset int, sortField, sortDir string) ([]models.ReconFlag, error) {
	q := `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE batch_id = $1` + excludeThreeWayRunSQL
	args := []any{batchID}
	if issueCode != "" {
		q += ` AND issue_code = $2`
		args = append(args, issueCode)
	}

	order := "amount DESC NULLS LAST, created_at"
	dir := "ASC"
	if strings.EqualFold(sortDir, "desc") {
		dir = "DESC"
	}
	switch sortField {
	case "loan_id":
		order = flagLoanIDSQL + " " + dir + " NULLS LAST, created_at"
	case "issue_code":
		order = "issue_code " + dir + ", created_at"
	case "status":
		order = "status " + dir + ", created_at"
	case "severity":
		order = "severity " + dir + ", created_at"
	case "amount":
		if dir == "DESC" {
			order = "amount DESC NULLS LAST, created_at"
		} else {
			order = "amount ASC NULLS LAST, created_at"
		}
	}

	q += ` ORDER BY ` + order + ` LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconFlag
	for rows.Next() {
		var f models.ReconFlag
		if err := rows.Scan(&f.ID, &f.BatchID, &f.IssueCode, &f.Fingerprint, &f.Severity, &f.EvidenceJSON, &f.Status, &f.Amount, &f.GLReference, &f.FineractReference, &f.RunID, &f.CreatedAt, &f.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ListFlags(ctx context.Context, batchID uuid.UUID, issueCode string) ([]models.ReconFlag, error) {
	q := `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE batch_id = $1` + excludeThreeWayRunSQL
	args := []any{batchID}
	if issueCode != "" {
		q += ` AND issue_code = $2`
		args = append(args, issueCode)
	}
	q += ` ORDER BY created_at`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconFlag
	for rows.Next() {
		var f models.ReconFlag
		if err := rows.Scan(&f.ID, &f.BatchID, &f.IssueCode, &f.Fingerprint, &f.Severity, &f.EvidenceJSON, &f.Status, &f.Amount, &f.GLReference, &f.FineractReference, &f.RunID, &f.CreatedAt, &f.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) GetFlag(ctx context.Context, id uuid.UUID) (*models.ReconFlag, error) {
	var f models.ReconFlag
	err := s.pool.QueryRow(ctx, `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE id = $1
	`, id).Scan(&f.ID, &f.BatchID, &f.IssueCode, &f.Fingerprint, &f.Severity, &f.EvidenceJSON, &f.Status, &f.Amount, &f.GLReference, &f.FineractReference, &f.RunID, &f.CreatedAt, &f.ResolvedAt)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *Store) UpdateFlagStatus(ctx context.Context, id uuid.UUID, status models.FlagStatus) error {
	var resolvedAt *time.Time
	if status == models.FlagResolved {
		now := time.Now().UTC()
		resolvedAt = &now
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_flags SET status = $2, resolved_at = $3 WHERE id = $1
	`, id, status, resolvedAt)
	return err
}

func (s *Store) CreateAction(ctx context.Context, a *models.ReconAction) (*models.ReconAction, error) {
	if a.IdempotencyKey == "" {
		a.IdempotencyKey = uuid.New().String()
	}
	return s.CreateActionWithKey(ctx, a)
}

func (s *Store) GetAction(ctx context.Context, id uuid.UUID) (*models.ReconAction, error) {
	var a models.ReconAction
	err := s.pool.QueryRow(ctx, `
		SELECT id, flag_id, action_type, idempotency_key, payload_json, requires_approval, status, approved_by, approved_at, fineract_response, executed_at, run_id, created_at
		FROM recon_actions WHERE id = $1
	`, id).Scan(&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval, &a.Status, &a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) UpdateAction(ctx context.Context, a *models.ReconAction) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE recon_actions SET status = $2, approved_by = $3, approved_at = $4, fineract_response = $5, executed_at = $6
		WHERE id = $1
	`, a.ID, a.Status, a.ApprovedBy, a.ApprovedAt, a.FineractResponse, a.ExecutedAt)
	return err
}

func (s *Store) ListActions(ctx context.Context, flagID uuid.UUID) ([]models.ReconAction, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, flag_id, action_type, idempotency_key, payload_json, requires_approval, status, approved_by, approved_at, fineract_response, executed_at, run_id, created_at
		FROM recon_actions WHERE flag_id = $1 ORDER BY created_at DESC
	`, flagID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconAction
	for rows.Next() {
		var a models.ReconAction
		if err := rows.Scan(&a.ID, &a.FlagID, &a.ActionType, &a.IdempotencyKey, &a.PayloadJSON, &a.RequiresApproval, &a.Status, &a.ApprovedBy, &a.ApprovedAt, &a.FineractResponse, &a.ExecutedAt, &a.RunID, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CreateExport(ctx context.Context, batchID uuid.UUID, fileRef string) (*models.ReconExport, error) {
	return s.CreateExportRecord(ctx, batchID, fileRef, "all", "all", "", nil)
}

func (s *Store) GetExport(ctx context.Context, id uuid.UUID) (*models.ReconExport, error) {
	var e models.ReconExport
	err := s.pool.QueryRow(ctx, `
		SELECT id, batch_id, file_ref, export_type, scope_key, content_hash, run_id, generated_at FROM recon_exports WHERE id = $1
	`, id).Scan(&e.ID, &e.BatchID, &e.FileRef, &e.ExportType, &e.ScopeKey, &e.ContentHash, &e.RunID, &e.GeneratedAt)
	return &e, err
}

func (s *Store) ListExports(ctx context.Context, batchID uuid.UUID) ([]models.ReconExport, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, batch_id, file_ref, export_type, scope_key, content_hash, run_id, generated_at FROM recon_exports WHERE batch_id = $1 ORDER BY generated_at DESC
	`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ReconExport
	for rows.Next() {
		var e models.ReconExport
		if err := rows.Scan(&e.ID, &e.BatchID, &e.FileRef, &e.ExportType, &e.ScopeKey, &e.ContentHash, &e.RunID, &e.GeneratedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) UpsertPositionDaily(ctx context.Context, date time.Time, issueCode string, openCount int, openValue float64, resolvedCount int, resolvedValue float64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO recon_position_daily (snapshot_date, issue_code, open_count, open_value, resolved_count, resolved_value)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (snapshot_date, issue_code) DO UPDATE SET
			open_count = EXCLUDED.open_count,
			open_value = EXCLUDED.open_value,
			resolved_count = EXCLUDED.resolved_count,
			resolved_value = EXCLUDED.resolved_value
	`, date, issueCode, openCount, openValue, resolvedCount, resolvedValue)
	return err
}

func (s *Store) ListPositionDaily(ctx context.Context, from, to time.Time) ([]models.PositionDaily, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, snapshot_date, issue_code, open_count, open_value, resolved_count, resolved_value, created_at
		FROM recon_position_daily WHERE snapshot_date >= $1 AND snapshot_date <= $2 ORDER BY snapshot_date, issue_code
	`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.PositionDaily
	for rows.Next() {
		var p models.PositionDaily
		if err := rows.Scan(&p.ID, &p.SnapshotDate, &p.IssueCode, &p.OpenCount, &p.OpenValue, &p.ResolvedCount, &p.ResolvedValue, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) InsertLoanTimelines(ctx context.Context, timelines []models.LoanTimeline) error {
	if len(timelines) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, t := range timelines {
		batch.Queue(`
			INSERT INTO loan_timelines (batch_id, client_id, loan_id, status_events)
			VALUES ($1, $2, $3, $4)
		`, t.BatchID, t.ClientID, t.LoanID, t.StatusEvents)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range timelines {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListLoanTimelines(ctx context.Context, batchID uuid.UUID, clientID string) ([]models.LoanTimeline, error) {
	q := `SELECT id, batch_id, client_id, loan_id, status_events, created_at FROM loan_timelines WHERE batch_id = $1`
	args := []any{batchID}
	if clientID != "" {
		q += ` AND client_id = $2`
		args = append(args, clientID)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.LoanTimeline
	for rows.Next() {
		var t models.LoanTimeline
		if err := rows.Scan(&t.ID, &t.BatchID, &t.ClientID, &t.LoanID, &t.StatusEvents, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ListAutomationRules(ctx context.Context) ([]models.AutomationRule, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, issue_type, conditions, action_type, requires_approval, enabled, created_at
		FROM automation_rules ORDER BY name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.AutomationRule
	for rows.Next() {
		var r models.AutomationRule
		if err := rows.Scan(&r.ID, &r.Name, &r.IssueType, &r.Conditions, &r.ActionType, &r.RequiresApproval, &r.Enabled, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateAutomationRule(ctx context.Context, r *models.AutomationRule) (*models.AutomationRule, error) {
	err := s.pool.QueryRow(ctx, `
		INSERT INTO automation_rules (name, issue_type, conditions, action_type, requires_approval, enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at
	`, r.Name, r.IssueType, r.Conditions, r.ActionType, r.RequiresApproval, r.Enabled).Scan(&r.ID, &r.CreatedAt)
	return r, err
}

func (s *Store) GetAutomationRule(ctx context.Context, id uuid.UUID) (*models.AutomationRule, error) {
	var r models.AutomationRule
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, issue_type, conditions, action_type, requires_approval, enabled, created_at
		FROM automation_rules WHERE id = $1
	`, id).Scan(&r.ID, &r.Name, &r.IssueType, &r.Conditions, &r.ActionType, &r.RequiresApproval, &r.Enabled, &r.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) UpdateAutomationRule(ctx context.Context, r *models.AutomationRule) (*models.AutomationRule, error) {
	err := s.pool.QueryRow(ctx, `
		UPDATE automation_rules
		SET name = $2, issue_type = $3, conditions = $4, action_type = $5, requires_approval = $6, enabled = $7
		WHERE id = $1
		RETURNING created_at
	`, r.ID, r.Name, r.IssueType, r.Conditions, r.ActionType, r.RequiresApproval, r.Enabled).Scan(&r.CreatedAt)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) DeleteAutomationRule(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM automation_rules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

const columnMappingCols = `id, name, source, columns, defaults, is_default, created_at, updated_at`

func scanColumnMapping(row pgx.Row) (*models.ColumnMapping, error) {
	var m models.ColumnMapping
	if err := row.Scan(&m.ID, &m.Name, &m.Source, &m.Columns, &m.Defaults, &m.IsDefault, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) ListColumnMappings(ctx context.Context) ([]models.ColumnMapping, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+columnMappingCols+` FROM column_mappings ORDER BY source, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ColumnMapping{}
	for rows.Next() {
		m, err := scanColumnMapping(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) GetColumnMapping(ctx context.Context, id uuid.UUID) (*models.ColumnMapping, error) {
	return scanColumnMapping(s.pool.QueryRow(ctx, `SELECT `+columnMappingCols+` FROM column_mappings WHERE id = $1`, id))
}

// GetDefaultColumnMapping returns the source's default mapping, or nil when
// none is marked default.
func (s *Store) GetDefaultColumnMapping(ctx context.Context, source models.RowSource) (*models.ColumnMapping, error) {
	m, err := scanColumnMapping(s.pool.QueryRow(ctx, `SELECT `+columnMappingCols+` FROM column_mappings WHERE source = $1 AND is_default`, source))
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return m, err
}

// SaveColumnMapping inserts (zero ID) or updates a mapping. Marking it
// default clears the flag on the source's other mappings in the same tx.
func (s *Store) SaveColumnMapping(ctx context.Context, m *models.ColumnMapping) (*models.ColumnMapping, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if m.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE column_mappings SET is_default = false WHERE source = $1 AND id <> $2`, m.Source, m.ID); err != nil {
			return nil, err
		}
	}
	var saved *models.ColumnMapping
	if m.ID == uuid.Nil {
		saved, err = scanColumnMapping(tx.QueryRow(ctx, `
			INSERT INTO column_mappings (name, source, columns, defaults, is_default)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING `+columnMappingCols, m.Name, m.Source, m.Columns, m.Defaults, m.IsDefault))
	} else {
		saved, err = scanColumnMapping(tx.QueryRow(ctx, `
			UPDATE column_mappings
			SET name = $2, source = $3, columns = $4, defaults = $5, is_default = $6, updated_at = NOW()
			WHERE id = $1
			RETURNING `+columnMappingCols, m.ID, m.Name, m.Source, m.Columns, m.Defaults, m.IsDefault))
	}
	if err != nil {
		return nil, err
	}
	return saved, tx.Commit(ctx)
}

func (s *Store) DeleteColumnMapping(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM column_mappings WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) OpenFlagsCumulative(ctx context.Context) ([]models.CumulativePosition, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ` + normalizedIssueCodeSQL + `,
			COUNT(*) FILTER (WHERE ` + unresolvedFlagStatusSQL + `) AS open_count,
			COALESCE(SUM(amount) FILTER (WHERE ` + unresolvedFlagStatusSQL + `), 0) AS open_value,
			COALESCE(MAX((CURRENT_DATE - ` + flagBreakDateSQL + `)) FILTER (WHERE ` + unresolvedFlagStatusSQL + `), 0) AS oldest_days
		FROM recon_flags
		GROUP BY 1
		HAVING COUNT(*) FILTER (WHERE ` + unresolvedFlagStatusSQL + `) > 0
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.CumulativePosition
	for rows.Next() {
		var c models.CumulativePosition
		if err := rows.Scan(&c.IssueCode, &c.OpenCount, &c.OpenValue, &c.OldestDays); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) BatchSummary(ctx context.Context, batchID uuid.UUID) (*models.BatchSummary, error) {
	batch, err := s.GetBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	flags, err := s.ListFlags(ctx, batchID, "")
	if err != nil {
		return nil, err
	}
	glExcluded, glExcludedTotal := s.latestReconRunGLExclusions(ctx, batchID)
	summary := &models.BatchSummary{
		BatchID:     batchID,
		Status:      batch.Status,
		ByIssueType: make(map[string]models.IssueCounts),
		Informational: models.InformationalSummary{
			GLExcludedByTrnCode: glExcluded,
			GLExcludedRowCount:  glExcludedTotal,
		},
	}
	for _, f := range flags {
		summary.TotalFlags++
		ic := summary.ByIssueType[f.IssueCode]
		ic.Total++
		if f.IssueCode == models.IssueUnassociatedGLAccount {
			summary.UnassociatedAccountCount++
		}
		if f.Status == models.FlagInformational {
			summary.InformationalCount++
			if f.Amount != nil {
				summary.InformationalValue += *f.Amount
				summary.Informational.KnownUnreliableDayCount++
				summary.Informational.KnownUnreliableDayValue += *f.Amount
			}
			summary.ByIssueType[f.IssueCode] = ic
			continue
		}
		isOpen := models.IsUnresolvedFlagStatus(f.Status)
		if f.Amount != nil {
			ic.Value += *f.Amount
			if f.IssueCode == models.IssueUnassociatedGLAccount {
				summary.UnassociatedAccountValue += *f.Amount
			} else if isOpen {
				switch f.IssueCode {
				case models.IssueMissingInFineract:
					summary.VarianceBreakdown.MissingInFineract += *f.Amount
				case models.IssueMissingInGL:
					summary.VarianceBreakdown.MissingInGL += *f.Amount
				case models.IssueOverpayment:
					summary.VarianceBreakdown.Overpayment += *f.Amount
					summary.TotalOverpaidAmount += *f.Amount
				}
			}
		}
		if f.Status == models.FlagResolved {
			ic.Resolved++
			summary.ResolvedCount++
		} else if f.Status == models.FlagSuperseded {
			// superseded findings are retained for audit but not counted as open exposure
		} else {
			ic.Open++
			summary.OpenCount++
		}
		summary.ByIssueType[f.IssueCode] = ic
	}
	summary.VarianceBreakdown.NetVariance = summary.VarianceBreakdown.MissingInFineract +
		summary.VarianceBreakdown.MissingInGL + summary.VarianceBreakdown.Overpayment
	summary.NetVariance = summary.VarianceBreakdown.NetVariance
	return summary, nil
}

func (s *Store) latestReconRunGLExclusions(ctx context.Context, batchID uuid.UUID) (map[string]int, int) {
	var countsJSON []byte
	err := s.pool.QueryRow(ctx, `
		SELECT counts FROM recon_runs
		WHERE batch_id = $1 AND run_type = 'recon' AND status = 'completed'
		ORDER BY started_at DESC
		LIMIT 1
	`, batchID).Scan(&countsJSON)
	if err != nil || len(countsJSON) == 0 {
		return nil, 0
	}
	var counts struct {
		GLExcludedByTrnCode map[string]int `json:"gl_excluded_by_trn_code"`
		GLExcludedRowCount  int            `json:"gl_excluded_row_count"`
	}
	if err := json.Unmarshal(countsJSON, &counts); err != nil {
		return nil, 0
	}
	return counts.GLExcludedByTrnCode, counts.GLExcludedRowCount
}

func (s *Store) AgingReport(ctx context.Context) ([]models.AgingBucket, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT issue_code,
			CASE
				WHEN age_days <= 7 THEN '0-7'
				WHEN age_days <= 30 THEN '8-30'
				ELSE '30+'
			END AS bucket,
			COUNT(*),
			COALESCE(SUM(amount), 0)
		FROM (
			SELECT ` + normalizedIssueCodeSQL + ` AS issue_code,
				amount,
				(CURRENT_DATE - ` + flagBreakDateSQL + `) AS age_days
			FROM recon_flags
			WHERE ` + unresolvedFlagStatusSQL + `
		) sub
		GROUP BY issue_code, bucket
		ORDER BY issue_code, bucket
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.AgingBucket
	for rows.Next() {
		var b models.AgingBucket
		if err := rows.Scan(&b.IssueCode, &b.Bucket, &b.Count, &b.Value); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) ListOpenFlags(ctx context.Context) ([]models.ReconFlag, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, batch_id, issue_code, fingerprint, severity, evidence_json, status, amount, gl_reference, fineract_reference, run_id, created_at, resolved_at
		FROM recon_flags WHERE ` + unresolvedFlagStatusSQL + ` ORDER BY created_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanFlags(rows)
}

func scanFlags(rows pgx.Rows) ([]models.ReconFlag, error) {
	var out []models.ReconFlag
	for rows.Next() {
		var f models.ReconFlag
		if err := rows.Scan(&f.ID, &f.BatchID, &f.IssueCode, &f.Fingerprint, &f.Severity, &f.EvidenceJSON, &f.Status, &f.Amount, &f.GLReference, &f.FineractReference, &f.RunID, &f.CreatedAt, &f.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) GetActionsForBatchExport(ctx context.Context, batchID uuid.UUID) (map[uuid.UUID][]models.ReconAction, error) {
	flags, err := s.ListFlags(ctx, batchID, "")
	if err != nil {
		return nil, err
	}
	result := make(map[uuid.UUID][]models.ReconAction)
	for _, f := range flags {
		actions, err := s.ListActions(ctx, f.ID)
		if err != nil {
			return nil, fmt.Errorf("actions for flag %s: %w", f.ID, err)
		}
		result[f.ID] = actions
	}
	return result, nil
}
