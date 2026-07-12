package recon_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/recon"
)

// TestEngineOnSampleData runs the full parse + recon pipeline against the real
// GL and Fineract exports at the repo root. It validates that the date-from-
// reference fix and account/date aggregate matching keep false MISSING_IN_FINERACT
// flags low and attach loan IDs. Skips when the sample files are not present.
func TestEngineOnSampleData(t *testing.T) {
	glF, err := os.Open("../../../gl_repayment.csv")
	if err != nil {
		t.Skip("sample GL file not available")
	}
	defer glF.Close()
	finF, err := os.Open("../../../fineract_with_payable.csv")
	if err != nil {
		t.Skip("sample Fineract file not available")
	}
	defer finF.Close()

	batchID := uuid.New()
	glRes, err := ingestion.ParseGL(batchID, glF)
	if err != nil {
		t.Fatal(err)
	}
	finRes, err := ingestion.ParseFineract(batchID, finF)
	if err != nil {
		t.Fatal(err)
	}
	if len(glRes.Errors) > 0 || len(finRes.Errors) > 0 {
		t.Fatalf("parse errors: gl=%v fin=%v", glRes.Errors, finRes.Errors)
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRes.Rows, finRes.Rows, time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}

	byCode := map[string]int{}
	missingFinWithLoan := 0
	for _, f := range result.Flags {
		byCode[f.IssueCode]++
		if f.IssueCode == models.IssueMissingInFineract {
			var ev map[string]any
			_ = json.Unmarshal(f.EvidenceJSON, &ev)
			if s, _ := ev["loan_id"].(string); s != "" {
				missingFinWithLoan++
			}
		}
	}
	t.Logf("flags by issue: %+v", byCode)
	t.Logf("MISSING_IN_FINERACT with loan_id: %d", missingFinWithLoan)

	// Before the date fix, MISSING_IN_FINERACT was in the tens of thousands.
	if byCode[models.IssueMissingInFineract] > 5000 {
		t.Errorf("MISSING_IN_FINERACT unexpectedly high (%d) — date/matching regression?",
			byCode[models.IssueMissingInFineract])
	}
}

func TestReferenceDayDrift(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	finDate := time.Date(2024, 12, 6, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: "0000004420101", ReferenceID: "238",
		Amount: 909, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
			Amount: 909, TransactionDate: finDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "999", TransactionType: "REPAYMENT",
			Amount: 100, TransactionDate: time.Now().UTC().Add(-72 * time.Hour), LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var drift, missingGL bool
	for _, f := range result.Flags {
		switch f.IssueCode {
		case models.IssueDayDrift:
			drift = true
		case models.IssueMissingInGL:
			missingGL = true
		}
	}
	if !drift {
		t.Error("expected DAY_DRIFT flag from reference match")
	}
	if !missingGL {
		t.Error("expected MISSING_IN_GL flag for old unmatched Fineract tx")
	}
}

func TestAwaitingGLPosting(t *testing.T) {
	batchID := uuid.New()
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "1", ClientID: "1", TransactionID: "tx-new", Amount: 50,
		TransactionDate: time.Now().UTC(), LoanDisbursementDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		GLAccountMapping: "acc",
	})}

	result, err := recon.NewEngine(recon.Config{GLPostingLagThresholdHours: 48}).
		Run(batchID, nil, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 1 {
		t.Fatalf("expected 1 flag, got %+v", result.Flags)
	}
	if result.Flags[0].IssueCode != models.IssueMissingInGL {
		t.Fatalf("expected MISSING_IN_GL issue, got %s", result.Flags[0].IssueCode)
	}
	if result.Flags[0].Status != models.FlagAwaitingGLPosting {
		t.Fatalf("expected AWAITING_GL_POSTING status, got %s", result.Flags[0].Status)
	}
}

