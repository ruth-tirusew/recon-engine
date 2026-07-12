package fineract

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const preflightDateToleranceDays = 1

// PreflightContext carries batch-side totals used to compare GL vs live Fineract.
type PreflightContext struct {
	AccountCode string
	PostingDate string
	GLTotal     float64
	// GLMaxDate is the latest GL posting date in the batch export. When set,
	// live Fineract transactions dated after this ceiling are excluded from the
	// live sum so that repayments posted in Fineract after the GL export was
	// cut do not falsely inflate the live total.
	GLMaxDate time.Time
}

// PreflightResult describes whether a Fineract write should proceed after a live fetch.
type PreflightResult struct {
	Proceed                 bool     `json:"proceed"`
	SkipReason              string   `json:"skip_reason,omitempty"`
	Message                 string   `json:"message,omitempty"`
	ExistingTransactionID   string   `json:"existing_transaction_id,omitempty"`
	FetchedTransactionCount int      `json:"fetched_transaction_count"`
	GLTotal                 float64  `json:"gl_total,omitempty"`
	FineractTotal           float64  `json:"fineract_total,omitempty"`
	AmountDifference        float64  `json:"amount_difference,omitempty"`
	PostAmount              *float64 `json:"post_amount,omitempty"`
}

// LoanTransaction is a normalized view of a Fineract loan transaction row.
type LoanTransaction struct {
	ID       int64
	Amount   float64
	Date     time.Time
	Reversed bool
	TypeCode string
	Note     string
	// IsRepaymentType is sourced from the type.repayment boolean in the
	// Fineract response. When non-nil it takes priority over TypeCode so that
	// IFB-specific transaction types (profit collection, service charge, etc.)
	// that don't match standard code strings are classified correctly.
	IsRepaymentType *bool
}

// GLTotalFromEvidence reads the GL account/date total from flag evidence, falling back
// to the proposed repayment amount when batch totals are not present.
func GLTotalFromEvidence(evidence json.RawMessage, fallback float64) float64 {
	if len(evidence) == 0 {
		return fallback
	}
	var ev map[string]any
	if err := json.Unmarshal(evidence, &ev); err != nil {
		return fallback
	}
	for _, key := range []string{"daily_gl_total", "gl_total"} {
		if v, ok := numericAmount(ev[key]); ok && v > amountEpsilon {
			return v
		}
	}
	if v, ok := numericAmount(ev["amount"]); ok && v > amountEpsilon {
		return v
	}
	return fallback
}

// Preflight fetches live loan transactions from Fineract and verifies the proposed action
// is still needed before posting.
func Preflight(ctx context.Context, c *Client, ap ActionPayload, pctx *PreflightContext) (PreflightResult, error) {
	if c == nil {
		return PreflightResult{}, fmt.Errorf("fineract client not configured")
	}
	if ap.LoanID == "" {
		return PreflightResult{}, fmt.Errorf("missing loan_id for preflight")
	}

	raw, err := c.GetLoanTransactions(ctx, ap.LoanID)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("fetch loan transactions: %w", err)
	}
	txns, err := ParseLoanTransactions(raw)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("parse loan transactions: %w", err)
	}

	base := PreflightResult{FetchedTransactionCount: len(txns)}

	switch ap.Command {
	case "adjust", "undo":
		return preflightReverse(base, ap, txns)
	case "repayment":
		return preflightRepayment(base, ap, txns, pctx)
	default:
		base.Proceed = true
		return base, nil
	}
}

