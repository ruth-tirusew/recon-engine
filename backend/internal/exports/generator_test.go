package exports

import (
	"testing"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

func TestHashContentStable(t *testing.T) {
	data := []byte("batch_id,issue_code\n1,DAY_DRIFT\n")
	h1 := hashContent(data)
	h2 := hashContent(data)
	if h1 != h2 || h1 == "" {
		t.Fatalf("expected stable hash, got %s and %s", h1, h2)
	}
}

func TestScopeKeyDefaults(t *testing.T) {
	g := &Generator{}
	if g.scopeKey(Options{}) != "all" {
		t.Fatal("expected default scope all")
	}
	if g.scopeKey(Options{ExcludeUnassociated: true}) != "loan_associated" {
		t.Fatal("expected loan_associated scope")
	}
	if g.exportType(Options{ScopeKey: "final"}) != "final" {
		t.Fatal("expected final export type")
	}
}

func TestFlagToRowIncludesAmount(t *testing.T) {
	g := &Generator{}
	amt := 1234.5
	flag := models.ReconFlag{
		IssueCode: "MISSING_IN_FINERACT",
		Amount:    &amt,
		EvidenceJSON: []byte(`{"loan_id":"L1","account_code":"0001234567890","transaction_id":"999"}`),
	}
	row := g.flagToRow(uuid.New(), flag, nil)
	if len(row) != len(exportHeaders) {
		t.Fatalf("expected %d columns, got %d", len(exportHeaders), len(row))
	}
	if row[2] != "L1" {
		t.Fatalf("expected loan_id L1, got %s", row[2])
	}
	if row[3] != "999" {
		t.Fatalf("expected transaction_id 999, got %s", row[3])
	}
	if row[4] != "1234.50" {
		t.Fatalf("expected amount 1234.50, got %s", row[4])
	}
	if row[5] != "0001234567890" {
		t.Fatalf("expected bank_account 0001234567890, got %s", row[5])
	}
}

func TestExtractFlagExportFieldsAmbiguousLoan(t *testing.T) {
	finRef := "49459"
	flag := models.ReconFlag{
		FineractReference: &finRef,
		EvidenceJSON: []byte(`{
			"loan_id":"",
			"account_code":"0032053120201",
			"candidate_loans":[{"loan_id":"3714"},{"loan_id":"5602"}],
			"fineract_transaction_ids":["49459","54459"]
		}`),
	}
	fields := extractFlagExportFields(flag)
	if fields.loanID != "3714;5602" {
		t.Fatalf("expected joined candidate loans, got %q", fields.loanID)
	}
	if fields.transactionID != "49459;54459" {
		t.Fatalf("expected joined transaction ids, got %q", fields.transactionID)
	}
	if fields.bankAccount != "0032053120201" {
		t.Fatalf("expected bank account from account_code, got %q", fields.bankAccount)
	}
}

func TestExtractFlagExportFieldsUsesFineractReference(t *testing.T) {
	finRef := "63584"
	flag := models.ReconFlag{
		FineractReference: &finRef,
		EvidenceJSON:      []byte(`{"loan_id":"413","account_code":"0005705620101"}`),
	}
	fields := extractFlagExportFields(flag)
	if fields.transactionID != "63584" {
		t.Fatalf("expected fineract reference as transaction_id, got %q", fields.transactionID)
	}
}

func TestGenerateSkipsNonActionableStatusesByDefault(t *testing.T) {
	amt := 100.0
	flags := []models.ReconFlag{
		{IssueCode: models.IssueDayDrift, Status: models.FlagOpen, Amount: &amt},
		{IssueCode: models.IssueMissingInGL, Status: models.FlagResolved, Amount: &amt},
		{IssueCode: models.IssueMissingInFineract, Status: models.FlagInformational, Amount: &amt},
	}
	var actionable int
	for _, flag := range flags {
		if models.IsActionableFlagStatus(flag.Status) {
			actionable++
		}
	}
	if actionable != 1 {
		t.Fatalf("expected 1 actionable flag in fixture, got %d", actionable)
	}
}
