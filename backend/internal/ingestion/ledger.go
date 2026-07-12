package ingestion

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

var (
	ledgerRequiredCols = []string{"reference_id", "loan_id", "debit_account", "amount", "type", "created_at"}
	ledgerOptionalCols = []string{"ledger_row_id", "successful"}

	ledgerAliases = map[string]string{
		"_id":          "ledger_row_id",
		"referenceid":  "reference_id",
		"loanid":       "internal_loan_id",
		"loan_id":      "loan_id",
		"debitaccount": "debit_account",
		"creditaccount": "credit_account",
		"customerid":   "customer_id",
		"createdat":    "created_at",
		"failreason":   "fail_reason",
	}
)

func ParseLedger(batchID uuid.UUID, r io.Reader) (*ParseResult, error) {
	portionResult, err := parseCSV(batchID, models.SourceLedger, r, ledgerRequiredCols, ledgerAliases, normalizeLedgerPortionRow)
	if err != nil {
		return nil, err
	}
	if len(portionResult.Errors) > 0 {
		return portionResult, nil
	}
	return groupLedgerPortions(batchID, portionResult.Rows)
}

func normalizeLedgerPortionRow(raw map[string]string, rowNum int) (json.RawMessage, []models.ValidationError) {
	var errs []models.ValidationError

	successful := strings.EqualFold(strings.TrimSpace(raw["successful"]), "true")
	if v := raw["successful"]; v != "" && !successful && !strings.EqualFold(v, "false") {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "successful", Message: "invalid successful value"})
	}
	if v := raw["successful"]; v != "" && !successful {
		// Skip failed repayments at grouping time via Successful field.
	}

	amount, err := parseAmount(raw["amount"])
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "amount", Message: err.Error()})
	}

	eventDate, err := parseLocaleDateTime(raw["created_at"])
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "created_at", Message: err.Error()})
	}

	referenceID := strings.TrimSpace(raw["reference_id"])
	loanID := cleanID(raw["loan_id"])
	debitAccountRaw := firstNonEmpty(raw["debit_account"], raw["debitaccount"])
	debitAccount, debitErr := normalizeAccountCode(debitAccountRaw)
	if debitErr != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "debit_account", Message: debitErr.Error()})
	}
	portionType := strings.ToUpper(strings.TrimSpace(raw["type"]))
	ledgerRowID := firstNonEmpty(raw["ledger_row_id"], raw["_id"])

	if referenceID == "" || loanID == "" || debitAccount == "" || portionType == "" {
		errs = append(errs, models.ValidationError{Row: rowNum, Message: "reference_id, loan_id, debit_account, and type are required"})
	}
	switch portionType {
	case "PRINCIPAL", "INTEREST", "PENALTY", "FEE":
	default:
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "type", Message: fmt.Sprintf("unsupported type: %s", portionType)})
	}
	if len(errs) > 0 {
		return nil, errs
	}

	portion := models.LedgerRepaymentPortion{
		LedgerRowID:  ledgerRowID,
		ReferenceID:  referenceID,
		LoanID:       loanID,
		DebitAccount: debitAccount,
		Amount:       amount,
		Type:         portionType,
		EventDate:    eventDate,
		Successful:   successful,
	}
	b, _ := json.Marshal(portion)
	return b, nil
}

func groupLedgerPortions(batchID uuid.UUID, portionRows []models.ReconBatchRow) (*ParseResult, error) {
	type groupKey struct {
		referenceID string
	}
	groups := make(map[groupKey]*models.LedgerRepaymentEvent)
	order := make([]groupKey, 0)

	for _, row := range portionRows {
		var portion models.LedgerRepaymentPortion
		if err := json.Unmarshal(row.NormalizedRow, &portion); err != nil {
			continue
		}
		if !portion.Successful {
			continue
		}

		key := groupKey{referenceID: portion.ReferenceID}
		ev, ok := groups[key]
		if !ok {
			ev = &models.LedgerRepaymentEvent{
				ReferenceID:  portion.ReferenceID,
				LoanID:       portion.LoanID,
				DebitAccount: portion.DebitAccount,
				EventDate:    portion.EventDate,
			}
			groups[key] = ev
			order = append(order, key)
		}
		if ev.LoanID != portion.LoanID {
			return &ParseResult{Errors: []models.ValidationError{{
				Row: row.RowNumber, Message: fmt.Sprintf("inconsistent loan_id for reference_id %s", portion.ReferenceID),
			}}}, nil
		}
		if ev.DebitAccount != portion.DebitAccount {
			return &ParseResult{Errors: []models.ValidationError{{
				Row: row.RowNumber, Message: fmt.Sprintf("inconsistent debit_account for reference_id %s", portion.ReferenceID),
			}}}, nil
		}
		if portion.LedgerRowID != "" {
			ev.LedgerRowIDs = append(ev.LedgerRowIDs, portion.LedgerRowID)
		}
		switch portion.Type {
		case "PRINCIPAL":
			ev.Principal += portion.Amount
		case "INTEREST":
			ev.Interest += portion.Amount
		case "PENALTY":
			ev.Penalty += portion.Amount
		case "FEE":
			ev.Penalty += portion.Amount
		}
		ev.TotalAmount = roundAmount(ev.Principal + ev.Interest + ev.Penalty)
		if portion.EventDate.Before(ev.EventDate) {
			ev.EventDate = portion.EventDate
		}
	}

	sort.Slice(order, func(i, j int) bool {
		a, b := groups[order[i]], groups[order[j]]
		if !a.EventDate.Equal(b.EventDate) {
			return a.EventDate.Before(b.EventDate)
		}
		return a.ReferenceID < b.ReferenceID
	})

	result := &ParseResult{}
	for i, key := range order {
		ev := groups[key]
		sort.Strings(ev.LedgerRowIDs)
		normalized, _ := json.Marshal(ev)
		result.Rows = append(result.Rows, models.ReconBatchRow{
			BatchID:       batchID,
			Source:        models.SourceLedger,
			RowNumber:     i + 1,
			RawRow:        normalized,
			NormalizedRow: normalized,
		})
	}
	if len(result.Rows) == 0 {
		result.Errors = append(result.Errors, models.ValidationError{Row: 0, Message: "no successful ledger repayment events found"})
	}
	return result, nil
}

func parseLocaleDateTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("date is required")
	}
	formats := []string{
		"January 2, 2006, 3:04 PM",
		"January 2, 2006, 03:04 PM",
		"Jan 2, 2006, 3:04 PM",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), nil
		}
	}
	if t, err := parseDate(s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid datetime: %s", s)
}

func roundAmount(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
