package recon

import (
	"encoding/json"
	"testing"

	"github.com/kifiya/recon/internal/models"
)

func TestHasThreeWayEvidence(t *testing.T) {
	twoWay, _ := json.Marshal(map[string]any{"loan_id": "9440", "gl_amount": 158000})
	if hasThreeWayEvidence(twoWay) {
		t.Fatal("two-way evidence should not have presence")
	}
	threeWay, _ := json.Marshal(map[string]any{
		"loan_id": "9440",
		"presence": map[string]bool{
			"ledger": true, "fineract": false, "gl": true,
		},
	})
	if !hasThreeWayEvidence(threeWay) {
		t.Fatal("three-way evidence should have presence")
	}
}

func TestSupersedeTwoWayConflicts_skipsThreeWayFlags(t *testing.T) {
	threeWayEvidence, _ := json.Marshal(map[string]any{
		"loan_id":    "9440",
		"gl_amount":  158000,
		"ledger_amount": 158000,
		"presence": map[string]bool{"ledger": true, "fineract": false, "gl": true},
	})
	twoWayEvidence, _ := json.Marshal(map[string]any{
		"loan_id":      "9440",
		"gl_amount":    158000,
		"account_code": "0062638920101",
		"reference_id": "051ASPR260510001",
	})

	threeWay := []models.ReconFlag{{
		IssueCode:    models.IssueMissingInFineract,
		EvidenceJSON: threeWayEvidence,
	}}

	// Simulate existing flags after upsert: three-way flag (must not be superseded) + two-way flag (should be superseded).
	existing := []models.ReconFlag{
		{
			IssueCode:    models.IssueMissingInFineract,
			EvidenceJSON: threeWayEvidence,
			Status:       models.FlagOpen,
		},
		{
			IssueCode:    models.IssueMissingInFineract,
			EvidenceJSON: twoWayEvidence,
			Status:       models.FlagOpen,
		},
	}

	n := countTwoWaySupersedeCandidates(threeWay, existing)
	if n != 1 {
		t.Fatalf("expected 1 two-way supersede candidate, got %d", n)
	}
}

func TestDedupeThreeWayFlags(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{"loan_id": "6641", "amount": 7200.0, "presence": map[string]bool{"ledger": true, "fineract": false, "gl": true}})
	flags := []models.ReconFlag{
		{IssueCode: models.IssueMissingInFineract, EvidenceJSON: ev},
		{IssueCode: models.IssueMissingInFineract, EvidenceJSON: ev},
		{IssueCode: models.IssueMissingInFineract, EvidenceJSON: ev},
	}
	out := dedupeThreeWayFlags(flags)
	if len(out) != 1 {
		t.Fatalf("expected 1 deduped flag, got %d", len(out))
	}
	var parsed map[string]any
	_ = json.Unmarshal(out[0].EvidenceJSON, &parsed)
	dupCount := parsed["duplicate_event_count"]
	if dupCount != float64(3) && dupCount != 3 {
		t.Fatalf("expected duplicate_event_count 3, got %v", dupCount)
	}
}

func TestStatusPreservedOnReconUpsert(t *testing.T) {
	for _, st := range []models.FlagStatus{models.FlagResolved, models.FlagSuperseded, models.FlagInformational} {
		if !models.StatusPreservedOnReconUpsert(st) {
			t.Fatalf("expected %s to be preserved", st)
		}
	}
	if models.StatusPreservedOnReconUpsert(models.FlagOpen) {
		t.Fatal("OPEN should not be preserved")
	}
}

// countTwoWaySupersedeCandidates mirrors supersedeTwoWayConflicts matching without DB writes.
func countTwoWaySupersedeCandidates(threeWay []models.ReconFlag, existing []models.ReconFlag) int {
	n := 0
	for _, tw := range threeWay {
		if tw.IssueCode != models.IssueMissingInLedger && tw.IssueCode != models.IssueMissingInFineract {
			continue
		}
		loanID, amount := loanAmountFromEvidence(tw.EvidenceJSON)
		if loanID == "" {
			continue
		}
		for _, f := range existing {
			if f.IssueCode != models.IssueMissingInFineract {
				continue
			}
			if hasThreeWayEvidence(f.EvidenceJSON) {
				continue
			}
			if models.StatusPreservedOnReconUpsert(f.Status) {
				continue
			}
			if f.Status != models.FlagOpen && f.Status != models.FlagAwaitingGLPosting {
				continue
			}
			fLoan, fAmount := loanAmountFromEvidence(f.EvidenceJSON)
			if fLoan == loanID && amountsClose(fAmount, amount) {
				n++
			}
		}
	}
	return n
}
