package ingestion

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

// glRefDatePattern matches core-banking GL references of the form
// <branch digits><type letters><YY><DDD><sequence>, e.g. 002ASPR243390001
// where 24=year 2024 and 339=Julian day-of-year (Dec 4). The free-text
// Transaction Date column in the GL export is locale-inconsistent
// (a mix of YYYY-MM-DD and YYYY-DD-MM), so the reference is the reliable
// source of the true posting date.
var glRefDatePattern = regexp.MustCompile(`^\d+[A-Za-z]+(\d{2})(\d{3})\d+$`)

func glPostingDateFromRef(ref string) (time.Time, bool) {
	m := glRefDatePattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return time.Time{}, false
	}
	yy, err := strconv.Atoi(m[1])
	if err != nil {
		return time.Time{}, false
	}
	ddd, err := strconv.Atoi(m[2])
	if err != nil || ddd < 1 || ddd > 366 {
		return time.Time{}, false
	}
	year := 2000 + yy
	d := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, ddd-1)
	if d.Year() != year {
		return time.Time{}, false
	}
	return d, true
}

const accountCodeDigits = 13

var (
	glRequiredCols  = []string{"reference_id", "account_code", "amount", "posting_date"}
	glOptionalCols  = []string{"entry_id", "currency", "value_date", "narration", "trn_code"}
	finRequiredCols = []string{"loan_id", "client_id", "total_payable", "loan_disbursement_date", "gl_account_mapping"}
	finOptionalCols = []string{"transaction_type", "transaction_id", "amount", "transaction_date", "reversed"}

	glAliases = map[string]string{
		"transaction ref no": "reference_id",
		"transaction date":   "posting_date",
		"debit account":      "account_code",
		"amount":             "amount",
		"currency":           "currency",
		"trn code":           "trn_code",
		"source file":        "entry_id",
		"id":                 "entry_id",
	}

	finAliases = map[string]string{
		"transaction date":       "transaction_date",
		"debit account":          "gl_account_mapping",
		"cbs debit accounts":     "gl_account_mapping",
		"cbs debit account":      "gl_account_mapping",
		"disbursement date":      "loan_disbursement_date",
		"loan disbursement date": "loan_disbursement_date",
		"disbursement_date":      "loan_disbursement_date",
		"total payable":          "total_payable",
		"manually reversed":      "reversed",
		"manuallyreversed":       "reversed",
		"manually_reversed":      "reversed",
		"is_reversed":            "reversed",
		"is reversed":            "reversed",
	}
)

type ParseResult struct {
	Rows   []models.ReconBatchRow
	Errors []models.ValidationError
}

func ParseGL(batchID uuid.UUID, r io.Reader) (*ParseResult, error) {
	return parseCSV(batchID, models.SourceGL, r, glRequiredCols, glAliases, normalizeGLRow)
}

func ParseFineract(batchID uuid.UUID, r io.Reader) (*ParseResult, error) {
	result, err := parseCSV(batchID, models.SourceFineract, r, finRequiredCols, finAliases, normalizeFineractRow)
	if err != nil {
		return nil, err
	}
	if len(result.Errors) == 0 {
		validateFineractLoanPayableConsistency(result)
	}
	return result, nil
}

func validateFineractLoanPayableConsistency(result *ParseResult) {
	byLoan := make(map[string]float64)
	reported := make(map[string]bool)
	for _, row := range result.Rows {
		var f models.FineractTransaction
		if err := json.Unmarshal(row.NormalizedRow, &f); err != nil {
			continue
		}
		if f.LoanID == "" {
			continue
		}
		rounded := math.Round(f.TotalPayable*100) / 100
		if prev, ok := byLoan[f.LoanID]; ok {
			if math.Abs(prev-rounded) > 0.001 && !reported[f.LoanID] {
				result.Errors = append(result.Errors, models.ValidationError{
					Row:     0,
					Message: fmt.Sprintf("inconsistent total_payable for loan_id %s", f.LoanID),
				})
				reported[f.LoanID] = true
			}
		} else {
			byLoan[f.LoanID] = rounded
		}
	}
}

type normalizeFunc func(map[string]string, int) (json.RawMessage, []models.ValidationError)

