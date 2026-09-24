package rules

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

// Condition compares a numeric flag attribute against a threshold. Field
// "amount" reads the flag amount; any other field reads that key from the
// flag's evidence JSON.
type Condition struct {
	Field    string  `json:"field"`
	Operator string  `json:"operator"`
	Value    float64 `json:"value"`
}

var Operators = []string{"lt", "lte", "gt", "gte", "eq"}

// IssueRuleSpec describes what a rule for an issue type may do and which
// evidence fields are known to be numeric for it.
type IssueRuleSpec struct {
	IssueType       string   `json:"issue_type"`
	ActionTypes     []string `json:"action_types"`
	SuggestedFields []string `json:"suggested_fields"`
	AlwaysApproval  bool     `json:"always_requires_approval"`
}

type Schema struct {
	Operators []string        `json:"operators"`
	Issues    []IssueRuleSpec `json:"issues"`
}

var issueSpecs = []IssueRuleSpec{
	{IssueType: models.IssueDayDrift, ActionTypes: []string{"adjust_date"}, SuggestedFields: []string{"amount", "drift_days", "tolerance_days"}},
	{IssueType: models.IssueMissingInGL, ActionTypes: []string{"reverse_transaction", "cbs_mq_revert_transfer"}, SuggestedFields: []string{"amount", "daily_difference", "age_hours"}},
	{IssueType: models.IssueMissingInFineract, ActionTypes: []string{"record_transaction", "cbs_mq_reconciliation"}, SuggestedFields: []string{"amount", "daily_difference", "daily_gl_total"}},
	{IssueType: models.IssueOverpayment, ActionTypes: []string{"forward_gl_revert", "cbs_mq_revert_transfer"}, SuggestedFields: []string{"amount", "overpaid_amount", "total_payable"}},
	{IssueType: models.IssueDuplicateActiveLoan, ActionTypes: []string{"close_loan"}, SuggestedFields: []string{"amount"}},
	{IssueType: models.IssueErroneousReopen, ActionTypes: []string{"close_loan"}, SuggestedFields: []string{"amount", "gap_days"}},
	{IssueType: models.IssueUnassociatedGLAccount, ActionTypes: []string{"investigate"}, SuggestedFields: []string{"amount"}},
}

func RuleSchema() Schema {
	issues := make([]IssueRuleSpec, len(issueSpecs))
	for i, s := range issueSpecs {
		s.AlwaysApproval = AlwaysRequiresApproval(s.IssueType)
		issues[i] = s
	}
	return Schema{Operators: Operators, Issues: issues}
}

func issueSpec(issueType string) (IssueRuleSpec, bool) {
	for _, s := range issueSpecs {
		if s.IssueType == issueType {
			return s, true
		}
	}
	return IssueRuleSpec{}, false
}

var fieldPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Validate normalizes a rule in place and rejects anything the engine could
// not evaluate. Approval is forced on for issue types that always need it.
func Validate(rule *models.AutomationRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" {
		return fmt.Errorf("name is required")
	}
	spec, ok := issueSpec(rule.IssueType)
	if !ok {
		return fmt.Errorf("unsupported issue type %q", rule.IssueType)
	}
	if !contains(spec.ActionTypes, rule.ActionType) {
		return fmt.Errorf("action %q is not valid for %s (allowed: %s)", rule.ActionType, rule.IssueType, strings.Join(spec.ActionTypes, ", "))
	}

	conditions, err := parseConditions(rule.Conditions)
	if err != nil {
		return err
	}
	for i, c := range conditions {
		if !fieldPattern.MatchString(c.Field) {
			return fmt.Errorf("condition %d: invalid field %q", i+1, c.Field)
		}
		if !contains(Operators, c.Operator) {
			return fmt.Errorf("condition %d: invalid operator %q", i+1, c.Operator)
		}
	}
	rule.Conditions, _ = json.Marshal(conditions)

	if AlwaysRequiresApproval(rule.IssueType) {
		rule.RequiresApproval = true
	}
	return nil
}

func parseConditions(raw json.RawMessage) ([]Condition, error) {
	conditions := []Condition{}
	if len(raw) == 0 || string(raw) == "null" {
		return conditions, nil
	}
	if err := json.Unmarshal(raw, &conditions); err != nil {
		return nil, fmt.Errorf("conditions must be a list of {field, operator, value}: %w", err)
	}
	return conditions, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

type Engine struct {
	store *repository.Store
}

func NewEngine(store *repository.Store) *Engine {
	return &Engine{store: store}
}

type BulkPreview struct {
	RuleID           string             `json:"rule_id"`
	RuleName         string             `json:"rule_name"`
	Enabled          bool               `json:"enabled"`
	MatchedFlags     []models.ReconFlag `json:"matched_flags"`
	Count            int                `json:"count"`
	RequiresApproval bool               `json:"requires_approval"`
}

// PreviewBulk lists open flags the rule would act on. It evaluates disabled
// rules too, so operators can check the blast radius before enabling.
func (e *Engine) PreviewBulk(ctx context.Context, ruleID uuid.UUID) (*BulkPreview, error) {
	rule, err := e.store.GetAutomationRule(ctx, ruleID)
	if err != nil {
		return nil, err
	}

	flags, err := e.store.ListOpenFlags(ctx)
	if err != nil {
		return nil, err
	}

	matched := []models.ReconFlag{}
	for _, f := range flags {
		if f.IssueCode != rule.IssueType {
			continue
		}
		if rule.IssueType == models.IssueMissingInGL && f.Status != models.FlagOpen {
			continue
		}
		if MatchesConditions(f, rule.Conditions) {
			matched = append(matched, f)
		}
	}

	return &BulkPreview{
		RuleID:           rule.ID.String(),
		RuleName:         rule.Name,
		Enabled:          rule.Enabled,
		MatchedFlags:     matched,
		Count:            len(matched),
		RequiresApproval: rule.RequiresApproval || AlwaysRequiresApproval(rule.IssueType),
	}, nil
}

// MatchesConditions reports whether every condition holds for the flag. A
// condition on a field the flag does not carry never matches, so a typo in a
// rule selects nothing rather than everything.
func MatchesConditions(flag models.ReconFlag, conditionsRaw json.RawMessage) bool {
	conditions, err := parseConditions(conditionsRaw)
	if err != nil {
		return false
	}

	var ev map[string]any
	_ = json.Unmarshal(flag.EvidenceJSON, &ev)

	for _, c := range conditions {
		var actual float64
		if c.Field == "amount" && flag.Amount != nil {
			actual = *flag.Amount
		} else if v, ok := ev[c.Field].(float64); ok {
			actual = v
		} else {
			return false
		}
		if !compare(actual, c.Operator, c.Value) {
			return false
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
		return false
	}
}

func AlwaysRequiresApproval(issueType string) bool {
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
