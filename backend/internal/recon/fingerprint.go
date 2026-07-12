package recon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/kifiya/recon/internal/models"
)

// identityFields lists, per issue code, the evidence keys that define a flag's
// stable identity. Everything else in EvidenceJSON (age_hours, transaction_standing,
// daily totals, candidate_loans, payments, etc.) is descriptive/derived and MUST be
// free to change between runs without creating a new flag.
var identityFields = map[string][]string{
	models.IssueDayDrift:               {"matching_basis", "reference_id", "transaction_id", "loan_id", "account_code"},
	models.IssueMissingInFineract:      {"matching_basis", "reference_id", "loan_id", "account_code", "posting_date"},
	models.IssueMissingInGL:            {"matching_basis", "reference_id", "loan_id", "account_code", "transaction_date"},
	models.IssueUnassociatedGLAccount:  {"account_code", "reference_id"},
	models.IssueOverpayment:            {"loan_id", "transaction_id", "overpaid_amount"},
	models.IssueMissingInLedger:        {"loan_id", "reference_id", "transaction_id"},
	models.IssueOrphanInLedger:         {"loan_id", "reference_id"},
	models.IssueOrphanInFineract:       {"loan_id", "transaction_id"},
	models.IssueOrphanInGL:             {"account_code", "reference_id"},
	models.IssueThreeWayAmountMismatch: {"loan_id", "reference_id", "transaction_id"},
	models.IssueDuplicateActiveLoan:    {"client_id", "loan_a", "loan_b"},
	models.IssueErroneousReopen:        {"client_id", "loan_id"},
	models.IssueNeedsManualReview:      {"client_id", "loan_id", "matching_basis"},
}

// FlagFingerprint returns a stable identity for upserting recon flags.
func FlagFingerprint(f models.ReconFlag) string {
	parts := map[string]string{"issue": f.IssueCode}
	if f.GLReference != nil {
		parts["gl_ref"] = *f.GLReference
	}
	if f.FineractReference != nil {
		parts["fin_ref"] = *f.FineractReference
	}
	if f.Amount != nil {
		parts["amount"] = fmt.Sprintf("%.2f", *f.Amount)
	}

	var ev map[string]any
	_ = json.Unmarshal(f.EvidenceJSON, &ev)

	allowed, ok := identityFields[f.IssueCode]
	if !ok {
		return hashParts(parts)
	}
	for _, k := range allowed {
		if v, ok := ev[k]; ok {
			parts["ev:"+k] = stableString(v)
		}
	}
	return hashParts(parts)
}

// stableString renders an evidence value deterministically. Sorts arrays (in case
// upstream evidence construction iterated a map) and formats floats at fixed
// precision so accumulated float noise cannot fork a fingerprint.
func stableString(v any) string {
	switch t := v.(type) {
	case float64:
		return fmt.Sprintf("%.2f", t)
	case []any:
		items := make([]string, len(t))
		for i, e := range t {
			items[i] = stableString(e)
		}
		sort.Strings(items)
		return fmt.Sprint(items)
	default:
		return fmt.Sprint(v)
	}
}

// AssignFlagFingerprints sets Fingerprint on each flag before persistence.
func AssignFlagFingerprints(flags []models.ReconFlag) []models.ReconFlag {
	out := make([]models.ReconFlag, len(flags))
	for i, f := range flags {
		f.Fingerprint = FlagFingerprint(f)
		out[i] = f
	}
	return out
}

func hashParts(parts map[string]string) string {
	keys := make([]string, 0, len(parts))
	for k := range parts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	canonical := make(map[string]string, len(parts))
	for _, k := range keys {
		canonical[k] = parts[k]
	}
	b, _ := json.Marshal(canonical)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}
