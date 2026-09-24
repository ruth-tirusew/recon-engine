package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type BatchStatus string

const (
	BatchPending       BatchStatus = "pending"
	BatchValidating    BatchStatus = "validating"
	BatchValidated     BatchStatus = "validated"
	BatchReconRunning  BatchStatus = "recon_running"
	BatchReconComplete BatchStatus = "recon_complete"
	BatchFailed        BatchStatus = "failed"
	BatchFinalized     BatchStatus = "finalized"
)

type RowSource string

const (
	SourceGL        RowSource = "GL"
	SourceFineract  RowSource = "FINERACT"
	SourceLedger    RowSource = "LEDGER"
)

type FlagStatus string

const (
	FlagOpen              FlagStatus = "OPEN"
	FlagResolved          FlagStatus = "RESOLVED"
	FlagAwaitingGLPosting FlagStatus = "AWAITING_GL_POSTING"
	FlagSuperseded        FlagStatus = "SUPERSEDED"
	FlagInformational     FlagStatus = "INFORMATIONAL"
)

func IsUnresolvedFlagStatus(status FlagStatus) bool {
	return status == FlagOpen || status == FlagAwaitingGLPosting
}

func IsActionableFlagStatus(status FlagStatus) bool {
	return status == FlagOpen || status == FlagAwaitingGLPosting
}

// StatusPreservedOnReconUpsert reports whether an existing flag status must survive
// a reconciliation re-run upsert (fixes applied, superseded findings, etc.).
func StatusPreservedOnReconUpsert(status FlagStatus) bool {
	switch status {
	case FlagResolved, FlagSuperseded, FlagInformational:
		return true
	default:
		return false
	}
}

type AuthMode string

const (
	AuthBasic          AuthMode = "BASIC"
	AuthOAuth2Keycloak AuthMode = "OAUTH2_KEYCLOAK"
)

type ActionStatus string

const (
	ActionProposed  ActionStatus = "proposed"
	ActionApproved  ActionStatus = "approved"
	ActionRejected  ActionStatus = "rejected"
	ActionExecuted  ActionStatus = "executed"
	ActionFailed    ActionStatus = "failed"
	ActionDryRun    ActionStatus = "dry_run"
	ActionExecuting ActionStatus = "executing"
	ActionUnknown   ActionStatus = "unknown"
)

type RunType string

const (
	RunTypeRecon          RunType = "recon"
	RunTypeLoanIntegrity  RunType = "loan_integrity"
	RunTypeDryRun         RunType = "dry_run"
	RunTypeExecute        RunType = "execute"
	RunTypeExport         RunType = "export"
	RunTypeFinalize       RunType = "finalize"
	RunTypeThreeWayRecon  RunType = "three_way_recon"
)

type RunStatus string

const (
	RunStatusRunning   RunStatus = "running"
	RunStatusCompleted RunStatus = "completed"
	RunStatusFailed    RunStatus = "failed"
	RunStatusPartial   RunStatus = "partial"
)

type AttemptStatus string

const (
	AttemptRunning  AttemptStatus = "running"
	AttemptExecuted AttemptStatus = "executed"
	AttemptFailed   AttemptStatus = "failed"
	AttemptUnknown  AttemptStatus = "unknown"
	AttemptSkipped  AttemptStatus = "skipped"
)

// Recon issue codes managed by transaction recon runs.
var ReconEngineIssueCodes = []string{
	IssueDayDrift,
	IssueMissingInFineract,
	IssueMissingInGL,
	IssueOverpayment,
	IssueUnassociatedGLAccount,
}

// ThreeWayIssueCodes are managed by the ledger triangulation pass.
var ThreeWayIssueCodes = []string{
	IssueMissingInLedger,
	IssueOrphanInLedger,
	IssueOrphanInFineract,
	IssueOrphanInGL,
	IssueThreeWayAmountMismatch,
}

// Recon issue codes managed by loan integrity runs.
var LoanIntegrityIssueCodes = []string{
	IssueDuplicateActiveLoan,
	IssueErroneousReopen,
	IssueNeedsManualReview,
}