func parseCSV(batchID uuid.UUID, source models.RowSource, r io.Reader, required []string, aliases map[string]string, normalize normalizeFunc) (*ParseResult, error) {
	reader := csv.NewReader(r)
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	colIndex := buildColumnIndex(header, aliases)

	var missing []string
	for _, col := range required {
		if _, ok := colIndex[col]; !ok {
			missing = append(missing, col)
		}
	}
	if len(missing) > 0 {
		return &ParseResult{Errors: []models.ValidationError{{
			Row: 0, Message: fmt.Sprintf("missing required columns: %s", strings.Join(missing, ", ")),
		}}}, nil
	}

	result := &ParseResult{}
	rowNum := 1
	var currencies []string

	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			result.Errors = append(result.Errors, models.ValidationError{Row: rowNum, Message: err.Error()})
			rowNum++
			continue
		}
		rowNum++
		if isEmptyRecord(record) {
			continue
		}

		raw := make(map[string]string)
		for canon, idx := range colIndex {
			if idx < len(record) {
				raw[canon] = strings.TrimSpace(record[idx])
			}
		}
		for i, h := range header {
			key := strings.ToLower(strings.TrimSpace(h))
			if _, ok := raw[key]; !ok && i < len(record) {
				raw[key] = strings.TrimSpace(record[i])
			}
		}

		rawJSON, _ := json.Marshal(raw)
		normalized, verrs := normalize(raw, rowNum)
		if len(verrs) > 0 {
			result.Errors = append(result.Errors, verrs...)
			continue
		}

		if source == models.SourceGL {
			var gl models.GLTransaction
			_ = json.Unmarshal(normalized, &gl)
			if gl.Currency != "" {
				currencies = append(currencies, gl.Currency)
			}
		}

		result.Rows = append(result.Rows, models.ReconBatchRow{
			BatchID:       batchID,
			Source:        source,
			RowNumber:     rowNum - 1,
			RawRow:        rawJSON,
			NormalizedRow: normalized,
		})
	}

	if len(result.Errors) > 0 {
		return result, nil
	}
	if len(result.Rows) == 0 {
		result.Errors = append(result.Errors, models.ValidationError{Row: 0, Message: "no data rows found"})
		return result, nil
	}

	if source == models.SourceGL {
		if err := validateCurrencyConsistency(currencies); err != nil {
			result.Errors = append(result.Errors, models.ValidationError{Row: 0, Message: err.Error()})
		}
	}

	return result, nil
}

func buildColumnIndex(header []string, aliases map[string]string) map[string]int {
	index := make(map[string]int)
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(h))
		if canon, ok := aliases[key]; ok {
			index[canon] = i
		} else {
			index[key] = i
		}
	}
	return index
}

func normalizeGLRow(raw map[string]string, rowNum int) (json.RawMessage, []models.ValidationError) {
	var errs []models.ValidationError

	entryID := firstNonEmpty(raw["entry_id"], raw["source file"])
	refID := firstNonEmpty(raw["reference_id"], raw["transaction ref no"])
	accountRaw := firstNonEmpty(raw["account_code"], raw["debit account"])
	account, accountErr := normalizeAccountCode(accountRaw)
	if accountErr != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "account_code", Message: accountErr.Error()})
	}
	currency := raw["currency"]
	if currency == "" {
		currency = "ETB"
	}

	amount, err := parseAmount(raw["amount"])
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "amount", Message: err.Error()})
	}

	postingDate, dateErr := parseDate(firstNonEmpty(raw["posting_date"], raw["transaction date"]))
	if derived, ok := glPostingDateFromRef(refID); ok {
		// The reference embeds the true Julian posting date; prefer it over
		// the unreliable Transaction Date column.
		postingDate = derived
	} else if dateErr != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "posting_date", Message: dateErr.Error()})
	}

	valueDateStr := raw["value_date"]
	var valueDate time.Time
	if valueDateStr == "" {
		valueDate = postingDate
	} else {
		valueDate, err = parseDate(valueDateStr)
		if err != nil {
			errs = append(errs, models.ValidationError{Row: rowNum, Column: "value_date", Message: err.Error()})
		}
	}

	if entryID == "" || refID == "" || account == "" {
		errs = append(errs, models.ValidationError{Row: rowNum, Message: "entry_id, reference_id, and account_code are required"})
	}
	if len(errs) > 0 {
		return nil, errs
	}

	gl := models.GLTransaction{
		EntryID:     entryID,
		AccountCode: account,
		ReferenceID: refID,
		Amount:      amount,
		Currency:    currency,
		PostingDate: postingDate,
		ValueDate:   valueDate,
		TrnCode:     firstNonEmpty(raw["trn_code"], raw["narration"]),
		Narration:   firstNonEmpty(raw["narration"], raw["trn_code"]),
	}
	b, _ := json.Marshal(gl)
	return b, nil
}

