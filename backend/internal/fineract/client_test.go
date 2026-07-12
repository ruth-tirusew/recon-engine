package fineract_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kifiya/recon/internal/fineract"
	"github.com/kifiya/recon/internal/models"
)

func TestRequiresApproval(t *testing.T) {
	if !fineract.RequiresApproval(models.IssueMissingInGL) {
		t.Error("MISSING_IN_GL should require approval")
	}
	if !fineract.RequiresApproval(models.IssueMissingInFineract) {
		t.Error("MISSING_IN_FINERACT should require approval")
	}
	if fineract.RequiresApproval(models.IssueDayDrift) {
		t.Error("DAY_DRIFT should not always require approval")
	}
}

func TestBuildReversalPayload(t *testing.T) {
	ev, _ := json.Marshal(map[string]string{
		"loan_id": "267", "transaction_id": "238", "transaction_date": "2026-06-19",
	})
	p, err := fineract.BuildReversalPayload(ev)
	if err != nil {
		t.Fatal(err)
	}
	if p.LoanID != "267" || p.TransactionID != "238" || p.Command != "adjust" {
		t.Fatalf("unexpected payload: %+v", p)
	}
	body, ok := p.Body.(map[string]string)
	if !ok {
		t.Fatalf("expected map body, got %T", p.Body)
	}
	if body["transactionDate"] != "2026-06-19" || body["transactionAmount"] != "0" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if !p.DryRun {
		t.Error("expected dry run default")
	}
}

func TestBuildReversalPayloadsFromTransactionIDs(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"loan_id":                  "8457",
		"transaction_date":         "2026-06-19",
		"fineract_transaction_ids": []string{"59080", "59082", "59079", "59081"},
	})
	payloads, err := fineract.BuildReversalPayloads(ev)
	if err != nil {
		t.Fatal(err)
	}
	if len(payloads) != 4 {
		t.Fatalf("expected 4 payloads, got %d", len(payloads))
	}
	if payloads[0].TransactionID != "59080" || payloads[3].TransactionID != "59081" {
		t.Fatalf("unexpected transaction ids: %+v", payloads)
	}
}

func TestBuildReversalPayloadMissingTransactionID(t *testing.T) {
	ev, _ := json.Marshal(map[string]string{"loan_id": "267"})
	if _, err := fineract.BuildReversalPayload(ev); err == nil {
		t.Fatal("expected error for missing transaction id")
	}
}

func TestBuildDayDriftAdjustPayload(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"loan_id":          "4620",
		"transaction_id":   "49632",
		"gl_posting_date":  "2026-02-23",
		"amount":           750.0,
		"reference_id":     "075ASPF260540001",
	})
	amount := 750.0
	p, err := fineract.BuildDayDriftAdjustPayload(ev, &amount, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.LoanID != "4620" || p.TransactionID != "49632" || p.Command != "adjust" {
		t.Fatalf("unexpected payload: %+v", p)
	}
	body, ok := p.Body.(map[string]string)
	if !ok {
		t.Fatalf("expected map body, got %T", p.Body)
	}
	if body["transactionDate"] != "2026-02-23" || body["transactionAmount"] != "750" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if !strings.Contains(body["note"], "075ASPF260540001") {
		t.Fatalf("expected GL ref in note, got %q", body["note"])
	}
}

func TestBuildDayDriftAdjustPayloadFineractReferenceFallback(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"loan_id":                  "4620",
		"gl_posting_date":          "2026-02-23",
		"fineract_transaction_ids": []string{"49632"},
		"amount":                   750.0,
	})
	ref := "49632"
	p, err := fineract.BuildDayDriftAdjustPayload(ev, nil, &ref)
	if err != nil {
		t.Fatal(err)
	}
	if p.TransactionID != "49632" {
		t.Fatalf("expected transaction id from fineract_transaction_ids, got %+v", p)
	}
}

func TestBuildDayDriftAdjustPayloadMissingTransactionID(t *testing.T) {
	ev, _ := json.Marshal(map[string]string{
		"loan_id": "4620", "gl_posting_date": "2026-02-23", "amount": "750",
	})
	if _, err := fineract.BuildDayDriftAdjustPayload(ev, nil, nil); err == nil {
		t.Fatal("expected error for missing transaction id")
	}
}

func TestBuildRecordTransactionPayload(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"loan_id":            "267",
		"assignment_status":  "assigned",
		"posting_date":       "2024-12-04",
		"daily_difference":   909.0,
		"reference_id":       "GL-123",
	})
	amount := 909.0
	p, err := fineract.BuildRecordTransactionPayload(ev, &amount)
	if err != nil {
		t.Fatal(err)
	}
	if p.LoanID != "267" || p.Command != "repayment" {
		t.Fatalf("unexpected payload: %+v", p)
	}
	body, ok := p.Body.(map[string]string)
	if !ok {
		t.Fatalf("expected map body, got %T", p.Body)
	}
	if body["transactionDate"] != "2024-12-04" || body["transactionAmount"] != "909" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if !strings.Contains(body["note"], "GL-123") {
		t.Fatalf("expected GL ref in note, got %q", body["note"])
	}
}

func TestBuildRecordTransactionPayloadAmbiguous(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"assignment_status": "ambiguous",
		"loan_id":           "267",
		"amount":            100.0,
	})
	if _, err := fineract.BuildRecordTransactionPayload(ev, nil); err == nil {
		t.Fatal("expected error for ambiguous assignment")
	}
}

func TestBuildRecordTransactionPayloadPossibleLoan(t *testing.T) {
	ev, _ := json.Marshal(map[string]any{
		"assignment_status": "unassigned",
		"possible_loan_id":  "8457",
		"posting_date":      "2026-06-19",
		"amount":            500.0,
	})
	p, err := fineract.BuildRecordTransactionPayload(ev, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.LoanID != "8457" {
		t.Fatalf("expected possible_loan_id, got %+v", p)
	}
}