func TestUnassociatedGLAccount(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: "9999999999999", ReferenceID: "ref-x",
		Amount: 500, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
		Amount: 909, TransactionDate: glDate, LoanDisbursementDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		GLAccountMapping: "0000004420101",
	})}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var unassociated bool
	for _, f := range result.Flags {
		switch f.IssueCode {
		case models.IssueUnassociatedGLAccount:
			unassociated = true
		case models.IssueMissingInFineract:
			t.Error("did not expect paired MISSING_IN_FINERACT for unassociated GL account")
		}
	}
	if !unassociated {
		t.Error("expected UNASSOCIATED_GL_ACCOUNT flag")
	}
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInFineract && derefStr(f.GLReference) == "ref-x" {
			t.Error("did not expect paired MISSING_IN_FINERACT for unassociated GL account")
		}
	}
}

func TestSplitGLRowsMatchFineractDailyTotal(t *testing.T) {
	batchID := uuid.New()
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	posting := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	account := "0000004420101"

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "e1", AccountCode: account, ReferenceID: "p1", Amount: 800, PostingDate: posting, ValueDate: posting}),
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "e2", AccountCode: account, ReferenceID: "p2", Amount: 109, PostingDate: posting, ValueDate: posting}),
	}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "267", ClientID: "82", TransactionID: "238", Amount: 909,
		TransactionDate: posting, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	result, err := recon.NewEngine(recon.Config{}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 0 {
		t.Fatalf("expected split GL rows to match Fineract daily total, got %+v", result.Flags)
	}
}

func TestAggregateGLExceedsFineractDailyTotal(t *testing.T) {
	batchID := uuid.New()
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	posting := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	account := "acc1"

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "e1", AccountCode: account, ReferenceID: "gl1", Amount: 800, PostingDate: posting, ValueDate: posting}),
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "e2", AccountCode: account, ReferenceID: "gl2", Amount: 200, PostingDate: posting, ValueDate: posting}),
	}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "L1", ClientID: "C1", TransactionID: "fin1", Amount: 909,
		TransactionDate: posting, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	result, err := recon.NewEngine(recon.Config{}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var mf *models.ReconFlag
	for i := range result.Flags {
		if result.Flags[i].IssueCode == models.IssueMissingInFineract {
			mf = &result.Flags[i]
		}
	}
	if mf == nil {
		t.Fatalf("expected MISSING_IN_FINERACT, got %+v", result.Flags)
	}
	ev := decodeEvidence(t, mf.EvidenceJSON)
	if ev["assignment_status"] != "assigned" || ev["loan_id"] != "L1" {
		t.Fatalf("expected loan L1 derived from Fineract side, got %+v", ev)
	}
	if ev["daily_difference"].(float64) != 91 {
		t.Fatalf("expected daily_difference 91, got %+v", ev["daily_difference"])
	}
	if ev["matching_basis"] != "customer_loan_date_total" {
		t.Fatalf("expected aggregate matching basis, got %+v", ev["matching_basis"])
	}
}

func TestFineractExceedsGLDailyTotal(t *testing.T) {
	batchID := uuid.New()
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	posting := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	account := "acc1"

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: account, ReferenceID: "gl1", Amount: 400, PostingDate: posting, ValueDate: posting,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "L1", ClientID: "C1", TransactionID: "fin1", Amount: 909,
		TransactionDate: posting, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	// old transaction so it is a confirmed break, not awaiting
	result, err := recon.NewEngine(recon.Config{GLPostingLagThresholdHours: 1}).
		Run(batchID, glRows, finRows, posting.AddDate(0, 0, 30))
	if err != nil {
		t.Fatal(err)
	}
	var mg *models.ReconFlag
	for i := range result.Flags {
		if result.Flags[i].IssueCode == models.IssueMissingInGL {
			mg = &result.Flags[i]
		}
		if result.Flags[i].IssueCode == models.IssueMissingInFineract {
			t.Fatalf("did not expect MISSING_IN_FINERACT when GL < Fineract, got %+v", result.Flags[i])
		}
	}
	if mg == nil {
		t.Fatalf("expected MISSING_IN_GL for Fineract excess, got %+v", result.Flags)
	}
	ev := decodeEvidence(t, mg.EvidenceJSON)
	if ev["daily_difference"].(float64) != 509 {
		t.Fatalf("expected daily_difference 509, got %+v", ev["daily_difference"])
	}
	if ev["loan_id"] != "L1" {
		t.Fatalf("expected loan L1, got %+v", ev)
	}
}

