package cbs

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/kifiya/recon/internal/models"
)

const (
	QueuePayment        = "PaymentCBSRPC"
	QueueReconciliation = "ReconciliationCBSRPC"

	ProcedureOldTransactionReconciliation = "old_transaction_reconciliation"
	ProcedureRevertTransfer               = "revert_transfer"
	ProcedureLoanRepayment                = "loanRepayment"
)

type MQEnvelope struct {
	Queue     string            `json:"queue"`
	Headers   map[string]string `json:"headers"`
	Body      json.RawMessage   `json:"body"`
	FlagID    string            `json:"flag_id,omitempty"`
	IssueCode string            `json:"issue_code,omitempty"`
	DryRun    bool              `json:"dry_run"`
}

type ReconciliationBody struct {
	LoanID   string  `json:"loanId"`
	FromDate *string `json:"fromDate,omitempty"`
	ToDate   *string `json:"toDate,omitempty"`
}

type PaymentPortion struct {
	FromAccountNumber string  `json:"fromAccountNumber"`
	ToAccountNumber   string  `json:"toAccountNumber,omitempty"`
	Amount            float64 `json:"amount"`
	ServiceType       string  `json:"serviceType"`
	OperationType     string  `json:"operationType"`
}

type RevertTransferBody struct {
	CustomerID     string         `json:"customerId"`
	LoanID         string         `json:"loanId"`
	OfficerID      string         `json:"officerId"`
	PaymentPortion PaymentPortion `json:"paymentPortion"`
	ServiceType    string         `json:"serviceType"`
	OperationType  string         `json:"operationType"`
}

type ActionPayload struct {
	Envelope MQEnvelope `json:"envelope"`
	DryRun   bool       `json:"dry_run"`
	Note     string     `json:"note,omitempty"`
}

func BuildPayloadForFlag(flag *models.ReconFlag) (json.RawMessage, string, error) {
	switch flag.IssueCode {
	case models.IssueMissingInFineract:
		return buildReconciliationPayload(flag)
	case models.IssueOverpayment, models.IssueMissingInGL:
		return buildRevertTransferPayload(flag)
	case models.IssueMissingInLedger, models.IssueOrphanInLedger, models.IssueOrphanInFineract, models.IssueOrphanInGL:
		return buildInvestigatePayload(flag)
	case models.IssueThreeWayAmountMismatch:
		return buildReconciliationPayload(flag)
	default:
		return nil, "", fmt.Errorf("no CBS payload for issue %s", flag.IssueCode)
	}
}

func buildReconciliationPayload(flag *models.ReconFlag) (json.RawMessage, string, error) {
	loanID, from, to := reconciliationDateRange(flag.EvidenceJSON)
	if loanID == "" {
		return nil, "", fmt.Errorf("loan_id required for CBS reconciliation")
	}
	body := ReconciliationBody{LoanID: loanID}
	if from != "" {
		body.FromDate = &from
	}
	if to != "" {
		body.ToDate = &to
	}
	bodyJSON, _ := json.Marshal(body)
	env := MQEnvelope{
		Queue: QueueReconciliation,
		Headers: map[string]string{
			"procedure": ProcedureOldTransactionReconciliation,
		},
		Body:      bodyJSON,
		IssueCode: flag.IssueCode,
		DryRun:    true,
	}
	payload := ActionPayload{
		Envelope: env,
		DryRun:   true,
		Note:     "CBS old_transaction_reconciliation per loan",
	}
	b, _ := json.Marshal(payload)
	return b, "cbs_mq_reconciliation", nil
}

func buildRevertTransferPayload(flag *models.ReconFlag) (json.RawMessage, string, error) {
	ev := evidenceMap(flag.EvidenceJSON)
	loanID, _ := ev["loan_id"].(string)
	account, _ := ev["account_code"].(string)
	if account == "" {
		account, _ = ev["gl_account_mapping"].(string)
	}
	amount := floatAmount(ev["overpaid_amount"])
	if amount == 0 {
		amount = floatAmount(ev["ledger_amount"])
	}
	if amount == 0 && flag.Amount != nil {
		amount = *flag.Amount
	}
	if loanID == "" || account == "" || amount <= 0 {
		return nil, "", fmt.Errorf("loan_id, account, and amount required for revert_transfer")
	}
	body := RevertTransferBody{
		CustomerID: account,
		LoanID:     loanID,
		OfficerID:  "recon",
		PaymentPortion: PaymentPortion{
			FromAccountNumber: account,
			Amount:            amount,
			ServiceType:       "LOAN_REPAYMENT",
			OperationType:     "REVERT",
		},
		ServiceType:   "LOAN_REPAYMENT",
		OperationType: "REVERT",
	}
	bodyJSON, _ := json.Marshal(body)
	env := MQEnvelope{
		Queue: QueuePayment,
		Headers: map[string]string{
			"procedure": ProcedureRevertTransfer,
		},
		Body:      bodyJSON,
		IssueCode: flag.IssueCode,
		DryRun:    true,
	}
	payload := ActionPayload{
		Envelope: env,
		DryRun:   true,
		Note:     "CBS revert_transfer for GL-side correction",
	}
	b, _ := json.Marshal(payload)
	return b, "cbs_mq_revert_transfer", nil
}

func buildInvestigatePayload(flag *models.ReconFlag) (json.RawMessage, string, error) {
	payload := map[string]any{
		"workflow": "investigate_missing_in_ledger",
		"dry_run":  true,
		"note":     "Fineract and GL agree but CBS ledger has no record — manual review before loanRepayment",
		"evidence": evidenceMap(flag.EvidenceJSON),
	}
	b, _ := json.Marshal(payload)
	return b, "investigate", nil
}

func reconciliationDateRange(raw json.RawMessage) (loanID, from, to string) {
	ev := evidenceMap(raw)
	loanID, _ = ev["loan_id"].(string)
	if d, ok := ev["event_date"].(string); ok && d != "" {
		from = d[:min(10, len(d))]
		to = from
	}
	return loanID, from, to
}

func evidenceMap(raw json.RawMessage) map[string]any {
	var ev map[string]any
	_ = json.Unmarshal(raw, &ev)
	return ev
}

func floatAmount(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

func EnvelopeFromActionPayload(raw json.RawMessage) (*MQEnvelope, error) {
	var ap ActionPayload
	if err := json.Unmarshal(raw, &ap); err != nil {
		return nil, err
	}
	if ap.Envelope.Queue == "" {
		return nil, fmt.Errorf("missing CBS envelope")
	}
	return &ap.Envelope, nil
}

func SuggestedProcedure(issueCode string) string {
	switch issueCode {
	case models.IssueMissingInFineract, models.IssueThreeWayAmountMismatch:
		return ProcedureOldTransactionReconciliation
	case models.IssueOverpayment, models.IssueMissingInGL:
		return ProcedureRevertTransfer
	case models.IssueMissingInLedger:
		return "investigate"
	default:
		return ""
	}
}

func FormatDate(t time.Time) string {
	return t.Format("2006-01-02")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