// Issue codes
const (
	IssueDayDrift              = "DAY_DRIFT"
	IssueMissingInFineract     = "MISSING_IN_FINERACT"
	IssueMissingInGL           = "MISSING_IN_GL"
	IssueDuplicateActiveLoan   = "DUPLICATE_ACTIVE_LOAN"
	IssueErroneousReopen       = "ERRONEOUS_REOPEN"
	IssueNeedsManualReview     = "needs_manual_review"
	IssueGenuineSequential     = "genuine_sequential_loans"
	IssueUnassociatedGLAccount = "UNASSOCIATED_GL_ACCOUNT"
	IssueOverpayment           = "OVERPAYMENT"
	IssueMissingInLedger       = "MISSING_IN_LEDGER"
	IssueOrphanInLedger        = "ORPHAN_IN_LEDGER"
	IssueOrphanInFineract      = "ORPHAN_IN_FINERACT"
	IssueOrphanInGL            = "ORPHAN_IN_GL"
	IssueThreeWayAmountMismatch = "THREE_WAY_AMOUNT_MISMATCH"
)

type GLTransaction struct {
	EntryID     string    `json:"entry_id"`
	AccountCode string    `json:"account_code"`
	ReferenceID string    `json:"reference_id"`
	Amount      float64   `json:"amount"`
	Currency    string    `json:"currency"`
	PostingDate time.Time `json:"posting_date"`
	ValueDate   time.Time `json:"value_date"`
	TrnCode     string    `json:"trn_code,omitempty"`
	Narration   string    `json:"narration,omitempty"`
}

type FineractTransaction struct {
	LoanID            string    `json:"loan_id"`
	ClientID          string    `json:"client_id"`
	TransactionID     string    `json:"transaction_id"`
	TransactionType   string    `json:"transaction_type"`
	Amount            float64   `json:"amount"`
	TotalPayable      float64   `json:"total_payable"`
	TransactionDate   time.Time `json:"transaction_date"`
	LoanDisbursementDate time.Time `json:"loan_disbursement_date"`
	GLAccountMapping  string    `json:"gl_account_mapping"`
	// Reversed marks transactions Fineract reports as reversed or
	// manuallyReversed. Such rows must not count toward repayment totals: GL
	// never books reversed repayments, so counting them produces false
	// MISSING_IN_GL flags and inflated MISSING_IN_FINERACT totals.
	Reversed bool `json:"reversed"`
}

// HasRepayment reports whether the row represents an actual Fineract repayment
// posting (as opposed to loan metadata with no repayments yet).
func (f FineractTransaction) HasRepayment() bool {
	const eps = 0.01
	// Reversed transactions are not live repayments — exclude them so they
	// never contribute to reconciliation aggregates.
	if f.Reversed {
		return false
	}
	if f.Amount <= eps {
		return false
	}
	if f.TransactionID != "" {
		return true
	}
	switch f.TransactionType {
	case "REPAYMENT", "Repayment", "repayment", "REPAY", "repay", "CREDIT", "credit":
		return true
	default:
		return false
	}
}

// LedgerRepaymentPortion is one PRINCIPAL/INTEREST/PENALTY row from the CBS Mongo export.
type LedgerRepaymentPortion struct {
	LedgerRowID  string    `json:"ledger_row_id"`
	ReferenceID  string    `json:"reference_id"`
	LoanID       string    `json:"loan_id"`
	DebitAccount string    `json:"debit_account"`
	Amount       float64   `json:"amount"`
	Type         string    `json:"type"`
	EventDate    time.Time `json:"event_date"`
	Successful   bool      `json:"successful"`
}

// LedgerRepaymentEvent groups ledger portions by reference_id into one repayment.
type LedgerRepaymentEvent struct {
	ReferenceID  string    `json:"reference_id"`
	LoanID       string    `json:"loan_id"`
	DebitAccount string    `json:"debit_account"`
	EventDate    time.Time `json:"event_date"`
	TotalAmount  float64   `json:"total_amount"`
	Principal    float64   `json:"principal"`
	Interest     float64   `json:"interest"`
	Penalty      float64   `json:"penalty"`
	LedgerRowIDs []string  `json:"ledger_row_ids"`
}

type ConnectionProfile struct {
	ID                         uuid.UUID       `json:"id"`
	Name                       string          `json:"name"`
	BaseURL                    string          `json:"base_url"`
	AuthMode                   AuthMode        `json:"auth_mode"`
	FineractTenantID           string          `json:"fineract_tenant_id"`
	GLPostingLagThresholdHours int             `json:"gl_posting_lag_threshold_hours"`
	DayDriftToleranceDays      int             `json:"day_drift_tolerance_days"`
	ReconExclusions            ReconExclusions `json:"recon_exclusions"`
	CreatedAt                  time.Time       `json:"created_at"`
	UpdatedAt                  time.Time       `json:"updated_at"`
}

type BasicCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type OAuth2Credentials struct {
	TokenURL     string `json:"token_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	Realm        string `json:"realm"`
}

type ReconBatch struct {
	ID                  uuid.UUID       `json:"id"`
	UploadedAt          time.Time       `json:"uploaded_at"`
	GLFileRef           *string         `json:"gl_file_ref,omitempty"`
	FineractFileRef     *string         `json:"fineract_file_ref,omitempty"`
	LedgerFileRef       *string         `json:"ledger_file_ref,omitempty"`
	Status              BatchStatus     `json:"status"`
	ErrorReport         json.RawMessage `json:"error_report,omitempty"`
	ConnectionProfileID *uuid.UUID      `json:"connection_profile_id,omitempty"`
	// MappingIDs records the column mapping used per source (keyed by
	// RowSource); absent sources were auto-detected.
	MappingIDs map[RowSource]uuid.UUID `json:"mapping_ids,omitempty"`
	CreatedAt  time.Time               `json:"created_at"`
	UpdatedAt  time.Time               `json:"updated_at"`
}

type ReconBatchRow struct {
	ID            uuid.UUID       `json:"id"`
	BatchID       uuid.UUID       `json:"batch_id"`
	Source        RowSource       `json:"source"`
	RowNumber     int             `json:"row_number"`
	RawRow        json.RawMessage `json:"raw_row"`
	NormalizedRow json.RawMessage `json:"normalized_row"`
	CreatedAt     time.Time       `json:"created_at"`
}

type ReconFlag struct {
	ID                uuid.UUID       `json:"id"`
	BatchID           uuid.UUID       `json:"batch_id"`
	IssueCode         string          `json:"issue_code"`
	Fingerprint       string          `json:"fingerprint,omitempty"`
	Severity          string          `json:"severity"`
	EvidenceJSON      json.RawMessage `json:"evidence_json"`
	Status            FlagStatus      `json:"status"`
	Amount            *float64        `json:"amount,omitempty"`
	GLReference       *string         `json:"gl_reference,omitempty"`
	FineractReference *string         `json:"fineract_reference,omitempty"`
	RunID             *uuid.UUID      `json:"run_id,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	ResolvedAt        *time.Time      `json:"resolved_at,omitempty"`
}