func TestTrueMissingInFineractAssignedViaDisbursement(t *testing.T) {
	batchID := uuid.New()
	account := "acc1"
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	finDate := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	glDate := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC) // no Fineract on this date

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: account, ReferenceID: "gl1", Amount: 300, PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "L1", ClientID: "C1", TransactionID: "f1", Amount: 50,
		TransactionDate: finDate, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	result, err := recon.NewEngine(recon.Config{}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var mf *models.ReconFlag
	for i := range result.Flags {
		if result.Flags[i].IssueCode == models.IssueMissingInFineract {
			mf = &result.Flags[i]
		}
	}
	if mf == nil {
		t.Fatalf("expected MISSING_IN_FINERACT, got %+v", result.Flags)
	}
	ev := decodeEvidence(t, mf.EvidenceJSON)
	if ev["assignment_status"] != "assigned" || ev["loan_id"] != "L1" {
		t.Fatalf("expected disbursement-period assignment to L1, got %+v", ev)
	}
}

func TestAmbiguousLoanAssignmentSharedAccount(t *testing.T) {
	batchID := uuid.New()
	account := "acc1"
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	finDate := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	glDate := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC) // no Fineract on this date

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: account, ReferenceID: "gl1", Amount: 300, PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "L1", ClientID: "C1", TransactionID: "f1", Amount: 50,
			TransactionDate: finDate, LoanDisbursementDate: disb, GLAccountMapping: account,
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "L2", ClientID: "C2", TransactionID: "f2", Amount: 50,
			TransactionDate: finDate, LoanDisbursementDate: disb, GLAccountMapping: account,
		}),
	}

	result, err := recon.NewEngine(recon.Config{}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var mf *models.ReconFlag
	for i := range result.Flags {
		if result.Flags[i].IssueCode == models.IssueMissingInFineract {
			mf = &result.Flags[i]
		}
	}
	if mf == nil {
		t.Fatal("expected MISSING_IN_FINERACT for ambiguous assignment")
	}
	ev := decodeEvidence(t, mf.EvidenceJSON)
	if ev["assignment_status"] != "ambiguous" {
		t.Fatalf("expected ambiguous assignment, got %+v", ev)
	}
	if _, ok := ev["candidate_loans"]; !ok {
		t.Fatalf("expected candidate_loans in evidence, got %+v", ev)
	}
}

func TestAggregateDayDrift(t *testing.T) {
	batchID := uuid.New()
	account := "acc1"
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	finDate := time.Date(2024, 12, 7, 0, 0, 0, 0, time.UTC) // 3 days drift

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: account, ReferenceID: "gl1", Amount: 500, PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "L1", ClientID: "C1", TransactionID: "f1", Amount: 500,
		TransactionDate: finDate, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 1 || result.Flags[0].IssueCode != models.IssueDayDrift {
		t.Fatalf("expected single DAY_DRIFT flag, got %+v", result.Flags)
	}
	ev := decodeEvidence(t, result.Flags[0].EvidenceJSON)
	if ev["loan_id"] != "L1" {
		t.Fatalf("expected drift loan L1, got %+v", ev)
	}
}

func TestOverpaymentDetection(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e1", AccountCode: "0000004420101", ReferenceID: "238",
			Amount: 909, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e2", AccountCode: "0000004420101", ReferenceID: "239",
			Amount: 1100, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
		}),
	}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
			Amount: 909, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "239", TransactionType: "REPAYMENT",
			Amount: 1100, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var overpaid bool
	var missingGL bool
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueOverpayment {
			overpaid = true
			if f.Amount == nil || *f.Amount != 100 {
				t.Fatalf("expected overpayment amount 100, got %v", f.Amount)
			}
			ev := decodeEvidence(t, f.EvidenceJSON)
			if ev["total_paid"] != 2009.0 {
				t.Fatalf("expected total_paid 2009, got %v", ev["total_paid"])
			}
		}
		if f.IssueCode == models.IssueMissingInGL {
			missingGL = true
		}
	}
	if !overpaid {
		t.Fatal("expected OVERPAYMENT flag")
	}
	if missingGL {
		t.Fatal("did not expect MISSING_IN_GL when GL matches payment amounts")
	}
}

