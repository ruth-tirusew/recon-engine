package ingestion

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kifiya/recon/internal/models"
)

// FieldSpec describes one canonical field a source's normalizer consumes.
// The UI renders mapping forms from these specs.
type FieldSpec struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Required    bool   `json:"required"`
	Description string `json:"description,omitempty"`
}

// SourceSchema lists the canonical fields a source's normalizer consumes.
type SourceSchema struct {
	Source models.RowSource `json:"source"`
	Label  string           `json:"label"`
	Fields []FieldSpec      `json:"fields"`
}

// builtinColumns are the export layouts the engine shipped with. They seed
// the editable "Built-in" mappings and back uploads that pick auto-detect.
var builtinColumns = map[models.RowSource]map[string]models.HeaderList{
	models.SourceGL: {
		"reference_id": {"reference_id", "Transaction Ref No"},
		"account_code": {"account_code", "Debit Account"},
		"amount":       {"amount"},
		"posting_date": {"posting_date", "Transaction Date"},
		"entry_id":     {"entry_id", "ID", "Source File"},
		"currency":     {"currency"},
		"value_date":   {"value_date"},
		"trn_code":     {"trn_code", "Trn Code"},
		"narration":    {"narration"},
	},
	models.SourceFineract: {
		"loan_id":                {"loan_id"},
		"client_id":              {"client_id"},
		"total_payable":          {"total_payable", "Total Payable"},
		"loan_disbursement_date": {"loan_disbursement_date", "Disbursement Date", "Loan Disbursement Date", "disbursement_date"},
		"gl_account_mapping":     {"gl_account_mapping", "Debit Account", "CBS Debit Accounts", "CBS Debit Account"},
		"transaction_id":         {"transaction_id"},
		"transaction_type":       {"transaction_type"},
		"amount":                 {"amount"},
		"transaction_date":       {"transaction_date", "Transaction Date"},
		"reversed":               {"reversed", "Manually Reversed", "manuallyReversed", "manually_reversed", "is_reversed", "Is Reversed"},
	},
	models.SourceLedger: {
		"reference_id":  {"reference_id", "referenceId"},
		"loan_id":       {"loan_id"},
		"debit_account": {"debit_account", "debitAccount"},
		"amount":        {"amount"},
		"type":          {"type"},
		"created_at":    {"created_at", "createdAt"},
		"ledger_row_id": {"ledger_row_id", "_id"},
		"successful":    {"successful"},
	},
}

// BuiltinMapping returns the shipped layout for a source as a mapping.
func BuiltinMapping(source models.RowSource) *models.ColumnMapping {
	schema, ok := SchemaFor(source)
	if !ok {
		return nil
	}
	cols := make(map[string]models.HeaderList, len(builtinColumns[source]))
	for k, v := range builtinColumns[source] {
		cols[k] = append(models.HeaderList(nil), v...)
	}
	return &models.ColumnMapping{
		Name:     "Built-in " + schema.Label,
		Source:   source,
		Columns:  cols,
		Defaults: map[string]string{},
	}
}

// BuiltinMappings returns the shipped layout for every source, for seeding.
func BuiltinMappings() []models.ColumnMapping {
	var out []models.ColumnMapping
	for _, sc := range Schemas() {
		out = append(out, *BuiltinMapping(sc.Source))
	}
	return out
}

var schemas = map[models.RowSource]SourceSchema{
	models.SourceGL: {
		Source: models.SourceGL,
		Label:  "GL",
		Fields: []FieldSpec{
			{Key: "reference_id", Label: "Reference ID", Required: true, Description: "Core-banking transaction reference; its embedded Julian date overrides posting_date when present"},
			{Key: "account_code", Label: "Account code", Required: true, Description: "Numeric account, left-padded to 13 digits"},
			{Key: "amount", Label: "Amount", Required: true},
			{Key: "posting_date", Label: "Posting date", Required: true},
			{Key: "entry_id", Label: "Entry ID", Required: true, Description: "Unique row identifier"},
			{Key: "currency", Label: "Currency", Description: "Defaults to ETB"},
			{Key: "value_date", Label: "Value date", Description: "Defaults to posting date"},
			{Key: "trn_code", Label: "Transaction code"},
			{Key: "narration", Label: "Narration"},
		},
	},
	models.SourceFineract: {
		Source: models.SourceFineract,
		Label:  "Fineract",
		Fields: []FieldSpec{
			{Key: "loan_id", Label: "Loan ID", Required: true},
			{Key: "client_id", Label: "Client ID", Required: true},
			{Key: "total_payable", Label: "Total payable", Required: true, Description: "Full loan-cycle payable; must be identical on every row of a loan"},
			{Key: "loan_disbursement_date", Label: "Disbursement date", Required: true},
			{Key: "gl_account_mapping", Label: "GL account", Required: true, Description: "Account the repayment is debited from"},
			{Key: "transaction_id", Label: "Transaction ID"},
			{Key: "transaction_type", Label: "Transaction type", Description: "Defaults to REPAYMENT"},
			{Key: "amount", Label: "Amount", Description: "One repayment; leave empty for loans without repayments"},
			{Key: "transaction_date", Label: "Transaction date"},
			{Key: "reversed", Label: "Reversed flag", Description: "true/yes/1 excludes the row from totals"},
		},
	},
	models.SourceLedger: {
		Source: models.SourceLedger,
		Label:  "Ledger",
		Fields: []FieldSpec{
			{Key: "reference_id", Label: "Reference ID", Required: true, Description: "Portions sharing a reference are grouped into one repayment"},
			{Key: "loan_id", Label: "Loan ID", Required: true},
			{Key: "debit_account", Label: "Debit account", Required: true},
			{Key: "amount", Label: "Amount", Required: true},
			{Key: "type", Label: "Portion type", Required: true, Description: "PRINCIPAL, INTEREST, PENALTY or FEE"},
			{Key: "created_at", Label: "Created at", Required: true},
			{Key: "ledger_row_id", Label: "Ledger row ID"},
			{Key: "successful", Label: "Successful flag", Description: "Only rows with true are reconciled"},
		},
	},
}