func preflightReverse(base PreflightResult, ap ActionPayload, txns []LoanTransaction) (PreflightResult, error) {
	if ap.TransactionID == "" {
		return PreflightResult{}, fmt.Errorf("missing transaction_id for reversal preflight")
	}
	targetID, err := strconv.ParseInt(strings.TrimSpace(ap.TransactionID), 10, 64)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("invalid transaction_id %q: %w", ap.TransactionID, err)
	}

	var target *LoanTransaction
	for i := range txns {
		if txns[i].ID == targetID {
			target = &txns[i]
			break
		}
	}
	if target == nil {
		return PreflightResult{}, fmt.Errorf("fineract transaction %s not found on loan %s (fetched %d txns)",
			ap.TransactionID, ap.LoanID, len(txns))
	}
	if target.Reversed {
		base.Proceed = false
		base.SkipReason = "already_reversed"
		base.ExistingTransactionID = ap.TransactionID
		base.Message = fmt.Sprintf("transaction %s is already reversed in Fineract", ap.TransactionID)
		return base, nil
	}
	base.Proceed = true
	return base, nil
}

func preflightRepayment(base PreflightResult, ap ActionPayload, txns []LoanTransaction, pctx *PreflightContext) (PreflightResult, error) {
	body, ok := ap.Body.(map[string]string)
	if !ok {
		// tolerate map[string]any from older payloads
		if m, ok := ap.Body.(map[string]any); ok {
			body = stringifyBody(m)
		} else {
			return PreflightResult{}, fmt.Errorf("unexpected repayment body type %T", ap.Body)
		}
	}

	amountStr := body["transactionAmount"]
	if amountStr == "" {
		return PreflightResult{}, fmt.Errorf("missing transactionAmount in repayment body")
	}
	amount, err := strconv.ParseFloat(amountStr, 64)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("invalid transactionAmount %q: %w", amountStr, err)
	}

	txDateStr := body["transactionDate"]
	if txDateStr == "" {
		return PreflightResult{}, fmt.Errorf("missing transactionDate in repayment body")
	}
	txDate, err := time.Parse("2006-01-02", txDateStr)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("invalid transactionDate %q: %w", txDateStr, err)
	}

	glTotal := amount
	var glMaxDate time.Time
	if pctx != nil {
		if pctx.GLTotal > amountEpsilon {
			glTotal = pctx.GLTotal
		}
		glMaxDate = pctx.GLMaxDate
	}

	liveTotal := sumLiveRepaymentsOnDate(txns, txDate, glMaxDate)
	diff := glTotal - liveTotal
	base.GLTotal = glTotal
	base.FineractTotal = liveTotal
	base.AmountDifference = diff

	if existingID := findMatchingRepaymentID(txns, amount, txDate); existingID != "" {
		base.ExistingTransactionID = existingID
	}

	account := ""
	if pctx != nil {
		account = pctx.AccountCode
	}

	if amountsClose(glTotal, liveTotal) {
		base.Proceed = false
		base.SkipReason = "account_totals_reconcile"
		if account != "" {
			base.Message = fmt.Sprintf(
				"GL and Fineract totals reconcile for account %s on %s (GL %.2f, Fineract %.2f)",
				account, txDate.Format("2006-01-02"), glTotal, liveTotal,
			)
		} else {
			base.Message = fmt.Sprintf(
				"GL and Fineract totals reconcile on %s (GL %.2f, Fineract %.2f)",
				txDate.Format("2006-01-02"), glTotal, liveTotal,
			)
		}
		if base.ExistingTransactionID != "" {
			base.Message += fmt.Sprintf("; matching txn %s", base.ExistingTransactionID)
		}
		return base, nil
	}

	if diff > amountEpsilon {
		postAmount := diff
		base.Proceed = true
		base.PostAmount = &postAmount
		if base.ExistingTransactionID != "" {
			base.Message = fmt.Sprintf(
				"GL exceeds live Fineract by %.2f on %s (GL %.2f, Fineract %.2f); posting remainder after txn %s",
				diff, txDate.Format("2006-01-02"), glTotal, liveTotal, base.ExistingTransactionID,
			)
		} else {
			base.Message = fmt.Sprintf(
				"GL exceeds live Fineract by %.2f on %s (GL %.2f, Fineract %.2f); posting remainder",
				diff, txDate.Format("2006-01-02"), glTotal, liveTotal,
			)
		}
		return base, nil
	}

	base.Proceed = false
	base.SkipReason = "fineract_exceeds_gl"
	if account != "" {
		base.Message = fmt.Sprintf(
			"live Fineract total exceeds GL for account %s on %s (GL %.2f, Fineract %.2f)",
			account, txDate.Format("2006-01-02"), glTotal, liveTotal,
		)
	} else {
		base.Message = fmt.Sprintf(
			"live Fineract total exceeds GL on %s (GL %.2f, Fineract %.2f)",
			txDate.Format("2006-01-02"), glTotal, liveTotal,
		)
	}
	return base, nil
}

