package exports

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/cbs"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type Generator struct {
	store      *repository.Store
	exportsDir string
}

func NewGenerator(store *repository.Store, exportsDir string) *Generator {
	return &Generator{store: store, exportsDir: exportsDir}
}

var exportHeaders = []string{
	"batch_id", "issue_code", "loan_id", "transaction_id", "amount", "bank_account",
	"possible_loan_id", "gl_reference", "fineract_reference", "ledger_reference",
	"in_ledger", "in_fineract", "in_gl", "suggested_cbs_procedure",
	"evidence_summary", "action_taken", "action_payload_summary",
	"approved_by", "approved_at", "fineract_response_status", "resolved_at", "status",
}

type Options struct {
	ExcludeUnassociated bool
	IncludeAllStatuses  bool
	ScopeKey            string
	ExportType          string
	RunID               *uuid.UUID
}

func (g *Generator) scopeKey(opts Options) string {
	if opts.ScopeKey != "" {
		return opts.ScopeKey
	}
	if opts.ExcludeUnassociated {
		return "loan_associated"
	}
	return "all"
}

func (g *Generator) exportType(opts Options) string {
	if opts.ExportType != "" {
		return opts.ExportType
	}
	if opts.ScopeKey == "final" {
		return "final"
	}
	if opts.ExcludeUnassociated {
		return "loan_associated"
	}
	return "all"
}

func (g *Generator) Generate(ctx context.Context, batchID uuid.UUID, opts Options) (*models.ReconExport, error) {
	scopeKey := g.scopeKey(opts)
	exportType := g.exportType(opts)

	flags, err := g.store.ListFlags(ctx, batchID, "")
	if err != nil {
		return nil, err
	}
	actionsByFlag, err := g.store.GetActionsForBatchExport(ctx, batchID)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(exportHeaders); err != nil {
		return nil, err
	}
	for _, flag := range flags {
		if opts.ExcludeUnassociated && flag.IssueCode == models.IssueUnassociatedGLAccount {
			continue
		}
		if !opts.IncludeAllStatuses && !models.IsActionableFlagStatus(flag.Status) {
			continue
		}
		row := g.flagToRow(batchID, flag, actionsByFlag[flag.ID])
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}

	contentHash := hashContent(buf.Bytes())
	if existing, err := g.store.FindExportByScopeHash(ctx, batchID, scopeKey, contentHash); err == nil {
		return existing, nil
	}

	if err := os.MkdirAll(g.exportsDir, 0o755); err != nil {
		return nil, err
	}

	filename := fmt.Sprintf("batch_%s_%s.csv", batchID.String(), time.Now().UTC().Format("20060102T150405"))
	path := filepath.Join(g.exportsDir, filename)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return nil, err
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	return g.store.CreateExportRecord(ctx, batchID, absPath, exportType, scopeKey, contentHash, opts.RunID)
}

var runChangesHeaders = []string{
	"change_type", "flag_id", "issue_code", "status", "loan_id", "transaction_id", "amount", "bank_account",
	"gl_reference", "fineract_reference", "evidence_summary",
}

func (g *Generator) GenerateRunChanges(ctx context.Context, batchID, runID uuid.UUID, runStartedAt time.Time, supersededIDs []uuid.UUID, inserted, updated int) (*models.ReconExport, error) {
	scopeKey := runID.String()
	runFlags, err := g.store.ListFlagsByRunID(ctx, batchID, runID)
	if err != nil {
		return nil, err
	}
	supersededFlags, err := g.store.GetFlagsByIDs(ctx, supersededIDs)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(runChangesHeaders); err != nil {
		return nil, err
	}

	writeChangeRow := func(changeType string, flag models.ReconFlag) error {
		fields := extractFlagExportFields(flag)
		amount := ""
		if flag.Amount != nil {
			amount = fmt.Sprintf("%.2f", *flag.Amount)
		}
		return w.Write([]string{
			changeType,
			flag.ID.String(),
			flag.IssueCode,
			string(flag.Status),
			fields.loanID,
			fields.transactionID,
			amount,
			fields.bankAccount,
			deref(flag.GLReference),
			deref(flag.FineractReference),
			summarizeEvidence(flag.EvidenceJSON),
		})
	}

	for _, flag := range runFlags {
		changeType := "updated"
		if flag.CreatedAt.After(runStartedAt.Add(-2 * time.Second)) {
			changeType = "inserted"
		}
		if err := writeChangeRow(changeType, flag); err != nil {
			return nil, err
		}
	}
	for _, flag := range supersededFlags {
		if err := writeChangeRow("superseded", flag); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}

	contentHash := hashContent(buf.Bytes())
	if existing, err := g.store.FindExportByScopeHash(ctx, batchID, scopeKey, contentHash); err == nil {
		return existing, nil
	}

	if err := os.MkdirAll(g.exportsDir, 0o755); err != nil {
		return nil, err
	}

	filename := fmt.Sprintf("batch_%s_run_%s_changes.csv", batchID.String(), runID.String())
	path := filepath.Join(g.exportsDir, filename)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return nil, err
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	runIDPtr := &runID
	return g.store.CreateExportRecord(ctx, batchID, absPath, "run_changes", scopeKey, contentHash, runIDPtr)
}

