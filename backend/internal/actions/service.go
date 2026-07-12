package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kifiya/recon/internal/fineract"
	"github.com/kifiya/recon/internal/cbs"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type Service struct {
	store  *repository.Store
	client *fineract.Client
}

func NewService(store *repository.Store, client *fineract.Client) *Service {
	return &Service{store: store, client: client}
}

type ProposeRequest struct {
	FlagID     uuid.UUID       `json:"flag_id"`
	DryRun     bool            `json:"dry_run"`
	ActionType string          `json:"action_type,omitempty"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	Retry      bool            `json:"retry,omitempty"`
}

func (s *Service) Propose(ctx context.Context, req ProposeRequest) (*models.ReconAction, error) {
	flag, err := s.store.GetFlag(ctx, req.FlagID)
	if err != nil {
		return nil, err
	}
	if !models.IsActionableFlagStatus(flag.Status) {
		return nil, fmt.Errorf("flag %s is not actionable (status %s)", flag.ID, flag.Status)
	}

	if len(req.Payload) == 0 && flag.IssueCode == models.IssueMissingInGL {
		return s.proposeReversalActions(ctx, req, flag)
	}

	return s.proposeSingleAction(ctx, req, flag, req.Payload, req.ActionType)
}

func (s *Service) proposeReversalActions(ctx context.Context, req ProposeRequest, flag *models.ReconFlag) (*models.ReconAction, error) {
	if flag.Status == models.FlagAwaitingGLPosting {
		return nil, fmt.Errorf("transaction still awaiting GL posting")
	}
	payloads, err := fineract.BuildReversalPayloads(flag.EvidenceJSON)
	if err != nil {
		return nil, err
	}
	_ = s.rejectStaleReversalActions(ctx, flag.ID)

	var first *models.ReconAction
	for _, p := range payloads {
		p.DryRun = req.DryRun
		payload, _ := json.Marshal(p)
		action, err := s.proposeSingleAction(ctx, req, flag, payload, "reverse_transaction")
		if err != nil {
			return first, err
		}
		if first == nil {
			first = action
		}
	}
	_ = s.rejectStaleReversalActions(ctx, flag.ID)
	return first, nil
}

func isStaleReversalPayload(payload json.RawMessage) bool {
	var ap fineract.ActionPayload
	if err := json.Unmarshal(payload, &ap); err != nil {
		return true
	}
	return ap.Command == "undo" || ap.TransactionID == ""
}

func (s *Service) rejectStaleReversalActions(ctx context.Context, flagID uuid.UUID) error {
	actions, err := s.store.ListActions(ctx, flagID)
	if err != nil {
		return err
	}

	hasValid := false
	for _, action := range actions {
		var ap fineract.ActionPayload
		_ = json.Unmarshal(action.PayloadJSON, &ap)
		if action.ActionType == "reverse_transaction" && ap.Command == "adjust" && ap.TransactionID != "" {
			hasValid = true
			break
		}
	}
	if !hasValid {
		return nil
	}

	for _, action := range actions {
		if action.ActionType != "reverse_transaction" {
			continue
		}
		if action.Status == models.ActionRejected || action.Status == models.ActionExecuted {
			continue
		}
		if !isStaleReversalPayload(action.PayloadJSON) {
			continue
		}
		action.Status = models.ActionRejected
		if err := s.store.UpdateAction(ctx, &action); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) proposeSingleAction(ctx context.Context, req ProposeRequest, flag *models.ReconFlag, payload json.RawMessage, actionType string) (*models.ReconAction, error) {
	if len(payload) == 0 {
		p, action, err := s.buildPayloadForFlag(flag)
		if err != nil {
			return nil, err
		}
		payload = p
		actionType = action
	}
	if actionType == "" {
		actionType = "unknown"
	}

	if usesFineractActionPayload(actionType) {
		var ap fineract.ActionPayload
		_ = json.Unmarshal(payload, &ap)
		ap.DryRun = req.DryRun
		payload, _ = json.Marshal(ap)
	}

	requiresApproval := fineract.RequiresApproval(flag.IssueCode) || req.DryRun
	status := models.ActionProposed
	if req.DryRun {
		status = models.ActionDryRun
	}

	idempotencyKey := ActionIdempotencyKey(flag.ID, actionType, payload)
	if !req.Retry {
		if existing, err := s.store.FindActionByIdempotencyKey(ctx, flag.ID, actionType, idempotencyKey); err == nil {
			if isActionable(existing.Status) {
				return existing, nil
			}
			if existing.Status == models.ActionFailed || existing.Status == models.ActionUnknown {
				existing.PayloadJSON = payload
				existing.Status = status
				existing.RequiresApproval = requiresApproval
				existing.FineractResponse = nil
				existing.ApprovedBy = nil
				existing.ApprovedAt = nil
				existing.ExecutedAt = nil
				if err := s.store.UpdateAction(ctx, existing); err != nil {
					return nil, err
				}
				return existing, nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	} else {
		idempotencyKey = idempotencyKey + ":retry:" + uuid.New().String()[:8]
	}

	action := &models.ReconAction{
		FlagID:           flag.ID,
		ActionType:       actionType,
		IdempotencyKey:   idempotencyKey,
		PayloadJSON:      payload,
		RequiresApproval: requiresApproval,
		Status:           status,
	}
	return s.store.CreateActionWithKey(ctx, action)
}

func isActionable(status models.ActionStatus) bool {
	switch status {
	case models.ActionDryRun, models.ActionProposed:
		return true
	default:
		return false
	}
}

func (s *Service) Approve(ctx context.Context, actionID uuid.UUID, approvedBy string, execute bool) (*models.ReconAction, error) {
	action, err := s.store.GetAction(ctx, actionID)
	if err != nil {
		return nil, fmt.Errorf("action not found")
	}
	if action.Status == models.ActionExecuted {
		return action, nil
	}

	if execute && s.client != nil {
		return s.executeAction(ctx, action, nil, approvedBy)
	}

	now := time.Now().UTC()
	action.ApprovedBy = &approvedBy
	action.ApprovedAt = &now
	action.Status = models.ActionApproved
	if err := s.store.UpdateAction(ctx, action); err != nil {
		return nil, err
	}
	return action, nil
}

func (s *Service) prepareForExecution(action *models.ReconAction) error {
	var ap fineract.ActionPayload
	if err := json.Unmarshal(action.PayloadJSON, &ap); err != nil {
		return err
	}
	ap.DryRun = false
	payload, err := json.Marshal(ap)
	if err != nil {
		return err
	}
	action.PayloadJSON = payload
	return nil
}

func (s *Service) executeAction(ctx context.Context, action *models.ReconAction, execRunID *uuid.UUID, approvedBy string) (*models.ReconAction, error) {
	oldStatus := action.Status
	if action.Status == models.ActionExecuted {
		return action, nil
	}

	claimed, err := s.store.ClaimActionForExecution(ctx, action.ID)
	if err != nil {
		return nil, err
	}
	if claimed.Status == models.ActionExecuted {
		return claimed, nil
	}
	if claimed.Status != models.ActionExecuting {
		return claimed, nil
	}
	action = claimed

	if approvedBy != "" {
		now := time.Now().UTC()
		action.ApprovedBy = &approvedBy
		action.ApprovedAt = &now
	}

	if err := s.prepareForExecution(action); err != nil {
		action.Status = models.ActionFailed
		_ = s.store.UpdateAction(ctx, action)
		return action, err
	}

	var attempt *models.ActionAttempt
	if execRunID != nil {
		attemptKey := AttemptIdempotencyKey(action.ID, action.PayloadJSON)
		attempt, err = s.store.CreateActionAttempt(ctx, &models.ActionAttempt{
			ActionID:       action.ID,
			ExecutionRunID: *execRunID,
			IdempotencyKey: attemptKey,
			Status:         models.AttemptRunning,
			RequestPayload: action.PayloadJSON,
		})
		if err != nil {
			action.Status = oldStatus
			_ = s.store.UpdateAction(ctx, action)
			return nil, err
		}
	}

	execErr := s.execute(ctx, action)
	now := time.Now().UTC()

	if execErr != nil {
		errMsg := execErr.Error()
		if isUncertainNetworkError(execErr) {
			action.Status = models.ActionUnknown
		} else {
			action.Status = models.ActionFailed
		}
		resp, _ := json.Marshal(map[string]string{"error": errMsg})
		action.FineractResponse = resp
		if attempt != nil {
			status := models.AttemptFailed
			if action.Status == models.ActionUnknown {
				status = models.AttemptUnknown
			}
			_ = s.store.CompleteActionAttempt(ctx, attempt.ID, status, action.FineractResponse, &errMsg)
		}
	} else {
		action.Status = models.ActionExecuted
		action.ExecutedAt = &now
		if shouldResolveFlagAfterExecute(action.FineractResponse) {
			_ = s.store.UpdateFlagStatus(ctx, action.FlagID, models.FlagResolved)
		}
		if attempt != nil {
			_ = s.store.CompleteActionAttempt(ctx, attempt.ID, models.AttemptExecuted, action.FineractResponse, nil)
		}
	}

	if err := s.store.UpdateAction(ctx, action); err != nil {
		return nil, err
	}
	return action, nil
}

func isUncertainNetworkError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary())
}

func (s *Service) execute(ctx context.Context, action *models.ReconAction) error {
	if action.ActionType == "forward_gl_revert" {
		action.FineractResponse = json.RawMessage(`{"status":"forwarded_for_gl_revert","note":"no Fineract posting"}`)
		return nil
	}
	if action.ActionType == "cbs_mq_reconciliation" || action.ActionType == "cbs_mq_revert_transfer" {
		action.FineractResponse = json.RawMessage(`{"status":"forwarded_for_cbs_mq","note":"export via batch MQ JSON; no live publish"}`)
		return nil
	}
	if action.ActionType == "investigate" {
		action.FineractResponse = json.RawMessage(`{"status":"investigate","note":"manual review required"}`)
		return nil
	}

	var ap fineract.ActionPayload
	if err := json.Unmarshal(action.PayloadJSON, &ap); err != nil {
		return err
	}
	if ap.DryRun {
		return fmt.Errorf("cannot execute dry-run action")
	}

	if s.client != nil {
		var pctx *fineract.PreflightContext
		if flag, err := s.store.GetFlag(ctx, action.FlagID); err == nil {
			pctx = preflightContextFromEvidence(flag.EvidenceJSON)
			if pctx != nil {
				if glMax, err := s.store.GetGLMaxDate(ctx, flag.BatchID); err == nil && !glMax.IsZero() {
					pctx.GLMaxDate = glMax
				}
			}
		}
		preflight, err := fineract.Preflight(ctx, s.client, ap, pctx)
		if err != nil {
			return err
		}
		if !preflight.Proceed {
			action.FineractResponse = preflight.ResponseJSON()
			return nil
		}
		if preflight.PostAmount != nil {
			if err := fineract.ApplyRepaymentAmount(&ap, *preflight.PostAmount); err != nil {
				return err
			}
			payload, err := json.Marshal(ap)
			if err != nil {
				return err
			}
			action.PayloadJSON = payload
		}
	}

	var resp json.RawMessage
	var status int
	var err error

	switch ap.Command {
	case "adjust", "undo":
		if ap.TransactionID == "" {
			return fmt.Errorf("missing transaction_id for loan reversal")
		}
		resp, status, err = s.client.AdjustTransaction(ctx, ap.LoanID, ap.TransactionID, ap.Body)
	default:
		resp, status, err = s.client.PostLoanTransaction(ctx, ap.LoanID, ap.Command, ap.Body)
	}
	if err != nil {
		return err
	}
	action.FineractResponse = resp
	if status >= 400 {
		return fmt.Errorf("fineract returned %d: %s", status, string(resp))
	}
	return nil
}

func (s *Service) buildPayloadForFlag(flag *models.ReconFlag) (json.RawMessage, string, error) {
	switch flag.IssueCode {
	case models.IssueMissingInLedger, models.IssueOrphanInLedger, models.IssueOrphanInFineract, models.IssueOrphanInGL, models.IssueThreeWayAmountMismatch:
		if payload, action, err := cbs.BuildPayloadForFlag(flag); err == nil {
			return payload, action, nil
		}
		return nil, "", fmt.Errorf("no default action for issue %s", flag.IssueCode)
	case models.IssueMissingInGL:
		if flag.Status == models.FlagAwaitingGLPosting {
			return nil, "", fmt.Errorf("transaction still awaiting GL posting")
		}
		payloads, err := fineract.BuildReversalPayloads(flag.EvidenceJSON)
		if err != nil {
			return nil, "", err
		}
		payloads[0].DryRun = true
		b, _ := json.Marshal(payloads[0])
		return b, "reverse_transaction", nil
	case models.IssueMissingInFineract:
		if hasThreeWayEvidence(flag.EvidenceJSON) {
			if payload, action, err := cbs.BuildPayloadForFlag(flag); err == nil {
				return payload, action, nil
			}
		}
		payload, err := fineract.BuildRecordTransactionPayload(flag.EvidenceJSON, flag.Amount)
		if err == nil {
			b, _ := json.Marshal(payload)
			return b, "record_transaction", nil
		}
		return buildManualReviewPayload(flag, "missing_in_fineract_unassigned", err.Error())
	case models.IssueUnassociatedGLAccount:
		return buildManualReviewPayload(flag, "unassociated_gl_account", "GL account not mapped to a loan")
	case models.IssueDayDrift:
		payload, err := fineract.BuildDayDriftAdjustPayload(flag.EvidenceJSON, flag.Amount, flag.FineractReference)
		if err != nil {
			return nil, "", err
		}
		b, _ := json.Marshal(payload)
		return b, "adjust_date", nil
	case models.IssueOverpayment:
		if hasThreeWayEvidence(flag.EvidenceJSON) {
			if payload, action, err := cbs.BuildPayloadForFlag(flag); err == nil {
				return payload, action, nil
			}
		}
		var ev map[string]any
		_ = json.Unmarshal(flag.EvidenceJSON, &ev)
		p := map[string]any{
			"workflow":                   "forward_gl_revert",
			"loan_id":                      ev["loan_id"],
			"transaction_id":               ev["transaction_id"],
			"overpaid_amount":              ev["overpaid_amount"],
			"total_payable":                ev["total_payable"],
			"total_paid":                   ev["total_paid"],
			"linked_missing_in_fineract":   ev["linked_missing_in_fineract"],
			"missing_in_fineract_amount":   ev["missing_in_fineract_amount"],
			"dry_run":                      true,
			"note":                         "Forward for GL revert — no Fineract posting",
		}
		b, _ := json.Marshal(p)
		return b, "forward_gl_revert", nil
	case models.IssueDuplicateActiveLoan, models.IssueErroneousReopen:
		var ev map[string]any
		_ = json.Unmarshal(flag.EvidenceJSON, &ev)
		loanID, _ := ev["loan_id"].(string)
		if loanID == "" {
			if loans, ok := ev["loans"].([]any); ok && len(loans) > 0 {
				if lm, ok := loans[0].(map[string]any); ok {
					loanID, _ = lm["loan_id"].(string)
				}
			}
		}
		p := fineract.ActionPayload{
			LoanID:  loanID,
			Command: "close",
			Body:    map[string]string{"note": "Status correction from reconciliation"},
			DryRun:  true,
		}
		b, _ := json.Marshal(p)
		return b, "close_loan", nil
	default:
		return nil, "", fmt.Errorf("no default action for issue %s", flag.IssueCode)
	}
}

func hasThreeWayEvidence(raw json.RawMessage) bool {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return false
	}
	_, ok := ev["presence"]
	return ok
}

func usesFineractActionPayload(actionType string) bool {
	switch actionType {
	case "investigate", "forward_gl_revert", "cbs_mq_reconciliation", "cbs_mq_revert_transfer":
		return false
	default:
		return true
	}
}

func buildManualReviewPayload(flag *models.ReconFlag, workflow, reason string) (json.RawMessage, string, error) {
	var ev map[string]any
	_ = json.Unmarshal(flag.EvidenceJSON, &ev)
	p := map[string]any{
		"workflow": workflow,
		"dry_run":  true,
		"reason":   reason,
		"note":     "Manual review required before automated remediation",
		"evidence": ev,
	}
	b, _ := json.Marshal(p)
	return b, "investigate", nil
}

func (s *Service) Reject(ctx context.Context, actionID uuid.UUID) error {
	action, err := s.store.GetAction(ctx, actionID)
	if err != nil {
		return fmt.Errorf("action not found")
	}
	action.Status = models.ActionRejected
	return s.store.UpdateAction(ctx, action)
}

type DryRunReviewItem struct {
	Flag    models.ReconFlag     `json:"flag"`
	Actions []models.ReconAction `json:"actions"`
}

type DryRunReview struct {
	BatchID uuid.UUID          `json:"batch_id"`
	Items   []DryRunReviewItem `json:"items"`
	Total   int                `json:"total"`
}

type ActionExecuteResult struct {
	ActionID    uuid.UUID           `json:"action_id"`
	FlagID      uuid.UUID           `json:"flag_id"`
	LoanID      string              `json:"loan_id,omitempty"`
	ActionType  string              `json:"action_type,omitempty"`
	PayloadJSON json.RawMessage     `json:"payload_json,omitempty"`
	OldStatus   models.ActionStatus `json:"old_status"`
	NewStatus   models.ActionStatus `json:"new_status"`
	Error       string              `json:"error,omitempty"`
}

type BatchExecuteResult struct {
	RunID    uuid.UUID             `json:"run_id"`
	Executed int                   `json:"executed"`
	Failed   int                   `json:"failed"`
	Skipped  int                   `json:"skipped"`
	Unknown  int                   `json:"unknown"`
	Results  []ActionExecuteResult `json:"results"`
}

type BatchExecuteOptions struct {
	ApprovedBy  string
	FailFast    bool
	IssueCodes  []string
	LoanIDs     []string
	FlagIDs     []uuid.UUID
	ActionIDs   []uuid.UUID
}

type BatchApproveOptions struct {
	ApprovedBy  string
	IssueCodes  []string
	LoanIDs     []string
	FlagIDs     []uuid.UUID
	ActionIDs   []uuid.UUID
}

type BatchApproveResult struct {
	Approved int `json:"approved"`
}

func loanIDFromEvidence(raw json.RawMessage) string {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return ""
	}
	if v, ok := ev["loan_id"].(string); ok && v != "" {
		return v
	}
	if v, ok := ev["possible_loan_id"].(string); ok && v != "" {
		return v
	}
	if v, ok := ev["loan_a"].(string); ok && v != "" {
		return v
	}
	return ""
}

func preflightContextFromEvidence(raw json.RawMessage) *fineract.PreflightContext {
	if len(raw) == 0 {
		return nil
	}
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil
	}
	account, _ := ev["account_code"].(string)
	postingDate, _ := ev["posting_date"].(string)
	if postingDate == "" {
		postingDate, _ = ev["transaction_date"].(string)
	}
	glTotal := fineract.GLTotalFromEvidence(raw, 0)
	if account == "" && postingDate == "" && glTotal <= 0 {
		return nil
	}
	return &fineract.PreflightContext{
		AccountCode: account,
		PostingDate: postingDate,
		GLTotal:     glTotal,
	}
}

func actionMatchesScope(flag models.ReconFlag, action models.ReconAction, opts BatchExecuteOptions) bool {
	return actionMatchesApproveScope(flag, action, BatchApproveOptions{
		IssueCodes: opts.IssueCodes,
		LoanIDs:    opts.LoanIDs,
		FlagIDs:    opts.FlagIDs,
		ActionIDs:  opts.ActionIDs,
	})
}

func actionMatchesApproveScope(flag models.ReconFlag, action models.ReconAction, opts BatchApproveOptions) bool {
	hasScope := len(opts.IssueCodes) > 0 || len(opts.LoanIDs) > 0 || len(opts.FlagIDs) > 0 || len(opts.ActionIDs) > 0
	if !hasScope {
		return true
	}
	if len(opts.ActionIDs) > 0 {
		for _, id := range opts.ActionIDs {
			if action.ID == id {
				return true
			}
		}
	}
	if len(opts.FlagIDs) > 0 {
		for _, id := range opts.FlagIDs {
			if flag.ID == id {
				return true
			}
		}
	}
	if len(opts.IssueCodes) > 0 {
		for _, code := range opts.IssueCodes {
			if flag.IssueCode == code {
				return true
			}
		}
	}
	if len(opts.LoanIDs) > 0 {
		loanID := loanIDFromEvidence(flag.EvidenceJSON)
		for _, id := range opts.LoanIDs {
			if loanID == id {
				return true
			}
		}
	}
	return false
}

func (s *Service) ApproveBatchActions(ctx context.Context, batchID uuid.UUID, opts BatchApproveOptions) (*BatchApproveResult, error) {
	actions, err := s.store.ListActionableDryRunActions(ctx, batchID)
	if err != nil {
		return nil, err
	}
	approvedBy := opts.ApprovedBy
	if approvedBy == "" {
		approvedBy = "operator"
	}
	now := time.Now().UTC()

	result := &BatchApproveResult{}
	for _, action := range actions {
		flag, err := s.store.GetFlag(ctx, action.FlagID)
		if err != nil {
			continue
		}
		if !actionMatchesApproveScope(*flag, action, opts) {
			continue
		}
		action.ApprovedBy = &approvedBy
		action.ApprovedAt = &now
		action.Status = models.ActionApproved
		if err := s.store.UpdateAction(ctx, &action); err != nil {
			return result, err
		}
		result.Approved++
	}
	return result, nil
}

func (s *Service) RunBatchDryRun(ctx context.Context, batchID uuid.UUID) (*DryRunReview, error) {
	run, err := s.store.CreateRun(ctx, batchID, models.RunTypeDryRun)
	if err != nil {
		return nil, err
	}

	flags, err := s.store.ListFlags(ctx, batchID, "")
	if err != nil {
		return nil, err
	}

	created := 0
	for _, flag := range flags {
		if flag.Status != models.FlagOpen {
			continue
		}
		if _, _, err := s.buildPayloadForFlag(&flag); err != nil {
			continue
		}
		action, err := s.Propose(ctx, ProposeRequest{FlagID: flag.ID, DryRun: true})
		if err != nil {
			_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
			return nil, err
		}
		if action.RunID == nil {
			action.RunID = &run.ID
			_ = s.store.UpdateAction(ctx, action)
		}
		created++
	}

	counts, _ := json.Marshal(map[string]int{"actions_created_or_reused": created})
	_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusCompleted, counts, nil)

	return s.GetBatchDryRunReview(ctx, batchID)
}

func (s *Service) GetBatchDryRunReview(ctx context.Context, batchID uuid.UUID) (*DryRunReview, error) {
	items, err := s.store.ListDryRunReviewItems(ctx, batchID)
	if err != nil {
		return nil, err
	}

	review := &DryRunReview{BatchID: batchID}
	for _, item := range items {
		review.Items = append(review.Items, DryRunReviewItem{Flag: item.Flag, Actions: item.Actions})
	}
	review.Total = len(review.Items)
	return review, nil
}

func enrichExecuteResult(item *ActionExecuteResult, action models.ReconAction, flag models.ReconFlag) {
	item.LoanID = loanIDFromEvidence(flag.EvidenceJSON)
	item.ActionType = action.ActionType
	item.PayloadJSON = action.PayloadJSON
}

func (s *Service) ExecuteBatchDryRun(ctx context.Context, batchID uuid.UUID, opts BatchExecuteOptions) (*BatchExecuteResult, error) {
	run, err := s.store.CreateRun(ctx, batchID, models.RunTypeExecute)
	if err != nil {
		return nil, err
	}

	actions, err := s.store.ListApprovedActions(ctx, batchID)
	if err != nil {
		return nil, err
	}

	result := &BatchExecuteResult{RunID: run.ID}
	approvedBy := opts.ApprovedBy
	if approvedBy == "" {
		approvedBy = "operator"
	}

	hasScope := len(opts.IssueCodes) > 0 || len(opts.LoanIDs) > 0 || len(opts.FlagIDs) > 0 || len(opts.ActionIDs) > 0

	for _, action := range actions {
		flag, err := s.store.GetFlag(ctx, action.FlagID)
		if err != nil {
			continue
		}
		if hasScope && !actionMatchesScope(*flag, action, opts) {
			continue
		}

		oldStatus := action.Status
		item := ActionExecuteResult{ActionID: action.ID, FlagID: action.FlagID, OldStatus: oldStatus}
		enrichExecuteResult(&item, action, *flag)

		if action.Status == models.ActionExecuted {
			item.NewStatus = models.ActionExecuted
			result.Skipped++
			result.Results = append(result.Results, item)
			continue
		}
		if action.Status != models.ActionApproved && action.Status != models.ActionFailed && action.Status != models.ActionUnknown {
			item.NewStatus = action.Status
			result.Skipped++
			result.Results = append(result.Results, item)
			continue
		}

		updated, err := s.executeAction(ctx, &action, &run.ID, approvedBy)
		if err != nil {
			item.NewStatus = oldStatus
			item.Error = err.Error()
			result.Failed++
			result.Results = append(result.Results, item)
			if opts.FailFast {
				break
			}
			continue
		}

		item.NewStatus = updated.Status
		if updated.Status == models.ActionExecuted {
			result.Executed++
		} else if updated.Status == models.ActionUnknown {
			result.Unknown++
			result.Failed++
			if updated.FineractResponse != nil {
				item.Error = extractActionError(updated.FineractResponse)
			}
			if opts.FailFast {
				result.Results = append(result.Results, item)
				break
			}
		} else if updated.Status == models.ActionFailed {
			result.Failed++
			if updated.FineractResponse != nil {
				item.Error = extractActionError(updated.FineractResponse)
			}
			if opts.FailFast {
				result.Results = append(result.Results, item)
				break
			}
		} else {
			result.Skipped++
		}
		result.Results = append(result.Results, item)
	}

	runStatus := models.RunStatusCompleted
	if result.Failed > 0 && result.Executed > 0 {
		runStatus = models.RunStatusPartial
	} else if result.Failed > 0 && result.Executed == 0 {
		runStatus = models.RunStatusFailed
	}
	counts, _ := json.Marshal(result)
	_ = s.store.CompleteRun(ctx, run.ID, runStatus, counts, nil)

	return result, nil
}

func shouldResolveFlagAfterExecute(resp json.RawMessage) bool {
	if len(resp) == 0 {
		return true
	}
	var body map[string]any
	if err := json.Unmarshal(resp, &body); err != nil {
		return true
	}
	if body["status"] != "skipped_preflight" {
		return true
	}
	reason, _ := body["skip_reason"].(string)
	return reason == "account_totals_reconcile"
}

func strPtr(s string) *string { return &s }

func extractActionError(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var resp map[string]any
	if err := json.Unmarshal(raw, &resp); err != nil {
		return string(raw)
	}
	if msg, ok := resp["error"].(string); ok && msg != "" {
		return msg
	}
	if msg, ok := resp["defaultUserMessage"].(string); ok && msg != "" {
		return msg
	}
	if msg, ok := resp["developerMessage"].(string); ok && msg != "" {
		return msg
	}
	if errs, ok := resp["errors"].([]any); ok && len(errs) > 0 {
		if first, ok := errs[0].(map[string]any); ok {
			if msg, ok := first["defaultUserMessage"].(string); ok && msg != "" {
				return msg
			}
			if msg, ok := first["developerMessage"].(string); ok && msg != "" {
				return msg
			}
		}
	}
	return string(raw)
}