func TestLoan267StyleNoOverpayment(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)

	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
			Amount: 909, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "239", TransactionType: "REPAYMENT",
			Amount: 1000, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, nil, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueOverpayment {
			t.Fatalf("did not expect OVERPAYMENT when total paid equals total_payable, got %+v", f)
		}
	}
}

func TestGLMatchUsesPaymentAmount(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: "0000004420101", ReferenceID: "238",
		Amount: 909, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
		Amount: 909, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
	})}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInGL || f.IssueCode == models.IssueMissingInFineract {
			t.Fatalf("expected GL to match payment amount, got %s", f.IssueCode)
		}
	}
}

func TestOverpaymentLinksMissingInFineract(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e1", AccountCode: "0000004420101", ReferenceID: "238",
			Amount: 909, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e2", AccountCode: "0000004420101", ReferenceID: "239",
			Amount: 1100, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e3", AccountCode: "0000004420101", ReferenceID: "gl-extra",
			Amount: 500, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
		}),
	}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "238", TransactionType: "REPAYMENT",
			Amount: 909, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: "239", TransactionType: "REPAYMENT",
			Amount: 1100, TotalPayable: 1909, TransactionDate: glDate, LoanDisbursementDate: disb, GLAccountMapping: "0000004420101",
		}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var overpaid bool
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInFineract {
			t.Fatalf("did not expect MISSING_IN_FINERACT when Fineract overpayment covers linked GL excess, got %+v", f)
		}
		if f.IssueCode == models.IssueOverpayment {
			overpaid = true
			ev := decodeEvidence(t, f.EvidenceJSON)
			if ev["linked_missing_in_fineract"] != true {
				t.Fatalf("expected linked_missing_in_fineract true, got %v", ev["linked_missing_in_fineract"])
			}
			if ev["missing_in_fineract_amount"] != 500.0 {
				t.Fatalf("expected missing_in_fineract_amount 500, got %v", ev["missing_in_fineract_amount"])
			}
		}
	}
	if !overpaid {
		t.Fatal("expected OVERPAYMENT flag")
	}
}

func TestGLOverpaymentOnFullyPaidLoan(t *testing.T) {
	// Loan 2967 pattern: Fineract cumulative payments equal total_payable, but GL
	// posts an extra repayment with no Fineract counterpart — overpayment, not MIF.
	batchID := uuid.New()
	disb := time.Date(2025, 6, 18, 0, 0, 0, 0, time.UTC)
	payDates := []time.Time{
		time.Date(2025, 7, 18, 0, 0, 0, 0, time.UTC),
		time.Date(2025, 9, 16, 0, 0, 0, 0, time.UTC),
		time.Date(2025, 12, 22, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 26, 0, 0, 0, 0, time.UTC),
	}
	payAmts := []float64{5000, 5000, 8452.33, 51904.67}
	account := "0001098220102"

	var glRows, finRows []models.ReconBatchRow
	ids := []string{"1", "2", "3", "4"}
	for i, d := range payDates {
		amt := payAmts[i]
		glRows = append(glRows, mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "g" + ids[i], AccountCode: account, ReferenceID: "gl" + ids[i],
			Amount: amt, Currency: "ETB", PostingDate: d, ValueDate: d,
		}))
		finRows = append(finRows, mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "2967", ClientID: "3868", TransactionID: "fin" + ids[i], TransactionType: "REPAYMENT",
			Amount: amt, TotalPayable: 70357, TransactionDate: d, LoanDisbursementDate: disb, GLAccountMapping: account,
		}))
	}
	extraDate := time.Date(2026, 4, 24, 0, 0, 0, 0, time.UTC)
	glRows = append(glRows,
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "g-extra-p", AccountCode: account, ReferenceID: "034ASPR261140001",
			Amount: 1242.50, Currency: "ETB", PostingDate: extraDate, ValueDate: extraDate,
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "g-extra-f", AccountCode: account, ReferenceID: "034ASPF261140001",
			Amount: 4588.50, Currency: "ETB", PostingDate: extraDate, ValueDate: extraDate,
		}),
	)

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var overpaid bool
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInFineract {
			t.Fatalf("did not expect MISSING_IN_FINERACT for GL excess on fully paid loan, got %+v", f)
		}
		if f.IssueCode == models.IssueOverpayment {
			overpaid = true
			if f.Amount == nil || !amountsEqualTest(*f.Amount, 5831) {
				t.Fatalf("expected overpayment amount 5831, got %v", f.Amount)
			}
			ev := decodeEvidence(t, f.EvidenceJSON)
			if ev["converted_from_missing_in_fineract"] != true {
				t.Fatalf("expected converted_from_missing_in_fineract, got %v", ev["converted_from_missing_in_fineract"])
			}
			if ev["loan_id"] != "2967" {
				t.Fatalf("expected loan_id 2967, got %v", ev["loan_id"])
			}
		}
	}
	if !overpaid {
		t.Fatal("expected OVERPAYMENT flag for GL excess on fully paid loan")
	}
}

