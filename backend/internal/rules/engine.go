package rules

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type Condition struct {
	Field    string  `json:"field"`
	Operator string  `json:"operator"`
	Value    float64 `json:"value"`
}

type Engine struct {
	store *repository.Store
}

func NewEngine(store *repository.Store) *Engine {
	return &Engine{store: store}
}

type BulkPreview struct {
	RuleID      string             `json:"rule_id"`
	RuleName    string             `json:"rule_name"`
	MatchedFlags []models.ReconFlag `json:"matched_flags"`
	Count       int                `json:"count"`
	RequiresApproval bool          `json:"requires_approval"`
}

func (e *Engine) PreviewBulk(ctx context.Context, ruleID string) (*BulkPreview, error) {
	rules, err := e.store.ListAutomationRules(ctx)
	if err != nil {
		return nil, err
	}
	var rule *models.AutomationRule
	for i := range rules {
		if rules[i].ID.String() == ruleID {
			rule = &rules[i]
			break
		}
	}
	if rule == nil {
		return nil, fmt.Errorf("rule not found")
	}
	if !rule.Enabled {
		return &BulkPreview{RuleID: ruleID, RuleName: rule.Name, RequiresApproval: rule.RequiresApproval}, nil
	}

	flags, err := e.store.ListOpenFlags(ctx)
	if err != nil {
		return nil, err
	}

	var matched []models.ReconFlag
	for _, f := range flags {
		if f.IssueCode != rule.IssueType {
			continue
		}
		if rule.IssueType == models.IssueMissingInGL && f.Status != models.FlagOpen {
			continue
		}
		if e.matchesConditions(f, rule.Conditions) {
			matched = append(matched, f)
		}
	}

	return &BulkPreview{
		RuleID:           ruleID,
		RuleName:         rule.Name,
		MatchedFlags:     matched,
		Count:            len(matched),
		RequiresApproval: rule.RequiresApproval || alwaysRequiresApproval(rule.IssueType),
	}, nil
}

func (e *Engine) matchesConditions(flag models.ReconFlag, conditionsRaw json.RawMessage) bool {
	var conditions []Condition
	if err := json.Unmarshal(conditionsRaw, &conditions); err != nil || len(conditions) == 0 {
		return true
	}

	var ev map[string]any
	_ = json.Unmarshal(flag.EvidenceJSON, &ev)

	for _, c := range conditions {
		switch c.Field {
		case "drift_days":
			drift, _ := ev["drift_days"].(float64)
			if !compare(drift, c.Operator, c.Value) {
				return false
			}
		case "amount":
			if flag.Amount == nil || !compare(*flag.Amount, c.Operator, c.Value) {
				return false
			}
		case "gap_days":
			gap, _ := ev["gap_days"].(float64)
			if !compare(gap, c.Operator, c.Value) {
				return false
			}
		}
	}
	return true
}

func compare(actual float64, op string, expected float64) bool {
	switch op {
	case "lte":
		return actual <= expected
	case "lt":
		return actual < expected
	case "gte":
		return actual >= expected
	case "gt":
		return actual > expected
	case "eq":
		return actual == expected
	default:
		return true
	}
}

func alwaysRequiresApproval(issueType string) bool {
	switch issueType {
	case models.IssueMissingInFineract, models.IssueMissingInGL, models.IssueDuplicateActiveLoan, models.IssueErroneousReopen:
		return true
	default:
		return false
	}
}

func DefaultRules() []models.AutomationRule {
	dayDriftCond, _ := json.Marshal([]Condition{{Field: "drift_days", Operator: "lte", Value: 2}})
	reopenCond, _ := json.Marshal([]Condition{{Field: "gap_days", Operator: "lt", Value: 5}})
	return []models.AutomationRule{
		{
			Name:             "Day drift auto-eligible (≤2 days)",
			IssueType:        models.IssueDayDrift,
			Conditions:       dayDriftCond,
			ActionType:       "adjust_date",
			RequiresApproval: false,
			Enabled:          false,
		},
		{
			Name:             "Erroneous reopen review",
			IssueType:        models.IssueErroneousReopen,
			Conditions:       reopenCond,
			ActionType:       "close_loan",
			RequiresApproval: true,
			Enabled:          false,
		},
		{
			Name:             "Missing in GL reversal",
			IssueType:        models.IssueMissingInGL,
			Conditions:       json.RawMessage("[]"),
			ActionType:       "reverse_transaction",
			RequiresApproval: true,
			Enabled:          false,
		},
		{
			Name:             "Missing in Fineract record",
			IssueType:        models.IssueMissingInFineract,
			Conditions:       json.RawMessage("[]"),
			ActionType:       "record_transaction",
			RequiresApproval: true,
			Enabled:          false,
		},
	}
}
