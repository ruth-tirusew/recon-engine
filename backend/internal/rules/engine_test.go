package rules_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/rules"
)

func flagWith(amount float64, evidence map[string]any) models.ReconFlag {
	ev, _ := json.Marshal(evidence)
	return models.ReconFlag{Amount: &amount, EvidenceJSON: ev}
}

func conds(c ...rules.Condition) json.RawMessage {
	b, _ := json.Marshal(c)
	return b
}

func TestMatchesConditions(t *testing.T) {
	f := flagWith(500, map[string]any{"drift_days": 2, "daily_difference": 12.5})
	cases := []struct {
		name string
		c    json.RawMessage
		want bool
	}{
		{"no conditions", json.RawMessage("[]"), true},
		{"amount", conds(rules.Condition{Field: "amount", Operator: "gte", Value: 500}), true},
		{"evidence field", conds(rules.Condition{Field: "drift_days", Operator: "lte", Value: 2}), true},
		{"arbitrary evidence field", conds(rules.Condition{Field: "daily_difference", Operator: "lt", Value: 10}), false},
		{"all must hold", conds(
			rules.Condition{Field: "amount", Operator: "lt", Value: 1000},
			rules.Condition{Field: "drift_days", Operator: "gt", Value: 5},
		), false},
		{"missing field never matches", conds(rules.Condition{Field: "gap_days", Operator: "lt", Value: 5}), false},
		{"unknown operator never matches", conds(rules.Condition{Field: "amount", Operator: "between", Value: 1}), false},
	}
	for _, tc := range cases {
		if got := rules.MatchesConditions(f, tc.c); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestValidate(t *testing.T) {
	rule := &models.AutomationRule{
		Name:       "  Small drifts ",
		IssueType:  models.IssueDayDrift,
		ActionType: "adjust_date",
		Conditions: conds(rules.Condition{Field: "drift_days", Operator: "lte", Value: 1}),
	}
	if err := rules.Validate(rule); err != nil {
		t.Fatal(err)
	}
	if rule.Name != "Small drifts" || rule.RequiresApproval {
		t.Fatalf("unexpected normalized rule: %+v", rule)
	}

	gl := &models.AutomationRule{Name: "r", IssueType: models.IssueMissingInGL, ActionType: "reverse_transaction"}
	if err := rules.Validate(gl); err != nil {
		t.Fatal(err)
	}
	if !gl.RequiresApproval {
		t.Fatal("MISSING_IN_GL rules must always require approval")
	}
	if string(gl.Conditions) != "[]" {
		t.Fatalf("expected empty conditions list, got %s", gl.Conditions)
	}

	bad := []struct {
		rule models.AutomationRule
		want string
	}{
		{models.AutomationRule{IssueType: models.IssueDayDrift, ActionType: "adjust_date"}, "name"},
		{models.AutomationRule{Name: "r", IssueType: "NOPE", ActionType: "adjust_date"}, "issue type"},
		{models.AutomationRule{Name: "r", IssueType: models.IssueDayDrift, ActionType: "close_loan"}, "not valid"},
		{models.AutomationRule{Name: "r", IssueType: models.IssueDayDrift, ActionType: "adjust_date",
			Conditions: conds(rules.Condition{Field: "Drift Days", Operator: "lt"})}, "invalid field"},
		{models.AutomationRule{Name: "r", IssueType: models.IssueDayDrift, ActionType: "adjust_date",
			Conditions: conds(rules.Condition{Field: "drift_days", Operator: "~"})}, "invalid operator"},
	}
	for _, tc := range bad {
		r := tc.rule
		if err := rules.Validate(&r); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("expected error containing %q, got %v", tc.want, err)
		}
	}
}

func TestDefaultRulesAreValid(t *testing.T) {
	for _, r := range rules.DefaultRules() {
		r := r
		if err := rules.Validate(&r); err != nil {
			t.Errorf("default rule %q invalid: %v", r.Name, err)
		}
	}
}