func TestPartialFineractPaymentKeepsMissingInFineract(t *testing.T) {
	// GL posts repayments for a loan that is not fully paid in Fineract (or has no
	// Fineract repayments at all). These must stay MISSING_IN_FINERACT, not become
	// OVERPAYMENT via the "fully paid loan" conversion path.
	batchID := uuid.New()
	disb := time.Date(2025, 2, 6, 0, 0, 0, 0, time.UTC)
	glDate := time.Date(2026, 5, 19, 0, 0, 0, 0, time.UTC)
	account := "0044972720201"

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "g1", AccountCode: account, ReferenceID: "007ASPF252600006",
		Amount: 97200, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "2622", ClientID: "3747", TransactionType: "REPAYMENT",
		TotalPayable: 582837.09, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	var mif bool
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueOverpayment {
			t.Fatalf("did not expect OVERPAYMENT when Fineract paid < total_payable, got %+v", f)
		}
		if f.IssueCode == models.IssueMissingInFineract {
			mif = true
			if f.Amount == nil || !amountsEqualTest(*f.Amount, 97200) {
				t.Fatalf("expected MISSING_IN_FINERACT amount 97200, got %v", f.Amount)
			}
		}
	}
	if !mif {
		t.Fatal("expected MISSING_IN_FINERACT for GL repayment with no Fineract postings")
	}
}

func amountsEqualTest(a, b float64) bool {
	const eps = 0.01
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff < eps
}

func TestGLTrnCodeExclusion(t *testing.T) {
	batchID := uuid.New()
	d := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e1", AccountCode: "acc", ReferenceID: "r1", Amount: 100,
			Currency: "ETB", PostingDate: d, ValueDate: d, TrnCode: "APF",
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "e2", AccountCode: "acc", ReferenceID: "r2", Amount: 100,
			Currency: "ETB", PostingDate: d, ValueDate: d, TrnCode: "ANP",
		}),
	}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "1", ClientID: "1", TransactionID: "tx1", Amount: 100,
		TransactionDate: d, LoanDisbursementDate: disb, GLAccountMapping: "acc",
	})}

	result, err := recon.NewEngine(recon.Config{
		Exclusions: models.ReconExclusions{IncludedGLTrnCodes: []string{"ANP"}},
	}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if result.GLExcludedByTrnCode["APF"] != 1 {
		t.Fatalf("expected 1 APF row excluded, got %+v", result.GLExcludedByTrnCode)
	}
	for _, f := range result.Flags {
		t.Fatalf("expected no flags when ANP matches Fineract, got %+v", f)
	}
}

func TestExcludedReconPeriodInformational(t *testing.T) {
	batchID := uuid.New()
	d := time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC)
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: "acc", ReferenceID: "r1", Amount: 500,
		Currency: "ETB", PostingDate: d, ValueDate: d, TrnCode: "ANP",
	})}
	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "1", ClientID: "1", TransactionID: "tx1", Amount: 100,
		TransactionDate: d, LoanDisbursementDate: disb, GLAccountMapping: "acc",
	})}

	result, err := recon.NewEngine(recon.Config{
		Exclusions: models.ReconExclusions{
			ExcludedReconPeriods: []models.ExcludedReconPeriod{
				{From: "2024-12-31", To: "2024-12-31", Reason: "year-end"},
			},
		},
	}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Flags) != 1 {
		t.Fatalf("expected 1 flag, got %d", len(result.Flags))
	}
	if result.Flags[0].Status != models.FlagInformational {
		t.Fatalf("expected INFORMATIONAL status, got %s", result.Flags[0].Status)
	}
	ev := decodeEvidence(t, result.Flags[0].EvidenceJSON)
	if ev["excluded_recon_period"] != true {
		t.Fatalf("expected excluded_recon_period in evidence, got %+v", ev)
	}
}

