package actions

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/fineract"
	"github.com/kifiya/recon/internal/models"
)

func TestActionIdempotencyKeyStable(t *testing.T) {
	flagID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	payload, _ := json.Marshal(fineract.ActionPayload{
		LoanID:  "L-1",
		Command: "undo",
		DryRun:  true,
		Body:    map[string]string{"note": "test"},
	})

	k1 := ActionIdempotencyKey(flagID, "reverse_transaction", payload)
	k2 := ActionIdempotencyKey(flagID, "reverse_transaction", payload)
	if k1 != k2 {
		t.Fatalf("expected stable key, got %s vs %s", k1, k2)
	}
}

func TestActionIdempotencyKeyIgnoresDryRunFalse(t *testing.T) {
	flagID := uuid.New()
	dryPayload, _ := json.Marshal(fineract.ActionPayload{DryRun: true, Command: "close", LoanID: "L-1"})
	livePayload, _ := json.Marshal(fineract.ActionPayload{DryRun: false, Command: "close", LoanID: "L-1"})

	if ActionIdempotencyKey(flagID, "close_loan", dryPayload) != ActionIdempotencyKey(flagID, "close_loan", livePayload) {
		t.Fatal("expected dry_run flag to be normalized in idempotency key")
	}
}

func TestAttemptIdempotencyKeyStable(t *testing.T) {
	actionID := uuid.New()
	payload := json.RawMessage(`{"loan_id":"L-1","command":"undo"}`)
	k1 := AttemptIdempotencyKey(actionID, payload)
	k2 := AttemptIdempotencyKey(actionID, payload)
	if k1 != k2 {
		t.Fatalf("expected stable attempt key, got %s vs %s", k1, k2)
	}
}

func TestIsActionable(t *testing.T) {
	if !isActionable(models.ActionDryRun) {
		t.Fatal("dry_run should be actionable")
	}
	if isActionable(models.ActionExecuted) {
		t.Fatal("executed should not be actionable")
	}
	if isActionable(models.ActionFailed) {
		t.Fatal("failed should not be actionable via propose reuse path")
	}
}
