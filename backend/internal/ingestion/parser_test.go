package ingestion_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
)

func TestParseGLSample(t *testing.T) {
	f, err := os.Open("../../../gl_repayment.csv")
	if err != nil {
		t.Skip("sample file not available")
	}
	defer f.Close()

	result, err := ingestion.ParseGL(uuid.New(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors[:min(5, len(result.Errors))])
	}
	if len(result.Rows) == 0 {
		t.Fatal("expected rows")
	}
}

func TestParseFineractSample(t *testing.T) {
	f, err := os.Open("../../../fineract_with_payable.csv")
	if err != nil {
		t.Skip("sample file not available")
	}
	defer f.Close()

	result, err := ingestion.ParseFineract(uuid.New(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors[:min(5, len(result.Errors))])
	}
	if len(result.Rows) == 0 {
		t.Fatal("expected rows")
	}
}

func TestParseAmount(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"1,000.00", 1000},
		{"909", 909},
		{"1,431.75", 1431.75},
	}
	for _, c := range cases {
		result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(
			"entry_id,account_code,reference_id,amount,currency,posting_date,value_date,narration\n"+
				"e1,4420101,ref1,\""+c.in+"\",ETB,2024-01-01,2024-01-01,test\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Errors) > 0 {
			t.Fatalf("errors for %s: %v", c.in, result.Errors)
		}
		if len(result.Rows) != 1 {
			t.Fatalf("expected 1 row for %s", c.in)
		}
	}
}

func TestRejectInvalidGLMissingColumns(t *testing.T) {
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader("a,b,c\n1,2,3\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) == 0 {
		t.Fatal("expected validation errors")
	}
}

func TestParseFineractLoanWithoutRepayments(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,total_payable,loan_disbursement_date,gl_account_mapping,transaction_id,amount,transaction_date",
		"L1,C1,5000,2024-01-01,4420101,,,",
		"L2,C2,3000,2024-02-01,5210320101,null,null,null",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
	var fin models.FineractTransaction
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &fin); err != nil {
		t.Fatal(err)
	}
	if fin.LoanID != "L1" || fin.TransactionID != "" || fin.Amount != 0 || !fin.TransactionDate.IsZero() {
		t.Fatalf("unexpected normalized row: %+v", fin)
	}
	if fin.HasRepayment() {
		t.Fatal("expected loan without repayments")
	}
}

func TestParseFineractReversedExcludedFromRepayments(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,total_payable,loan_disbursement_date,gl_account_mapping,transaction_id,amount,transaction_date,reversed",
		"L1,C1,5000,2024-01-01,4420101,T1,1000,2024-03-01,false",
		"L1,C1,5000,2024-01-01,4420101,T2,1000,2024-03-01,true",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
	var active, reversed models.FineractTransaction
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &active); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(result.Rows[1].NormalizedRow, &reversed); err != nil {
		t.Fatal(err)
	}
	if active.Reversed || !active.HasRepayment() {
		t.Fatalf("row 1 (T1) should be an active repayment: %+v", active)
	}
	if !reversed.Reversed {
		t.Fatalf("row 2 (T2) should be flagged reversed: %+v", reversed)
	}
	if reversed.HasRepayment() {
		t.Fatal("reversed transaction must not count as a repayment")
	}
}

func TestParseFineractManuallyReversedAlias(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,total_payable,loan_disbursement_date,gl_account_mapping,transaction_id,amount,transaction_date,manuallyReversed",
		"L1,C1,5000,2024-01-01,4420101,T1,1000,2024-03-01,TRUE",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	var fin models.FineractTransaction
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &fin); err != nil {
		t.Fatal(err)
	}
	if !fin.Reversed || fin.HasRepayment() {
		t.Fatalf("manuallyReversed=TRUE should exclude repayment: %+v", fin)
	}
}

func TestParseFineractDisbursementDate(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,100,2024-01-15,2024-01-01,4420101",
		"L2,C2,T2,200,200,2024-02-01,2024-02-01,5210320101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(result.Rows))
	}
}

func TestParseFineractCBSDebitAccountsAlias(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,Disbursement Date,Transaction Date,CBS Debit Accounts,Amount,total_payable",
		`236,267,236,"December 4, 2024","December 4, 2024",0000004420101,"1,840","1,909"`,
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	var fin models.FineractTransaction
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &fin); err != nil {
		t.Fatal(err)
	}
	if fin.GLAccountMapping != "0000004420101" {
		t.Fatalf("gl_account_mapping = %q, want 0000004420101", fin.GLAccountMapping)
	}
}