type ReconAction struct {
	ID               uuid.UUID       `json:"id"`
	FlagID           uuid.UUID       `json:"flag_id"`
	ActionType       string          `json:"action_type"`
	IdempotencyKey   string          `json:"idempotency_key,omitempty"`
	PayloadJSON      json.RawMessage `json:"payload_json"`
	RequiresApproval bool            `json:"requires_approval"`
	Status           ActionStatus    `json:"status"`
	ApprovedBy       *string         `json:"approved_by,omitempty"`
	ApprovedAt       *time.Time      `json:"approved_at,omitempty"`
	FineractResponse json.RawMessage `json:"fineract_response,omitempty"`
	ExecutedAt       *time.Time      `json:"executed_at,omitempty"`
	RunID            *uuid.UUID      `json:"run_id,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

type ReconExport struct {
	ID          uuid.UUID  `json:"id"`
	BatchID     uuid.UUID  `json:"batch_id"`
	FileRef     string     `json:"file_ref"`
	ExportType  string     `json:"export_type,omitempty"`
	ScopeKey    string     `json:"scope_key,omitempty"`
	ContentHash string     `json:"content_hash,omitempty"`
	RunID       *uuid.UUID `json:"run_id,omitempty"`
	GeneratedAt time.Time  `json:"generated_at"`
}

type ReconRun struct {
	ID           uuid.UUID       `json:"id"`
	BatchID      uuid.UUID       `json:"batch_id"`
	RunType      RunType         `json:"run_type"`
	Status       RunStatus       `json:"status"`
	StartedAt    time.Time       `json:"started_at"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	Counts       json.RawMessage `json:"counts,omitempty"`
	ErrorSummary *string         `json:"error_summary,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

type ActionAttempt struct {
	ID             uuid.UUID       `json:"id"`
	ActionID       uuid.UUID       `json:"action_id"`
	ExecutionRunID uuid.UUID       `json:"execution_run_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Status         AttemptStatus   `json:"status"`
	RequestPayload json.RawMessage `json:"request_payload,omitempty"`
	ResponseBody   json.RawMessage `json:"response_body,omitempty"`
	ErrorMessage   *string         `json:"error_message,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	FinishedAt     *time.Time      `json:"finished_at,omitempty"`
}

type PositionDaily struct {
	ID            uuid.UUID `json:"id"`
	SnapshotDate  time.Time `json:"snapshot_date"`
	IssueCode     string    `json:"issue_code"`
	OpenCount     int       `json:"open_count"`
	OpenValue     float64   `json:"open_value"`
	ResolvedCount int       `json:"resolved_count"`
	ResolvedValue float64   `json:"resolved_value"`
	CreatedAt     time.Time `json:"created_at"`
}

type AutomationRule struct {
	ID               uuid.UUID       `json:"id"`
	Name             string          `json:"name"`
	IssueType        string          `json:"issue_type"`
	Conditions       json.RawMessage `json:"conditions"`
	ActionType       string          `json:"action_type"`
	RequiresApproval bool            `json:"requires_approval"`
	Enabled          bool            `json:"enabled"`
	CreatedAt        time.Time       `json:"created_at"`
}

type LoanTimeline struct {
	ID           uuid.UUID       `json:"id"`
	BatchID      uuid.UUID       `json:"batch_id"`
	ClientID     string          `json:"client_id"`
	LoanID       string          `json:"loan_id"`
	StatusEvents json.RawMessage `json:"status_events"`
	CreatedAt    time.Time       `json:"created_at"`
}

type LoanStatusEvent struct {
	Status    string    `json:"status"`
	EventDate time.Time `json:"event_date"`
	Notes     string    `json:"notes,omitempty"`
}

type ValidationError struct {
	Row     int    `json:"row"`
	Column  string `json:"column,omitempty"`
	Message string `json:"message"`
}

type VarianceBreakdown struct {
	MissingInFineract float64 `json:"missing_in_fineract"`
	MissingInGL       float64 `json:"missing_in_gl"`
	Overpayment       float64 `json:"overpayment"`
	NetVariance       float64 `json:"net_variance"`
}

type InformationalSummary struct {
	Count                   int            `json:"count"`
	Value                   float64        `json:"value"`
	KnownUnreliableDayCount int            `json:"known_unreliable_day_count"`
	KnownUnreliableDayValue float64        `json:"known_unreliable_day_value"`
	GLExcludedRowCount      int            `json:"gl_excluded_row_count"`
	GLExcludedByTrnCode     map[string]int `json:"gl_excluded_by_trn_code,omitempty"`
}

type BatchSummary struct {
	BatchID                    uuid.UUID              `json:"batch_id"`
	Status                     BatchStatus            `json:"status"`
	TotalFlags                 int                    `json:"total_flags"`
	ByIssueType                map[string]IssueCounts `json:"by_issue_type"`
	OpenCount                  int                    `json:"open_count"`
	ResolvedCount              int                    `json:"resolved_count"`
	InformationalCount         int                    `json:"informational_count"`
	InformationalValue         float64                `json:"informational_value"`
	NetVariance                float64                `json:"net_variance"`
	TotalOverpaidAmount        float64                `json:"total_overpaid_amount"`
	VarianceBreakdown          VarianceBreakdown      `json:"variance_breakdown"`
	UnassociatedAccountCount   int                    `json:"unassociated_account_count"`
	UnassociatedAccountValue   float64                `json:"unassociated_account_value"`
	Informational              InformationalSummary   `json:"informational"`
}

type BatchListFilter struct {
	Status         *BatchStatus
	ProfileID      *uuid.UUID
	UploadedAfter  *time.Time
	UploadedBefore *time.Time
}

type IssueCounts struct {
	Total    int     `json:"total"`
	Open     int     `json:"open"`
	Resolved int     `json:"resolved"`
	Value    float64 `json:"value"`
}

type AgingBucket struct {
	Bucket    string  `json:"bucket"`
	Count     int     `json:"count"`
	Value     float64 `json:"value"`
	IssueCode string  `json:"issue_code,omitempty"`
}

type CumulativePosition struct {
	IssueCode string  `json:"issue_code"`
	OpenCount int     `json:"open_count"`
	OpenValue float64 `json:"open_value"`
	OldestDays int    `json:"oldest_days"`
}

// ColumnMapping tells the ingestion parser which CSV header feeds each
// canonical field for a source, so new export formats can be onboarded from
// the UI instead of by adding parser aliases.
type ColumnMapping struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Source RowSource `json:"source"`
	// Columns maps canonical field -> CSV header alternatives (matched
	// case-insensitively; per row the first non-empty cell wins). Unmapped
	// fields fall back to a header named exactly like the field.
	Columns map[string]HeaderList `json:"columns"`
	// Defaults supplies a constant value for a field when its cell is empty
	// or the file has no column for it.
	Defaults  map[string]string `json:"defaults"`
	IsDefault bool              `json:"is_default"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// HeaderList is an ordered list of alternative CSV headers for one field. It
// also decodes from a single JSON string.
type HeaderList []string

func (h *HeaderList) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*h = HeaderList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*h = many
	return nil
}