func TestLoanLevelDateMismatch(t *testing.T) {
	// Mirrors loan 3065: two 2,000 payments in GL and Fineract, but one GL
	// posting date differs from Fineract. Loan totals match; expect DAY_DRIFT
	// instead of offsetting missing flags.
	batchID := uuid.New()
	account := "0000413420101"
	disb := time.Date(2025, 7, 4, 0, 0, 0, 0, time.UTC)
	glMar27 := time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC)
	glApr30 := time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC)
	finApr30 := time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "Daily_Transaction", AccountCode: account, ReferenceID: "005ASPF260860001",
			Amount: 2000, Currency: "ETB", PostingDate: glMar27, ValueDate: glMar27,
		}),
		mustRow(models.SourceGL, models.GLTransaction{
			EntryID: "Daily_Transaction", AccountCode: account, ReferenceID: "005ASPF261200001",
			Amount: 2000, Currency: "ETB", PostingDate: glApr30, ValueDate: glApr30,
		}),
	}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "3065", ClientID: "5857", TransactionID: "48649", Amount: 2000,
			TransactionDate: finApr30, LoanDisbursementDate: disb, GLAccountMapping: account, TotalPayable: 38376.65,
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "3065", ClientID: "5857", TransactionID: "46322", Amount: 2000,
			TransactionDate: finApr30, LoanDisbursementDate: disb, GLAccountMapping: account, TotalPayable: 38376.65,
		}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}).
		Run(batchID, glRows, finRows, time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInFineract || f.IssueCode == models.IssueMissingInGL {
			t.Fatalf("expected no missing flags when loan totals match, got %+v", f)
		}
	}

	var drift *models.ReconFlag
	for i := range result.Flags {
		if result.Flags[i].IssueCode == models.IssueDayDrift {
			drift = &result.Flags[i]
			break
		}
	}
	if drift == nil {
		t.Fatal("expected DAY_DRIFT flag for date-mismatched payment")
	}
	ev := decodeEvidence(t, drift.EvidenceJSON)
	if ev["matching_basis"] != "loan_level_amount" {
		t.Fatalf("expected loan_level_amount matching, got %v", ev["matching_basis"])
	}
	if ev["loan_id"] != "3065" {
		t.Fatalf("expected loan_id 3065, got %v", ev["loan_id"])
	}
	if ev["gl_posting_date"] != "2026-03-27" || ev["fineract_tx_date"] != "2026-04-30" {
		t.Fatalf("unexpected dates in evidence: %+v", ev)
	}
}

func TestEngineFingerprintStableAcrossElapsedTime(t *testing.T) {
	batchID := uuid.New()
	account := "0062638920101"
	disb := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	txDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)

	finRows := []models.ReconBatchRow{mustRow(models.SourceFineract, models.FineractTransaction{
		LoanID: "9440", ClientID: "100", TransactionID: "tx-migl", Amount: 500,
		TransactionDate: txDate, LoanDisbursementDate: disb, GLAccountMapping: account,
	})}

	engine := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48})
	t0 := time.Date(2024, 12, 5, 12, 0, 0, 0, time.UTC)
	t72 := t0.Add(72 * time.Hour)

	result1, err := engine.Run(batchID, nil, finRows, t0)
	if err != nil {
		t.Fatal(err)
	}
	result2, err := engine.Run(batchID, nil, finRows, t72)
	if err != nil {
		t.Fatal(err)
	}

	fp1 := fingerprintSet(recon.AssignFlagFingerprints(result1.Flags))
	for _, f := range recon.AssignFlagFingerprints(result2.Flags) {
		if f.IssueCode != models.IssueMissingInGL {
			continue
		}
		if _, ok := fp1[f.Fingerprint]; !ok {
			t.Fatalf("MISSING_IN_GL fingerprint changed across reruns with no new data: status %s evidence keys changed", f.Status)
		}
	}
}

