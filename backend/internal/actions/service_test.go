package actions

import (
	"encoding/json"
	"testing"

	"github.com/kifiya/recon/internal/models"
)

func TestBuildPayloadForFlag_unassignedMissingInFineract(t *testing.T) {
	svc := &Service{}
	ev, _ := json.Marshal(map[string]any{
		"assignment_status": "unassigned",
		"account_code":      "0062638920101",
		"amount":            12060000.25,
		"posting_date":      "2025-06-22",
		"reference_id":      "001043n253250001",
	})
	flag := &models.ReconFlag{
		IssueCode:    models.IssueMissingInFineract,
		EvidenceJSON: ev,
		Amount:       ptr(12060000.25),
	}
	payload, actionType, err := svc.buildPayloadForFlag(flag)
	if err != nil {
		t.Fatal(err)
	}
	if actionType != "investigate" {
		t.Fatalf("expected investigate, got %s", actionType)
	}
	var p map[string]any
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Fatal(err)
	}
	if p["workflow"] != "missing_in_fineract_unassigned" {
		t.Fatalf("unexpected workflow: %v", p["workflow"])
	}
}

func TestBuildPayloadForFlag_unassociatedGL(t *testing.T) {
	svc := &Service{}
	ev, _ := json.Marshal(map[string]any{
		"account_code": "0062638920101",
		"reason":       "GL account not mapped to any loan in Fineract batch",
	})
	flag := &models.ReconFlag{
		IssueCode:    models.IssueUnassociatedGLAccount,
		EvidenceJSON: ev,
	}
	_, actionType, err := svc.buildPayloadForFlag(flag)
	if err != nil {
		t.Fatal(err)
	}
	if actionType != "investigate" {
		t.Fatalf("expected investigate, got %s", actionType)
	}
}

func ptr(v float64) *float64 { return &v }