func (g *Generator) GenerateFinal(ctx context.Context, batchID uuid.UUID, runID *uuid.UUID) (*models.ReconExport, error) {
	batch, err := g.store.GetBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if batch.Status == models.BatchFinalized {
		if existing, err := g.store.GetLatestExportByScope(ctx, batchID, "final"); err == nil {
			return existing, nil
		}
	}
	return g.Generate(ctx, batchID, Options{
		ScopeKey:           "final",
		ExportType:         "final",
		RunID:              runID,
		IncludeAllStatuses: true,
	})
}

func hashContent(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (g *Generator) flagToRow(batchID uuid.UUID, flag models.ReconFlag, actions []models.ReconAction) []string {
	evidenceSummary := summarizeEvidence(flag.EvidenceJSON)
	actionTaken := "NONE"
	payloadSummary := ""
	approvedBy := ""
	approvedAt := ""
	fineractStatus := ""
	resolvedAt := ""
	status := string(flag.Status)

	if len(actions) > 0 {
		a := actions[0]
		actionTaken = a.ActionType
		payloadSummary = truncate(string(a.PayloadJSON), 200)
		if a.ApprovedBy != nil {
			approvedBy = *a.ApprovedBy
		}
		if a.ApprovedAt != nil {
			approvedAt = a.ApprovedAt.Format(time.RFC3339)
		}
		if len(a.FineractResponse) > 0 {
			fineractStatus = truncate(string(a.FineractResponse), 100)
		}
		if a.ExecutedAt != nil {
			actionTaken = a.ActionType + " (executed)"
		}
	}

	if flag.ResolvedAt != nil {
		resolvedAt = flag.ResolvedAt.Format(time.RFC3339)
	}

	glRef := deref(flag.GLReference)
	finRef := deref(flag.FineractReference)
	fields := extractFlagExportFields(flag)
	ledgerRef, inLedger, inFin, inGL := presenceFields(flag.EvidenceJSON)
	cbsProcedure := cbs.SuggestedProcedure(flag.IssueCode)
	amount := ""
	if flag.Amount != nil {
		amount = fmt.Sprintf("%.2f", *flag.Amount)
	}

	return []string{
		batchID.String(),
		flag.IssueCode,
		fields.loanID,
		fields.transactionID,
		amount,
		fields.bankAccount,
		fields.possibleLoanID,
		glRef,
		finRef,
		ledgerRef,
		inLedger,
		inFin,
		inGL,
		cbsProcedure,
		evidenceSummary,
		actionTaken,
		payloadSummary,
		approvedBy,
		approvedAt,
		fineractStatus,
		resolvedAt,
		status,
	}
}

func presenceFields(raw json.RawMessage) (ledgerRef, inLedger, inFin, inGL string) {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return "", "", "", ""
	}
	if ref, ok := ev["reference_id"].(string); ok {
		ledgerRef = ref
	}
	presence, _ := ev["presence"].(map[string]any)
	if presence == nil {
		return ledgerRef, "", "", ""
	}
	return ledgerRef, boolString(presence["ledger"]), boolString(presence["fineract"]), boolString(presence["gl"])
}

func boolString(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "true"
		}
		return "false"
	}
	return ""
}

type flagExportFields struct {
	loanID         string
	possibleLoanID string
	transactionID  string
	bankAccount    string
}

func extractFlagExportFields(flag models.ReconFlag) flagExportFields {
	fields := flagExportFields{}
	var ev map[string]any
	if err := json.Unmarshal(flag.EvidenceJSON, &ev); err != nil {
		ev = nil
	}

	if ev != nil {
		if v, ok := ev["loan_id"].(string); ok {
			fields.loanID = v
		}
		if v, ok := ev["possible_loan_id"].(string); ok {
			fields.possibleLoanID = v
		}
		if fields.loanID == "" {
			if v, ok := ev["loan_a"].(string); ok {
				fields.loanID = v
			}
		}
		if fields.loanID == "" {
			fields.loanID = joinCandidateLoans(ev["candidate_loans"])
		}
		if fields.loanID == "" && fields.possibleLoanID != "" {
			fields.loanID = fields.possibleLoanID
		}

		if v, ok := ev["transaction_id"].(string); ok && v != "" {
			fields.transactionID = v
		}
		if fields.transactionID == "" {
			fields.transactionID = joinStringIDs(ev["fineract_transaction_ids"])
		}
		if fields.transactionID == "" {
			fields.transactionID = joinStringIDs(ev["transaction_ids"])
		}

		if v, ok := ev["account_code"].(string); ok && v != "" {
			fields.bankAccount = v
		} else if v, ok := ev["gl_account_mapping"].(string); ok && v != "" {
			fields.bankAccount = v
		}
	}

	if fields.transactionID == "" {
		fields.transactionID = deref(flag.FineractReference)
	}

	return fields
}

func joinCandidateLoans(raw any) string {
	items, ok := raw.([]any)
	if !ok {
		return ""
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := m["loan_id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ";")
}

func joinStringIDs(raw any) string {
	switch ids := raw.(type) {
	case []any:
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			if s, ok := id.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return strings.Join(out, ";")
	case []string:
		return strings.Join(ids, ";")
	default:
		return ""
	}
}

func summarizeEvidence(raw json.RawMessage) string {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return truncate(string(raw), 200)
	}
	if reason, ok := ev["reason"].(string); ok {
		return truncate(reason, 200)
	}
	b, _ := json.Marshal(ev)
	return truncate(string(b), 200)
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