func TestParseFineractDisbursementDateAlias(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,disbursement date,gl_account_mapping",
		"L1,C1,T1,100,100,2024-01-15,2024-01-01,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
}

func TestParseFineractMissingDisbursementDate(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,gl_account_mapping",
		"L1,C1,T1,100,100,2024-01-15,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) == 0 {
		t.Fatal("expected validation error for missing loan_disbursement_date")
	}
}

func TestParseFineractTotalPayableGreaterThanAmountAllowed(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,909,1909,2024-01-15,2024-01-01,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("expected no errors when total_payable exceeds row amount, got %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
}

func TestParseFineractInconsistentTotalPayablePerLoan(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,1909,2024-01-15,2024-01-01,4420101",
		"L1,C1,T2,200,2000,2024-01-16,2024-01-01,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "inconsistent total_payable for loan_id L1") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected inconsistent total_payable error, got %v", result.Errors)
	}
}

func TestParseFineractMissingTotalPayableColumn(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,2024-01-15,2024-01-01,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) == 0 {
		t.Fatal("expected validation error for missing total_payable column")
	}
}

func TestParseFineractInvalidDisbursementDate(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,100,2024-01-15,not-a-date,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range result.Errors {
		if e.Column == "loan_disbursement_date" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected loan_disbursement_date validation error, got %v", result.Errors)
	}
}

func TestParseFineractStripsUTF8BOMFromHeader(t *testing.T) {
	csv := strings.Join([]string{
		"\uFEFFloan_id,client_id,transaction_id,total_payable,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,2024-01-01,4420101",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
}

func TestGLDateDerivedFromReference(t *testing.T) {
	// Transaction Date column says 2024-04-12 (April) but the reference
	// 002ASPR243390001 encodes Julian day 339 of 2024 = December 4.
	csv := "Transaction Ref No,Transaction Date,Debit Account,Amount,Currency,Source File\n" +
		"002ASPR243390001,2024-04-12,0000004420101,840.00,ETB,GL_Reconciliation\n"
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if got := string(result.Rows[0].NormalizedRow); !strings.Contains(got, "2024-12-04") {
		t.Fatalf("expected posting date 2024-12-04 derived from reference, got %s", got)
	}
}

func TestGLDateFallsBackToColumn(t *testing.T) {
	// Reference without an embedded Julian date should fall back to the column.
	csv := "Transaction Ref No,Transaction Date,Debit Account,Amount,Currency,Source File\n" +
		"MANUAL-ADJ,2024-03-15,0000004420101,100,ETB,GL_Reconciliation\n"
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if got := string(result.Rows[0].NormalizedRow); !strings.Contains(got, "2024-03-15") {
		t.Fatalf("expected posting date 2024-03-15 from column, got %s", got)
	}
}

func TestGLAcceptsSingleDigitMonthInDDMMYYYY(t *testing.T) {
	csv := "entry_id,reference_id,posting_date,account_code,amount,currency\n" +
		"35359,MANUAL-ADJ,21/1/2026,0000513000038,100,ETB\n"
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	if got := string(result.Rows[0].NormalizedRow); !strings.Contains(got, "2026-01-21") {
		t.Fatalf("expected posting date 2026-01-21, got %s", got)
	}
}

func TestGLAcceptsIdColumnAndDDMMYYYY(t *testing.T) {
	csv := "id,Transaction Ref No,Transaction Date,Debit Account,Amount,Currency,Trn Code\n" +
		"27984,001043n253250001,21/11/2025,0000513000038,12060000.25,ETB,ADJ\n"
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(result.Rows))
	}
	raw := string(result.Rows[0].NormalizedRow)
	if !strings.Contains(raw, `"entry_id":"27984"`) && !strings.Contains(raw, `"EntryID":"27984"`) {
		// json uses EntryID in struct tag entry_id
		if !strings.Contains(raw, "27984") {
			t.Fatalf("expected entry id 27984 in normalized row, got %s", raw)
		}
	}
	if !strings.Contains(raw, "2025-11-21") {
		t.Fatalf("expected posting date 2025-11-21, got %s", raw)
	}
}

func TestNormalizeAccountCodePadding(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"5210320101", "0005210320101"},
		{"0005210320101", "0005210320101"},
		{"0000004420101", "0000004420101"},
		{" 5210320101 ", "0005210320101"},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			csv := strings.Join([]string{
				"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
				"L1,C1,T1,100,100,2024-01-15,2024-01-01," + c.in,
			}, "\n")
			result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Errors) != 0 {
				t.Fatalf("unexpected errors: %v", result.Errors)
			}
			raw := string(result.Rows[0].NormalizedRow)
			if !strings.Contains(raw, `"gl_account_mapping":"`+c.want+`"`) {
				t.Fatalf("expected padded account %q in %s", c.want, raw)
			}
		})
	}
}

