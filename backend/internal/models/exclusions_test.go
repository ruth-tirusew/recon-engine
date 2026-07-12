package models

import (
	"testing"
	"time"
)

func TestGLTrnCodeAllowlist(t *testing.T) {
	e := ReconExclusions{IncludedGLTrnCodes: []string{"ANP"}}
	if !e.GLTrnCodeInScope("ANP") {
		t.Fatal("expected ANP in scope")
	}
	if e.GLTrnCodeInScope("APF") {
		t.Fatal("expected APF out of scope")
	}
}

func TestGLTrnCodeBlocklist(t *testing.T) {
	e := ReconExclusions{ExcludedGLTrnCodes: []string{"APF", "ADJ"}}
	if !e.GLTrnCodeInScope("ANP") {
		t.Fatal("expected ANP in scope")
	}
	if e.GLTrnCodeInScope("APF") {
		t.Fatal("expected APF out of scope")
	}
}

func TestExcludedReconPeriodRange(t *testing.T) {
	e := ReconExclusions{
		ExcludedReconPeriods: []ExcludedReconPeriod{
			{From: "2024-12-29", To: "2024-12-31", Reason: "year-end"},
		},
	}
	d := time.Date(2024, 12, 30, 0, 0, 0, 0, time.UTC)
	excluded, reason := e.IsDateExcluded(d)
	if !excluded || reason != "year-end" {
		t.Fatalf("expected excluded with reason, got excluded=%v reason=%q", excluded, reason)
	}
	if excluded, _ := e.IsDateExcluded(time.Date(2024, 12, 28, 0, 0, 0, 0, time.UTC)); excluded {
		t.Fatal("expected 2024-12-28 not excluded")
	}
}
