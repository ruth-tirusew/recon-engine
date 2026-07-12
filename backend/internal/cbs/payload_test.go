package cbs_test

import (
	"encoding/json"
	"testing"

	"github.com/kifiya/recon/internal/cbs"
	"github.com/kifiya/recon/internal/models"
)

func TestBuildReconciliationPayload(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"loan_id": "267",
		"event_date": "2024-12-04T19:36:00Z",
	})
	flag := &models.ReconFlag{
		IssueCode:    models.IssueMissingInFineract,
		EvidenceJSON: ev,
	}
	raw, actionType, err := cbs.BuildPayloadForFlag(flag)
	if err != nil {
		t.Fatal(err)
	}
	if actionType != "cbs_mq_reconciliation" {
		t.Fatalf("expected cbs_mq_reconciliation, got %s", actionType)
	}
	var ap cbs.ActionPayload
	if err := json.Unmarshal(raw, &ap); err != nil {
		t.Fatal(err)
	}
	if ap.Envelope.Queue != cbs.QueueReconciliation {
		t.Fatalf("unexpected queue %s", ap.Envelope.Queue)
	}
	if ap.Envelope.Headers["procedure"] != cbs.ProcedureOldTransactionReconciliation {
		t.Fatalf("unexpected procedure")
	}
}

func TestBuildRevertTransferPayload(t *testing.T) {
	amt := 1000.0
	ev, _ := json.Marshal(map[string]any{
		"loan_id": "267",
		"account_code": "0000004420101",
		"overpaid_amount": 1000.0,
	})
	flag := &models.ReconFlag{
		IssueCode:    models.IssueOverpayment,
		Amount:       &amt,
		EvidenceJSON: ev,
	}
	raw, actionType, err := cbs.BuildPayloadForFlag(flag)
	if err != nil {
		t.Fatal(err)
	}
	if actionType != "cbs_mq_revert_transfer" {
		t.Fatalf("expected cbs_mq_revert_transfer, got %s", actionType)
	}
	var ap cbs.ActionPayload
	_ = json.Unmarshal(raw, &ap)
	if ap.Envelope.Headers["procedure"] != cbs.ProcedureRevertTransfer {
		t.Fatalf("unexpected procedure")
	}
}