func TestNormalizeAccountCodeRejectsNonNumeric(t *testing.T) {
	csv := strings.Join([]string{
		"loan_id,client_id,transaction_id,amount,total_payable,transaction_date,loan_disbursement_date,gl_account_mapping",
		"L1,C1,T1,100,100,2024-01-15,2024-01-01,acc1",
	}, "\n")
	result, err := ingestion.ParseFineract(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range result.Errors {
		if e.Column == "gl_account_mapping" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected gl_account_mapping validation error, got %v", result.Errors)
	}
}

func TestGLPadsShortDebitAccount(t *testing.T) {
	csv := "Transaction Ref No,Transaction Date,Debit Account,Amount,Currency,Source File\n" +
		"MANUAL-ADJ,2024-03-15,5210320101,100,ETB,GL_Reconciliation\n"
	result, err := ingestion.ParseGL(uuid.New(), strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	raw := string(result.Rows[0].NormalizedRow)
	if !strings.Contains(raw, `"account_code":"0005210320101"`) {
		t.Fatalf("expected padded account_code, got %s", raw)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestParseWithColumnMapping(t *testing.T) {
	csv := strings.Join([]string{
		"Ref,Acct,Amt,Booked,Row,Ccy",
		"REF1,4420101,1500.50,2024-03-05,E1,",
	}, "\n")
	mapping := &models.ColumnMapping{
		Name:   "Bank X GL",
		Source: models.SourceGL,
		Columns: map[string]models.HeaderList{
			"reference_id": {"ref"},
			"account_code": {"ACCT"},
			"amount":       {"Amt"},
			"posting_date": {"Booked"},
			"entry_id":     {"Row"},
			"currency":     {"Ccy"},
		},
		Defaults: map[string]string{"currency": "USD"},
	}
	result, err := ingestion.Parse(models.SourceGL, uuid.New(), strings.NewReader(csv), mapping)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	var gl models.GLTransaction
	if err := json.Unmarshal(result.Rows[0].NormalizedRow, &gl); err != nil {
		t.Fatal(err)
	}
	if gl.ReferenceID != "REF1" || gl.AccountCode != "0000004420101" || gl.Amount != 1500.50 || gl.EntryID != "E1" {
		t.Fatalf("unexpected row: %+v", gl)
	}
	if gl.Currency != "USD" {
		t.Fatalf("expected default currency USD for empty cell, got %q", gl.Currency)
	}
	var raw map[string]string
	_ = json.Unmarshal(result.Rows[0].RawRow, &raw)
	if raw["Acct"] != "4420101" {
		t.Fatalf("raw row should keep original headers, got %v", raw)
	}
}

func TestParseMappingDisablesBuiltinAliases(t *testing.T) {
	// "Transaction Ref No" is a built-in alias for reference_id; once a
	// mapping points reference_id elsewhere, the alias must not be used.
	csv := strings.Join([]string{
		"Transaction Ref No,Our Ref,account_code,amount,posting_date,entry_id",
		"ALIAS1,MAPPED1,4420101,10,2024-03-05,E1",
	}, "\n")
	mapping := &models.ColumnMapping{
		Name: "m", Source: models.SourceGL,
		Columns: map[string]models.HeaderList{"reference_id": {"Our Ref"}},
	}
	result, err := ingestion.Parse(models.SourceGL, uuid.New(), strings.NewReader(csv), mapping)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	var gl models.GLTransaction
	_ = json.Unmarshal(result.Rows[0].NormalizedRow, &gl)
	if gl.ReferenceID != "MAPPED1" {
		t.Fatalf("expected mapped reference, got %q", gl.ReferenceID)
	}
}

func TestParseMappingMissingColumn(t *testing.T) {
	csv := "loan_id,client_id\nL1,C1\n"
	mapping := &models.ColumnMapping{
		Name: "fin", Source: models.SourceFineract,
		Columns: map[string]models.HeaderList{"total_payable": {"Payable"}},
	}
	result, err := ingestion.Parse(models.SourceFineract, uuid.New(), strings.NewReader(csv), mapping)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) != 1 || !strings.Contains(result.Errors[0].Message, `total_payable="Payable"`) {
		t.Fatalf("expected missing mapped column error, got %v", result.Errors)
	}
}

func TestParseRejectsMappingForOtherSource(t *testing.T) {
	mapping := &models.ColumnMapping{Name: "gl", Source: models.SourceGL}
	if _, err := ingestion.Parse(models.SourceFineract, uuid.New(), strings.NewReader("a\n1\n"), mapping); err == nil {
		t.Fatal("expected source mismatch error")
	}
}

func TestValidateMapping(t *testing.T) {
	m := &models.ColumnMapping{Name: "fin", Source: models.SourceFineract, Columns: map[string]models.HeaderList{"loan_id": {"Loan"}}}
	err := ingestion.ValidateMapping(m)
	if err == nil || !strings.Contains(err.Error(), "client_id") {
		t.Fatalf("expected required-field error, got %v", err)
	}
	m.Columns["bogus"] = models.HeaderList{"x"}
	if err := ingestion.ValidateMapping(m); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("expected unknown-field error, got %v", err)
	}
	full := &models.ColumnMapping{Name: "fin", Source: models.SourceFineract, Columns: map[string]models.HeaderList{
		"loan_id": {"a"}, "client_id": {"b"}, "total_payable": {"c"}, "loan_disbursement_date": {"d"}, "gl_account_mapping": {" "},
	}, Defaults: map[string]string{"gl_account_mapping": "4420101"}}
	if err := ingestion.ValidateMapping(full); err != nil {
		t.Fatalf("expected valid mapping, got %v", err)
	}
	if _, ok := full.Columns["gl_account_mapping"]; ok {
		t.Fatal("blank column entries should be dropped")
	}
}

func TestHeaderAlternativesFirstNonEmptyWins(t *testing.T) {
	csv := strings.Join([]string{
		"ref,acct,amount,date,id,Primary Code,Fallback Code",
		"R1,1,10,2024-03-05,E1,,APF",
		"R2,1,10,2024-03-05,E2,ANP,APF",
	}, "\n")
	mapping := &models.ColumnMapping{Name: "alts", Source: models.SourceGL, Columns: map[string]models.HeaderList{
		"reference_id": {"ref"}, "account_code": {"acct"}, "posting_date": {"date"}, "entry_id": {"id"},
		"trn_code": {"Primary Code", "Fallback Code"},
	}}
	result, err := ingestion.Parse(models.SourceGL, uuid.New(), strings.NewReader(csv), mapping)
	if err != nil || len(result.Errors) > 0 {
		t.Fatalf("err=%v errors=%v", err, result.Errors)
	}
	var a, b models.GLTransaction
	_ = json.Unmarshal(result.Rows[0].NormalizedRow, &a)
	_ = json.Unmarshal(result.Rows[1].NormalizedRow, &b)
	if a.TrnCode != "APF" || b.TrnCode != "ANP" {
		t.Fatalf("got %q / %q, want APF / ANP", a.TrnCode, b.TrnCode)
	}
}

func TestBuiltinMappingsAreValidAndMatchAutoDetect(t *testing.T) {
	for _, m := range ingestion.BuiltinMappings() {
		m := m
		if err := ingestion.ValidateMapping(&m); err != nil {
			t.Errorf("%s: %v", m.Name, err)
		}
	}
	// Selecting the seeded mapping must parse a core-banking export exactly
	// like auto-detect does.
	csv := "Transaction Ref No,Debit Account,Amount,Transaction Date,ID,Trn Code\n002ASPR243390001,4420101,10,2024-04-12,7,ANP\n"
	auto, _ := ingestion.Parse(models.SourceGL, uuid.Nil, strings.NewReader(csv), nil)
	seeded, _ := ingestion.Parse(models.SourceGL, uuid.Nil, strings.NewReader(csv), ingestion.BuiltinMapping(models.SourceGL))
	if len(auto.Errors) > 0 || len(seeded.Errors) > 0 {
		t.Fatalf("errors: %v / %v", auto.Errors, seeded.Errors)
	}
	if string(auto.Rows[0].NormalizedRow) != string(seeded.Rows[0].NormalizedRow) {
		t.Fatalf("auto %s != seeded %s", auto.Rows[0].NormalizedRow, seeded.Rows[0].NormalizedRow)
	}
}

func TestHeaderListDecodesStringOrArray(t *testing.T) {
	var m models.ColumnMapping
	if err := json.Unmarshal([]byte(`{"columns":{"a":"One","b":["Two","Three"]}}`), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Columns["a"]) != 1 || m.Columns["a"][0] != "One" || len(m.Columns["b"]) != 2 {
		t.Fatalf("unexpected columns: %#v", m.Columns)
	}
}
