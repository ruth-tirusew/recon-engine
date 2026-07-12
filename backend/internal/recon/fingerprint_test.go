package recon

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

func TestFlagFingerprintStableForSameFlag(t *testing.T) {
	batchID := uuid.New()
	amount := 100.0
	flag := models.ReconFlag{
		BatchID:           batchID,
		IssueCode:         models.IssueDayDrift,
		Severity:          "medium",
		Status:            models.FlagOpen,
		Amount:            &amount,
		GLReference:       strPtr("REF-1"),
		FineractReference: strPtr("TX-1"),
		EvidenceJSON: mustJSON(map[string]any{
			"reason":           "posting date differs beyond tolerance",
			"gl_posting_date":    "2024-01-01",
			"fineract_tx_date":   "2024-01-03",
			"transaction_id":     "TX-1",
			"loan_id":            "L-1",
		}),
	}

	fp1 := FlagFingerprint(flag)
	fp2 := FlagFingerprint(flag)
	if fp1 != fp2 {
		t.Fatalf("expected stable fingerprint, got %s vs %s", fp1, fp2)
	}
	if fp1 == "" {
		t.Fatal("expected non-empty fingerprint")
	}
}

func TestFlagFingerprintChangesWhenEvidenceChanges(t *testing.T) {
	batchID := uuid.New()
	base := models.ReconFlag{
		BatchID:      batchID,
		IssueCode:    models.IssueMissingInFineract,
		Severity:     "high",
		Status:       models.FlagOpen,
		EvidenceJSON: mustJSON(map[string]any{"reference_id": "A", "amount": 10}),
	}
	other := base
	other.EvidenceJSON = mustJSON(map[string]any{"reference_id": "B", "amount": 10})

	if FlagFingerprint(base) == FlagFingerprint(other) {
		t.Fatal("expected different fingerprints for different evidence")
	}
}

func TestAssignFlagFingerprints(t *testing.T) {
	flags := AssignFlagFingerprints([]models.ReconFlag{
		{IssueCode: models.IssueMissingInGL, EvidenceJSON: json.RawMessage(`{"transaction_id":"1"}`)},
	})
	if flags[0].Fingerprint == "" {
		t.Fatal("expected fingerprint assigned")
	}
}

func TestFlagFingerprintIgnoresTimeVaryingEvidence(t *testing.T) {
	amount := 500.0
	finRef := "tx-1"
	base := models.ReconFlag{
		IssueCode:         models.IssueMissingInGL,
		Severity:          "high",
		Status:            models.FlagOpen,
		Amount:            &amount,
		FineractReference: &finRef,
		EvidenceJSON: mustJSON(map[string]any{
			"matching_basis":           "customer_loan_date_total",
			"account_code":             "0062638920101",
			"transaction_date":         "2024-12-04",
			"loan_id":                  "9440",
			"age_hours":                12.5,
			"transaction_standing":     "awaiting_gl_posting",
			"daily_fineract_total":     500.0,
			"daily_gl_total":           0.0,
			"daily_difference":         500.0,
			"fineract_transaction_ids": []string{"tx-1"},
		}),
	}
	aged := base
	aged.Status = models.FlagOpen
	aged.EvidenceJSON = mustJSON(map[string]any{
		"matching_basis":           "customer_loan_date_total",
		"account_code":             "0062638920101",
		"transaction_date":         "2024-12-04",
		"loan_id":                  "9440",
		"age_hours":                96.0,
		"transaction_standing":     "confirmed_break",
		"reversal_eligible":        true,
		"daily_fineract_total":     500.0,
		"daily_gl_total":           0.0,
		"daily_difference":         500.0,
		"fineract_transaction_ids": []string{"tx-1"},
	})

	if FlagFingerprint(base) != FlagFingerprint(aged) {
		t.Fatal("expected stable fingerprint when only time-varying evidence changes")
	}
}

func TestFlagFingerprintStableAcrossEvidenceArrayOrder(t *testing.T) {
	amount := 100.0
	a := models.ReconFlag{
		IssueCode: models.IssueMissingInFineract,
		Amount:    &amount,
		EvidenceJSON: mustJSON(map[string]any{
			"matching_basis": "customer_loan_date_total",
			"account_code":   "acc-1",
			"posting_date":   "2024-01-01",
			"loan_id":        "L-1",
			"matched_gl_entries": []map[string]any{
				{"reference_id": "r1", "amount": 100.0},
				{"reference_id": "r2", "amount": 50.0},
			},
		}),
	}
	b := a
	b.EvidenceJSON = mustJSON(map[string]any{
		"matching_basis": "customer_loan_date_total",
		"account_code":   "acc-1",
		"posting_date":   "2024-01-01",
		"loan_id":        "L-1",
		"matched_gl_entries": []map[string]any{
			{"reference_id": "r2", "amount": 50.0},
			{"reference_id": "r1", "amount": 100.0},
		},
	})

	if FlagFingerprint(a) != FlagFingerprint(b) {
		t.Fatal("array order in non-identity evidence must not change fingerprint")
	}
}