func findMatchingRepaymentID(txns []LoanTransaction, amount float64, txDate time.Time) string {
	for _, txn := range txns {
		if txn.Reversed || !isRepaymentTxn(txn) {
			continue
		}
		if amountsClose(txn.Amount, amount) && datesWithinTolerance(txn.Date, txDate, preflightDateToleranceDays) {
			return strconv.FormatInt(txn.ID, 10)
		}
	}
	return ""
}

func sumLiveRepaymentsOnDate(txns []LoanTransaction, date time.Time, glMaxDate time.Time) float64 {
	var sum float64
	for _, txn := range txns {
		if txn.Reversed || !isRepaymentTxn(txn) {
			continue
		}
		if txn.Date.Year() != date.Year() || txn.Date.Month() != date.Month() || txn.Date.Day() != date.Day() {
			continue
		}
		// Exclude repayments posted in Fineract after the GL export ceiling.
		if !glMaxDate.IsZero() && txn.Date.After(glMaxDate) {
			continue
		}
		sum += txn.Amount
	}
	return sum
}

func isRepaymentTxn(txn LoanTransaction) bool {
	// Use explicit boolean from Fineract's type object when present.
	if txn.IsRepaymentType != nil {
		return *txn.IsRepaymentType
	}
	// Fall back to code string matching.
	if txn.TypeCode != "" {
		code := strings.ToLower(txn.TypeCode)
		return strings.Contains(code, "repayment") || strings.Contains(code, "repay")
	}
	// No type information available: conservative default — do not assume a
	// transaction is a repayment when Fineract hasn't told us what it is.
	// This prevents disbursements, charge postings, and IFB-specific
	// component transactions from inflating the live repayment sum.
	return false
}