func TestDuplicateReferenceCandidatesSkipExactMatch(t *testing.T) {
	batchID := uuid.New()
	glDate := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	account := "0000004420101"
	ref := "dup-ref"

	glRows := []models.ReconBatchRow{mustRow(models.SourceGL, models.GLTransaction{
		EntryID: "e1", AccountCode: account, ReferenceID: ref,
		Amount: 500, Currency: "ETB", PostingDate: glDate, ValueDate: glDate,
	})}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "267", ClientID: "82", TransactionID: ref, TransactionType: "REPAYMENT",
			Amount: 500, TransactionDate: glDate, LoanDisbursementDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			GLAccountMapping: account,
		}),
		mustRow(models.SourceFineract, models.FineractTransaction{
			LoanID: "268", ClientID: "83", TransactionID: ref, TransactionType: "REPAYMENT",
			Amount: 500, TransactionDate: glDate, LoanDisbursementDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			GLAccountMapping: account,
		}),
	}

	result, err := recon.NewEngine(recon.Config{}).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueDayDrift && derefStr(f.GLReference) == ref {
			t.Fatalf("ambiguous duplicate reference should not exact-match, got DAY_DRIFT %+v", f)
		}
	}
}

func TestLoanLevelAmbiguousAmountPairingManualReview(t *testing.T) {
	batchID := uuid.New()
	account := "0000413420101"
	disb := time.Date(2025, 7, 4, 0, 0, 0, 0, time.UTC)
	d1 := time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC)

	glRows := []models.ReconBatchRow{
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "g1", AccountCode: account, ReferenceID: "r1", Amount: 1, PostingDate: d1, ValueDate: d1}),
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "g2", AccountCode: account, ReferenceID: "r2", Amount: 2, PostingDate: d1, ValueDate: d1}),
		mustRow(models.SourceGL, models.GLTransaction{EntryID: "g3", AccountCode: account, ReferenceID: "r3", Amount: 2, PostingDate: d2, ValueDate: d2}),
	}
	finRows := []models.ReconBatchRow{
		mustRow(models.SourceFineract, models.FineractTransaction{LoanID: "3065", ClientID: "5857", TransactionID: "f1", Amount: 1, TransactionDate: d2, LoanDisbursementDate: disb, GLAccountMapping: account, TotalPayable: 38376.65}),
		mustRow(models.SourceFineract, models.FineractTransaction{LoanID: "3065", ClientID: "5857", TransactionID: "f2", Amount: 1, TransactionDate: d2, LoanDisbursementDate: disb, GLAccountMapping: account, TotalPayable: 38376.65}),
		mustRow(models.SourceFineract, models.FineractTransaction{LoanID: "3065", ClientID: "5857", TransactionID: "f3", Amount: 3, TransactionDate: d2, LoanDisbursementDate: disb, GLAccountMapping: account, TotalPayable: 38376.65}),
	}

	result, err := recon.NewEngine(recon.Config{DayDriftToleranceDays: 1}).Run(batchID, glRows, finRows, time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueMissingInFineract || f.IssueCode == models.IssueMissingInGL {
			t.Fatalf("expected manual review instead of offsetting missing flags, got %+v", f)
		}
	}
	var manual bool
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueNeedsManualReview {
			manual = true
		}
	}
	if !manual {
		t.Fatal("expected needs_manual_review for ambiguous duplicate-amount pairing")
	}
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func fingerprintSet(flags []models.ReconFlag) map[string]struct{} {
	set := make(map[string]struct{}, len(flags))
	for _, f := range flags {
		set[f.Fingerprint] = struct{}{}
	}
	return set
}

func decodeEvidence(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func mustRow(source models.RowSource, v any) models.ReconBatchRow {
	b, _ := json.Marshal(v)
	return models.ReconBatchRow{Source: source, NormalizedRow: b}
}
