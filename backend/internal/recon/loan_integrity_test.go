package recon_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/recon"
)

func TestClassifyDuplicateActiveLoans(t *testing.T) {
	batchID := uuid.New()
	closed := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	opened := time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)

	eventsA, _ := json.Marshal([]models.LoanStatusEvent{
		{Status: "disbursed", EventDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)},
		{Status: "closed", EventDate: closed},
	})
	eventsB, _ := json.Marshal([]models.LoanStatusEvent{
		{Status: "disbursed", EventDate: opened},
	})

	timelines := []models.LoanTimeline{
		{BatchID: batchID, ClientID: "82", LoanID: "100", StatusEvents: eventsA},
		{BatchID: batchID, ClientID: "82", LoanID: "200", StatusEvents: eventsB},
	}

	flags := recon.ClassifyLoanIntegrity(batchID, timelines)
	if len(flags) != 1 {
		t.Fatalf("expected 1 flag, got %d", len(flags))
	}
	if flags[0].IssueCode != models.IssueDuplicateActiveLoan {
		t.Fatalf("expected DUPLICATE_ACTIVE_LOAN, got %s", flags[0].IssueCode)
	}
}

func TestTransactionDerivedIntegrityDowngraded(t *testing.T) {
	batchID := uuid.New()
	closed := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	opened := time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)

	finRows := []models.ReconBatchRow{
		mustIntegrityRow(models.FineractTransaction{
			LoanID: "100", ClientID: "82", TransactionID: "t1", TransactionType: "CLOSE",
			Amount: 1, TransactionDate: closed, LoanDisbursementDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			GLAccountMapping: "acc1",
		}),
		mustIntegrityRow(models.FineractTransaction{
			LoanID: "200", ClientID: "82", TransactionID: "t2", TransactionType: "DISBURSEMENT",
			Amount: 1000, TransactionDate: opened, LoanDisbursementDate: opened,
			GLAccountMapping: "acc2",
		}),
	}

	timelines := recon.BuildTimelinesFromTransactions(batchID, finRows)
	flags := recon.ClassifyLoanIntegrity(batchID, timelines)
	for _, f := range flags {
		if f.IssueCode == models.IssueDuplicateActiveLoan {
			t.Fatalf("transaction-derived duplicate loan should be downgraded, got %+v", f)
		}
	}
}

func mustIntegrityRow(f models.FineractTransaction) models.ReconBatchRow {
	b, _ := json.Marshal(f)
	return models.ReconBatchRow{Source: models.SourceFineract, NormalizedRow: b}
}