func stringifyBody(m map[string]any) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// ParseLoanTransactions accepts Fineract responses with either pageItems or a top-level array.
func ParseLoanTransactions(raw json.RawMessage) ([]LoanTransaction, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var wrapper struct {
		PageItems []json.RawMessage `json:"pageItems"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.PageItems) > 0 {
		return parseLoanTransactionRows(wrapper.PageItems)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err == nil && len(rows) > 0 {
		return parseLoanTransactionRows(rows)
	}
	// Single-object wrapper with nested transactions array.
	var nested struct {
		Transactions []json.RawMessage `json:"transactions"`
	}
	if err := json.Unmarshal(raw, &nested); err == nil && len(nested.Transactions) > 0 {
		return parseLoanTransactionRows(nested.Transactions)
	}
	return nil, nil
}

func parseLoanTransactionRows(rows []json.RawMessage) ([]LoanTransaction, error) {
	out := make([]LoanTransaction, 0, len(rows))
	for _, row := range rows {
		txn, err := parseLoanTransactionRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, txn)
	}
	return out, nil
}

func parseLoanTransactionRow(raw json.RawMessage) (LoanTransaction, error) {
	var row map[string]any
	if err := json.Unmarshal(raw, &row); err != nil {
		return LoanTransaction{}, err
	}

	txn := LoanTransaction{
		// Fineract flags reversals via either "reversed" or "manuallyReversed"
		// (older/IFB builds populate manuallyReversed while leaving reversed
		// null). Treat both as reversed so reversed repayments are excluded
		// from live totals.
		Reversed: boolField(row, "reversed") || boolField(row, "manuallyReversed"),
		Note:     stringField(row, "note"),
	}

	if id, ok := numericAsInt64(row["id"]); ok {
		txn.ID = id
	}

	if amt, ok := numericAmount(row["amount"]); ok {
		txn.Amount = amt
	} else {
		txn.Amount = portionSum(row)
	}

	if d, ok := parseFineractDate(row["date"]); ok {
		txn.Date = d
	} else if d, ok := parseFineractDate(row["transactionDate"]); ok {
		txn.Date = d
	}

	for _, typeKey := range []string{"type", "transactionType"} {
		if tt, ok := row[typeKey].(map[string]any); ok {
			if txn.TypeCode == "" {
				txn.TypeCode = stringField(tt, "code")
			}
			// Prefer the explicit boolean flag when Fineract provides it.
			// This correctly classifies IFB-specific types (profit collection,
			// service charge, etc.) that don't match standard code strings.
			if v, ok := tt["repayment"].(bool); ok && txn.IsRepaymentType == nil {
				b := v
				txn.IsRepaymentType = &b
			}
		}
	}

	return txn, nil
}

func portionSum(row map[string]any) float64 {
	sum := 0.0
	for _, key := range []string{"principalPortion", "interestPortion", "feePortion", "penaltyPortion"} {
		if v, ok := numericAmount(row[key]); ok {
			sum += v
		}
	}
	return sum
}

func parseFineractDate(v any) (time.Time, bool) {
	switch d := v.(type) {
	case string:
		d = strings.TrimSpace(d)
		for _, layout := range []string{"2006-01-02", "02 January 2006", "January 2, 2006"} {
			if t, err := time.Parse(layout, d); err == nil {
				return t, true
			}
		}
	case []any:
		if len(d) >= 3 {
			y, okY := numericAsInt64(d[0])
			m, okM := numericAsInt64(d[1])
			day, okD := numericAsInt64(d[2])
			if okY && okM && okD {
				return time.Date(int(y), time.Month(m), int(day), 0, 0, 0, 0, time.UTC), true
			}
		}
	}
	return time.Time{}, false
}

func numericAsInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i, err == nil
	default:
		return 0, false
	}
}

func stringField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return false
}

func amountsClose(a, b float64) bool {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff <= amountEpsilon
}

func datesWithinTolerance(a, b time.Time, days int) bool {
	if a.IsZero() || b.IsZero() {
		return false
	}
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return diff <= time.Duration(days)*24*time.Hour
}

func (r PreflightResult) ResponseJSON() json.RawMessage {
	payload := map[string]any{
		"status":                    "preflight",
		"proceed":                   r.Proceed,
		"fetched_transaction_count": r.FetchedTransactionCount,
	}
	if r.SkipReason != "" {
		payload["skip_reason"] = r.SkipReason
		payload["status"] = "skipped_preflight"
	}
	if r.Message != "" {
		payload["message"] = r.Message
	}
	if r.ExistingTransactionID != "" {
		payload["existing_transaction_id"] = r.ExistingTransactionID
	}
	if r.GLTotal > amountEpsilon {
		payload["gl_total"] = r.GLTotal
	}
	if r.FineractTotal > amountEpsilon {
		payload["fineract_total"] = r.FineractTotal
	}
	if r.AmountDifference != 0 || r.GLTotal > amountEpsilon {
		payload["amount_difference"] = r.AmountDifference
	}
	if r.PostAmount != nil {
		payload["post_amount"] = *r.PostAmount
	}
	b, _ := json.Marshal(payload)
	return b
}

// ApplyRepaymentAmount overrides transactionAmount on a repayment payload.
func ApplyRepaymentAmount(ap *ActionPayload, amount float64) error {
	body, err := repaymentBody(ap.Body)
	if err != nil {
		return err
	}
	body["transactionAmount"] = formatFineractAmount(amount)
	ap.Body = body
	return nil
}

func repaymentBody(body any) (map[string]string, error) {
	switch b := body.(type) {
	case map[string]string:
		return b, nil
	case map[string]any:
		return stringifyBody(b), nil
	default:
		return nil, fmt.Errorf("unexpected repayment body type %T", body)
	}
}