// Schemas returns every source schema in a stable order.
func Schemas() []SourceSchema {
	out := make([]SourceSchema, 0, len(schemas))
	for _, s := range schemas {
		out = append(out, s)
	}
	order := map[models.RowSource]int{models.SourceGL: 0, models.SourceFineract: 1, models.SourceLedger: 2}
	sort.Slice(out, func(i, j int) bool { return order[out[i].Source] < order[out[j].Source] })
	return out
}

func SchemaFor(source models.RowSource) (SourceSchema, bool) {
	s, ok := schemas[source]
	return s, ok
}

func (s SourceSchema) field(key string) (FieldSpec, bool) {
	for _, f := range s.Fields {
		if f.Key == key {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// ValidateMapping checks a user mapping against the source schema: fields
// must exist, and every required field needs a column or a default.
func ValidateMapping(m *models.ColumnMapping) error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("name is required")
	}
	schema, ok := SchemaFor(m.Source)
	if !ok {
		return fmt.Errorf("unknown source %q", m.Source)
	}
	m.Columns = trimHeaders(m.Columns)
	m.Defaults = trimEmpty(m.Defaults)
	for key := range m.Columns {
		if _, ok := schema.field(key); !ok {
			return fmt.Errorf("unknown %s field %q", schema.Label, key)
		}
	}
	for key := range m.Defaults {
		if _, ok := schema.field(key); !ok {
			return fmt.Errorf("unknown %s field %q", schema.Label, key)
		}
	}
	var missing []string
	for _, f := range schema.Fields {
		if f.Required && len(m.Columns[f.Key]) == 0 && m.Defaults[f.Key] == "" {
			missing = append(missing, f.Key)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("required fields need a column or default: %s", strings.Join(missing, ", "))
	}
	return nil
}

func trimEmpty(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	return out
}

func trimHeaders(in map[string]models.HeaderList) map[string]models.HeaderList {
	out := make(map[string]models.HeaderList, len(in))
	for k, headers := range in {
		var kept models.HeaderList
		for _, h := range headers {
			if h = strings.TrimSpace(h); h != "" {
				kept = append(kept, h)
			}
		}
		if len(kept) > 0 {
			out[k] = kept
		}
	}
	return out
}

// columnPlan is the resolved field -> column-index candidates for one file.
type columnPlan struct {
	candidates map[string][]int
	defaults   map[string]string
}

func normalizeHeader(h string) string {
	return strings.ToLower(strings.TrimSpace(h))
}

// resolveColumns builds the column plan for a header row. A nil mapping
// uses the built-in layout. Absent optional columns are skipped; absent
// required ones fail the file.
func resolveColumns(schema SourceSchema, header []string, mapping *models.ColumnMapping) (*columnPlan, []models.ValidationError) {
	if mapping == nil {
		mapping = BuiltinMapping(schema.Source)
	}
	positions := make(map[string][]int)
	for i, h := range header {
		key := normalizeHeader(h)
		positions[key] = append(positions[key], i)
	}

	plan := &columnPlan{candidates: make(map[string][]int), defaults: map[string]string{}}
	for k, v := range mapping.Defaults {
		plan.defaults[k] = v
	}
	var missing, expected []string
	for _, f := range schema.Fields {
		names := mapping.Columns[f.Key]
		if len(names) == 0 {
			names = models.HeaderList{f.Key}
		}
		for _, n := range names {
			plan.candidates[f.Key] = append(plan.candidates[f.Key], positions[normalizeHeader(n)]...)
		}
		if f.Required && len(plan.candidates[f.Key]) == 0 && plan.defaults[f.Key] == "" {
			missing = append(missing, f.Key)
			expected = append(expected, fmt.Sprintf("%s=%q", f.Key, strings.Join(names, " | ")))
		}
	}
	if len(missing) > 0 {
		msg := fmt.Sprintf("missing required columns: %s (mapping %q expects %s)", strings.Join(missing, ", "), mapping.Name, strings.Join(expected, ", "))
		return nil, []models.ValidationError{{Row: 0, Message: msg}}
	}
	return plan, nil
}

// row extracts canonical field values from a record.
func (p *columnPlan) row(record []string) map[string]string {
	out := make(map[string]string, len(p.candidates))
	for field, idxs := range p.candidates {
		for _, idx := range idxs {
			if idx < len(record) {
				if v := strings.TrimSpace(record[idx]); v != "" {
					out[field] = v
					break
				}
			}
		}
	}
	for field, v := range p.defaults {
		if out[field] == "" {
			out[field] = v
		}
	}
	return out
}