func normalizeFineractRow(raw map[string]string, rowNum int) (json.RawMessage, []models.ValidationError) {
	var errs []models.ValidationError

	amount, err := parseOptionalAmount(raw["amount"])
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "amount", Message: err.Error()})
	}

	totalPayable, err := parseAmount(raw["total_payable"])
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "total_payable", Message: err.Error()})
	} else if totalPayable < 0 {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "total_payable", Message: "total_payable must be >= 0"})
	}

	txDate, err := parseOptionalDate(firstNonEmpty(raw["transaction_date"], raw["transaction date"]))
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "transaction_date", Message: err.Error()})
	}

	disbursementDate, err := parseDate(firstNonEmpty(raw["loan_disbursement_date"], raw["disbursement date"], raw["disbursement_date"]))
	if err != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "loan_disbursement_date", Message: err.Error()})
	}

	loanID := cleanID(raw["loan_id"])
	clientID := cleanID(raw["client_id"])
	txID := cleanID(raw["transaction_id"])
	glMapRaw := firstNonEmpty(raw["gl_account_mapping"], raw["debit account"], raw["cbs debit accounts"], raw["cbs debit account"])
	glMap, glMapErr := normalizeAccountCode(glMapRaw)
	if glMapErr != nil {
		errs = append(errs, models.ValidationError{Row: rowNum, Column: "gl_account_mapping", Message: glMapErr.Error()})
	}
	txType := raw["transaction_type"]
	if txType == "" {
		txType = "REPAYMENT"
	}

	if loanID == "" || clientID == "" {
		errs = append(errs, models.ValidationError{Row: rowNum, Message: "loan_id and client_id are required"})
	}
	if len(errs) > 0 {
		return nil, errs
	}

	fin := models.FineractTransaction{
		LoanID:               loanID,
		ClientID:             clientID,
		TransactionID:        txID,
		TransactionType:      txType,
		Amount:               amount,
		TotalPayable:         totalPayable,
		TransactionDate:      txDate,
		LoanDisbursementDate: disbursementDate,
		GLAccountMapping:     glMap,
		Reversed:             parseBoolFlag(raw["reversed"]),
	}
	b, _ := json.Marshal(fin)
	return b, nil
}

func isNullLiteral(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "null", "nil", "n/a", "na", "-":
		return true
	default:
		return false
	}
}

// parseBoolFlag interprets common truthy spellings used by Fineract exports for
// reversal columns (reversed / manuallyReversed). Anything unrecognized or
// empty is treated as false.
func parseBoolFlag(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "t", "yes", "y", "1":
		return true
	default:
		return false
	}
}

func parseOptionalAmount(s string) (float64, error) {
	if isNullLiteral(s) {
		return 0, nil
	}
	return parseAmount(s)
}

func parseOptionalDate(s string) (time.Time, error) {
	if isNullLiteral(s) {
		return time.Time{}, nil
	}
	return parseDate(s)
}

func parseAmount(s string) (float64, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "\"", "")
	if s == "" {
		return 0, fmt.Errorf("amount is required")
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount: %s", s)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid amount: %s", s)
	}
	return math.Round(v*100) / 100, nil
}

func parseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("date is required")
	}
	formats := []string{
		"2006-01-02",
		"02/01/2006", // DD/MM/YYYY (core banking export)
		"2/1/2006",   // D/M/YYYY (e.g. 21/1/2026)
		"01/02/2006", // MM/DD/YYYY
		"January 2, 2006",
		"Jan 2, 2006",
		"2006-01-02T15:04:05Z07:00",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date: %s", s)
}

func validateCurrencyConsistency(currencies []string) error {
	if len(currencies) == 0 {
		return nil
	}
	base := currencies[0]
	for _, c := range currencies[1:] {
		if c != base {
			return fmt.Errorf("inconsistent currency in batch: expected %s, found %s", base, c)
		}
	}
	return nil
}

func isEmptyRecord(record []string) bool {
	for _, c := range record {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func cleanID(s string) string {
	s = strings.TrimSpace(s)
	if isNullLiteral(s) {
		return ""
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "\"", "")
	return s
}

// normalizeAccountCode pads bank account codes to 13 digits with leading zeros.
// GL account_code, Fineract gl_account_mapping, and ledger debit_account must
// all use the same canonical form for matching.
func normalizeAccountCode(raw string) (string, error) {
	s := cleanID(raw)
	if s == "" {
		return "", nil
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("account code must be numeric (got %q)", strings.TrimSpace(raw))
		}
	}
	if len(s) > accountCodeDigits {
		return "", fmt.Errorf("account code exceeds %d digits", accountCodeDigits)
	}
	if len(s) == accountCodeDigits {
		return s, nil
	}
	return strings.Repeat("0", accountCodeDigits-len(s)) + s, nil
}

func ErrorsToJSON(errs []models.ValidationError) json.RawMessage {
	b, _ := json.Marshal(errs)
	return b
}
