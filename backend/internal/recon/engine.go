package recon

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

type Config struct {
	DayDriftToleranceDays      int
	GLPostingLagThresholdHours int
	Exclusions                 models.ReconExclusions
}

type RunResult struct {
	Flags               []models.ReconFlag
	GLExcludedByTrnCode map[string]int
}

type Engine struct {
	cfg Config
}

func NewEngine(cfg Config) *Engine {
	if cfg.DayDriftToleranceDays <= 0 {
		cfg.DayDriftToleranceDays = 1
	}
	if cfg.GLPostingLagThresholdHours <= 0 {
		cfg.GLPostingLagThresholdHours = 48
	}
	return &Engine{cfg: cfg}
}

type matchKey struct {
	Reference string
	Amount    float64
	Account   string
}

type glEntryRef struct {
	EntryID     string  `json:"entry_id"`
	ReferenceID string  `json:"reference_id"`
	AccountCode string  `json:"account_code"`
	Amount      float64 `json:"amount"`
	PostingDate string  `json:"posting_date"`
}

// acctDateKey groups postings by GL account and calendar date. Because each GL
// account maps to a single customer/loan in practice, this is the customer/date
// aggregate the reconciliation compares: GL may split a repayment across
// principal/interest/fee lines that must sum to one Fineract transaction total.
type acctDateKey struct {
	Account string
	Date    string
}

type glAggGroup struct {
	total   float64
	date    time.Time
	entries []glEntryRef
	indices []int
}

type finAggGroup struct {
	total   float64
	date    time.Time
	loans   map[string]struct{}
	clients map[string]struct{}
	txIDs   []string
}

func (e *Engine) Run(batchID uuid.UUID, glRows, finRows []models.ReconBatchRow, now time.Time) (RunResult, error) {
	glTxns, glExcluded, err := e.filterGLRows(glRows)
	if err != nil {
		return RunResult{}, err
	}
	finTxns, err := parseFinRows(finRows)
	if err != nil {
		return RunResult{}, err
	}

	knownAccounts := make(map[string]struct{})
	refToLoan := make(map[string]string)
	for _, f := range finTxns {
		if f.GLAccountMapping != "" {
			knownAccounts[f.GLAccountMapping] = struct{}{}
		}
		if f.TransactionID != "" && f.LoanID != "" {
			refToLoan[f.TransactionID] = f.LoanID
		}
	}

	finIndex := make(map[matchKey][]models.FineractTransaction)
	for _, f := range finTxns {
		if !f.HasRepayment() {
			continue
		}
		key := matchKey{Reference: f.TransactionID, Amount: f.Amount, Account: f.GLAccountMapping}
		finIndex[key] = append(finIndex[key], f)
	}

	loanPeriodIndex := buildLoanPeriodIndex(finTxns)

	matchedFin := make(map[string]bool)
	matchedGL := make(map[int]bool)
	var flags []models.ReconFlag

	// Pass 1: exact reference-level matching (used when GL references align with
	// Fineract transaction IDs). Harmless when they do not.
	for i, g := range glTxns {
		key := matchKey{Reference: g.ReferenceID, Amount: g.Amount, Account: g.AccountCode}
		candidates := finIndex[key]
		if len(candidates) == 0 {
			key.Reference = g.EntryID
			candidates = finIndex[key]
		}
		if len(candidates) == 0 {
			continue
		}
		var chosen *models.FineractTransaction
		for _, c := range candidates {
			if matchedFin[c.TransactionID] {
				continue
			}
			if chosen != nil {
				chosen = nil
				break
			}
			copy := c
			chosen = &copy
		}
		if chosen == nil {
			continue
		}
		f := *chosen
		matchedFin[f.TransactionID] = true
		matchedGL[i] = true

		driftDays := daysBetween(g.PostingDate, f.TransactionDate)
		if driftDays > e.cfg.DayDriftToleranceDays {
			amt := g.Amount
			flags = append(flags, models.ReconFlag{
				BatchID:           batchID,
				IssueCode:         models.IssueDayDrift,
				Severity:          "medium",
				Status:            models.FlagOpen,
				Amount:            &amt,
				GLReference:       strOrNil(g.ReferenceID),
				FineractReference: strOrNil(f.TransactionID),
				EvidenceJSON: mustJSON(map[string]any{
					"reason":             "posting date differs beyond tolerance",
					"gl_posting_date":    g.PostingDate.Format("2006-01-02"),
					"fineract_tx_date":   f.TransactionDate.Format("2006-01-02"),
					"drift_days":         driftDays,
					"tolerance_days":     e.cfg.DayDriftToleranceDays,
					"reference_id":       g.ReferenceID,
					"transaction_id":     f.TransactionID,
					"loan_id":            f.LoanID,
					"client_id":          f.ClientID,
					"amount":             g.Amount,
					"account_code":       g.AccountCode,
					"gl_account_mapping": f.GLAccountMapping,
				}),
			})
		}
	}

	// Pass 2: unassociated GL accounts. These GL accounts are not mapped to any
	// loan in the Fineract batch; flag once as UNASSOCIATED_GL_ACCOUNT and exclude
	// from the account/date aggregate below.
	for i, g := range glTxns {
		if matchedGL[i] || g.AccountCode == "" {
			continue
		}
		if _, ok := knownAccounts[g.AccountCode]; ok {
			continue
		}
		matchedGL[i] = true
		amt := g.Amount
		evidence := map[string]any{
			"reason":           "GL account not mapped to any loan in Fineract batch",
			"account_code":     g.AccountCode,
			"entry_id":         g.EntryID,
			"reference_id":     g.ReferenceID,
			"amount":           g.Amount,
			"posting_date":     g.PostingDate.Format("2006-01-02"),
			"possible_loan_id": nil,
		}
		if loanID := refToLoan[g.ReferenceID]; loanID != "" {
			evidence["possible_loan_id"] = loanID
		} else if loanID := refToLoan[g.EntryID]; loanID != "" {
			evidence["possible_loan_id"] = loanID
		}
		evidence["cannot_match_until_mapped"] = true
		flags = append(flags, models.ReconFlag{
			BatchID:      batchID,
			IssueCode:    models.IssueUnassociatedGLAccount,
			Severity:     "high",
			Status:       models.FlagOpen,
			Amount:       &amt,
			GLReference:  strOrNil(g.ReferenceID),
			EvidenceJSON: mustJSON(evidence),
		})
	}

	// Build account/date aggregates for the remaining unmatched rows.
	glAgg := make(map[acctDateKey]*glAggGroup)
	for i, g := range glTxns {
		if matchedGL[i] {
			continue
		}
		key := acctDateKey{Account: g.AccountCode, Date: g.PostingDate.Format("2006-01-02")}
		grp := glAgg[key]
		if grp == nil {
			grp = &glAggGroup{date: g.PostingDate}
			glAgg[key] = grp
		}
		grp.total += g.Amount
		grp.indices = append(grp.indices, i)
		grp.entries = append(grp.entries, glEntryRef{
			EntryID:     g.EntryID,
			ReferenceID: g.ReferenceID,
			AccountCode: g.AccountCode,
			Amount:      g.Amount,
			PostingDate: g.PostingDate.Format("2006-01-02"),
		})
	}

	finAgg := make(map[acctDateKey]*finAggGroup)
	for _, f := range finTxns {
		if !f.HasRepayment() {
			continue
		}
		if matchedFin[f.TransactionID] {
			continue
		}
		key := acctDateKey{Account: f.GLAccountMapping, Date: f.TransactionDate.Format("2006-01-02")}
		grp := finAgg[key]
		if grp == nil {
			grp = &finAggGroup{date: f.TransactionDate, loans: map[string]struct{}{}, clients: map[string]struct{}{}}
			finAgg[key] = grp
		}
		grp.total += f.Amount
		grp.loans[f.LoanID] = struct{}{}
		grp.clients[f.ClientID] = struct{}{}
		grp.txIDs = append(grp.txIDs, f.TransactionID)
	}

	consumedFin := make(map[acctDateKey]bool)

	glKeys := sortedAcctDateKeys(glAgg)

	// Pass 3a: exact same-day aggregate matches.
	for _, key := range glKeys {
		grp := glAgg[key]
		if f, ok := finAgg[key]; ok && !consumedFin[key] && amountsEqual(grp.total, f.total) {
			grp.indices = nil // mark matched
			consumedFin[key] = true
		}
	}

	// Pass 3b: day-drift — GL group with no equal same-day Fineract group but an
	// equal-amount group on a nearby date (posting lag).
	searchWindow := e.cfg.DayDriftToleranceDays + 2
	for _, key := range glKeys {
		grp := glAgg[key]
		if grp.indices == nil {
			continue // already matched
		}
		if f, ok := finAgg[key]; ok && !consumedFin[key] && amountsEqual(grp.total, f.total) {
			continue
		}
		matched := false
		for dist := 1; dist <= searchWindow && !matched; dist++ {
			for _, off := range []int{dist, -dist} {
				cand := acctDateKey{Account: key.Account, Date: grp.date.AddDate(0, 0, off).Format("2006-01-02")}
				f, ok := finAgg[cand]
				if !ok || consumedFin[cand] || !amountsEqual(grp.total, f.total) {
					continue
				}
				consumedFin[cand] = true
				grp.indices = nil
				matched = true
				if dist > e.cfg.DayDriftToleranceDays {
					amt := grp.total
					flags = append(flags, models.ReconFlag{
						BatchID:           batchID,
						IssueCode:         models.IssueDayDrift,
						Severity:          "medium",
						Status:            models.FlagOpen,
						Amount:            &amt,
						GLReference:       glRefOf(grp),
						FineractReference: strOrNil(firstStr(f.txIDs)),
						EvidenceJSON: mustJSON(map[string]any{
							"reason":                   "posting date differs beyond tolerance",
							"gl_posting_date":          key.Date,
							"fineract_tx_date":         cand.Date,
							"drift_days":               dist,
							"tolerance_days":           e.cfg.DayDriftToleranceDays,
							"account_code":             key.Account,
							"loan_id":                  soleKey(f.loans),
							"client_id":                soleKey(f.clients),
							"amount":                   grp.total,
							"matching_basis":           "customer_loan_date_total",
							"matched_gl_entries":       grp.entries,
							"fineract_transaction_ids": f.txIDs,
						}),
					})
				}
				break
			}
		}
	}

	// Pass 3d: loan-level amount matching across dates — when unmatched GL and
	// Fineract totals agree for a loan, pair by amount and flag DAY_DRIFT
	// instead of leaving offsetting missing flags.
	flags = append(flags, e.passLoanLevelDateMatch(
		batchID, glTxns, finTxns, matchedGL, matchedFin, glAgg, finAgg, consumedFin, loanPeriodIndex,
	)...)

	// Pass 3c: remaining GL excess -> MISSING_IN_FINERACT.
	for _, key := range glKeys {
		grp := glAgg[key]
		if grp.indices == nil {
			continue // matched
		}
		var finTotal float64
		var finGrp *finAggGroup
		if f, ok := finAgg[key]; ok && !consumedFin[key] {
			finGrp = f
			finTotal = f.total
		}
		diff := grp.total - finTotal
		if diff <= amountEpsilon {
			// GL does not exceed Fineract on this date. Any Fineract excess is
			// handled as MISSING_IN_GL in pass 4, so do not consume the group.
			continue
		}
		// GL exceeds Fineract: the Fineract portion is fully accounted for here.
		if finGrp != nil {
			consumedFin[key] = true
		}

		evidence := map[string]any{
			"reason":               "no matching Fineract transaction",
			"account_code":         key.Account,
			"posting_date":         key.Date,
			"matching_basis":       "customer_loan_date_total",
			"daily_gl_total":       grp.total,
			"daily_fineract_total": finTotal,
			"daily_difference":     diff,
			"matched_gl_entries":   grp.entries,
		}

		if finGrp != nil && len(finGrp.loans) >= 1 {
			// Partial: a Fineract total exists for this account/date but is
			// smaller than GL. Attribute to that loan/client.
			if loan := soleKey(finGrp.loans); loan != "" {
				evidence["loan_id"] = loan
				evidence["assignment_status"] = "assigned"
				evidence["assignment_reason"] = "derived from Fineract postings on same account/date"
			} else {
				evidence["assignment_status"] = "ambiguous"
				evidence["candidate_loans"] = loanCandidates(finGrp)
				evidence["assignment_reason"] = "multiple loans posted to account on date"
			}
			if client := soleKey(finGrp.clients); client != "" {
				evidence["client_id"] = client
			}
		} else {
			// No Fineract on this account/date: best-effort loan attribution
			// from disbursement periods.
			assign := assignLoan(key.Account, grp.date, loanPeriodIndex)
			for k, v := range assignmentEvidence(assign) {
				evidence[k] = v
			}
		}

		amt := diff
		flags = append(flags, models.ReconFlag{
			BatchID:      batchID,
			IssueCode:    models.IssueMissingInFineract,
			Severity:     "high",
			Status:       models.FlagOpen,
			Amount:       &amt,
			GLReference:  glRefOf(grp),
			EvidenceJSON: mustJSON(evidence),
		})
	}

	// Pass 4: remaining Fineract groups not consumed -> MISSING_IN_GL.
	lagDuration := time.Duration(e.cfg.GLPostingLagThresholdHours) * time.Hour
	for _, key := range sortedFinKeys(finAgg) {
		if consumedFin[key] {
			continue
		}
		f := finAgg[key]
		glTotal := 0.0
		if g, ok := glAgg[key]; ok && g.indices != nil {
			// GL exists on same account/date but did not equal Fineract; the GL
			// excess (if any) was already flagged in pass 3c. Net the matched part.
			glTotal = g.total
		}
		diff := f.total - glTotal
		if diff <= amountEpsilon {
			continue
		}

		amt := diff
		age := now.Sub(f.date)
		evidence := map[string]any{
			"reason":                   "no matching GL entry",
			"account_code":             key.Account,
			"transaction_date":         key.Date,
			"loan_id":                  soleKey(f.loans),
			"client_id":                soleKey(f.clients),
			"fineract_transaction_ids": f.txIDs,
			"matching_basis":           "customer_loan_date_total",
			"daily_fineract_total":     f.total,
			"daily_gl_total":           glTotal,
			"daily_difference":         diff,
			"age_hours":                age.Hours(),
			"lag_threshold_hours":      e.cfg.GLPostingLagThresholdHours,
		}
		if len(f.loans) > 1 {
			evidence["candidate_loans"] = loanCandidates(f)
		}

		if age < lagDuration {
			evidence["transaction_standing"] = "awaiting_gl_posting"
			flags = append(flags, models.ReconFlag{
				BatchID:           batchID,
				IssueCode:         models.IssueMissingInGL,
				Severity:          "medium",
				Status:            models.FlagAwaitingGLPosting,
				Amount:            &amt,
				FineractReference: strOrNil(firstStr(f.txIDs)),
				EvidenceJSON:      mustJSON(evidence),
			})
		} else {
			evidence["transaction_standing"] = "confirmed_break"
			evidence["reversal_eligible"] = true
			flags = append(flags, models.ReconFlag{
				BatchID:           batchID,
				IssueCode:         models.IssueMissingInGL,
				Severity:          "high",
				Status:            models.FlagOpen,
				Amount:            &amt,
				FineractReference: strOrNil(firstStr(f.txIDs)),
				EvidenceJSON:      mustJSON(evidence),
			})
		}
	}

	// Pass 5: loan lifecycle overpayment — cumulative payments exceed loan-cycle total_payable.
	mifByLoan := missingInFineractByLoan(flags)
	type loanLifecycle struct {
		paid        float64
		payable     float64
		clientID    string
		bankAccount string
		payments    []map[string]any
		lastTxID    string
	}
	loanTotals := make(map[string]*loanLifecycle)
	for _, f := range finTxns {
		entry := loanTotals[f.LoanID]
		if entry == nil {
			entry = &loanLifecycle{payable: f.TotalPayable, clientID: f.ClientID}
			loanTotals[f.LoanID] = entry
		}
		if entry.bankAccount == "" && f.GLAccountMapping != "" {
			entry.bankAccount = f.GLAccountMapping
		}
		if !f.HasRepayment() {
			continue
		}
		entry.paid += f.Amount
		entry.lastTxID = f.TransactionID
		entry.payments = append(entry.payments, map[string]any{
			"transaction_id": f.TransactionID,
			"amount":         f.Amount,
		})
	}
	mifDropLoans := make(map[string]struct{})
	for loanID, lt := range loanTotals {
		if lt.payable <= amountEpsilon {
			continue
		}
		finOverpaid := lt.paid - lt.payable
		mifAmt := mifByLoan[loanID]

		// When Fineract shows the loan fully paid but GL still has excess
		// repayments (MISSING_IN_FINERACT), that excess is GL overpayment — not
		// a missing Fineract posting to record.
		if amountsEqual(lt.paid, lt.payable) && mifAmt > amountEpsilon {
			mifDropLoans[loanID] = struct{}{}
			amt := mifAmt
			evidence := map[string]any{
				"reason":                             "GL repayments exceed Fineract on fully paid loan",
				"loan_id":                            loanID,
				"client_id":                          lt.clientID,
				"account_code":                       lt.bankAccount,
				"gl_account_mapping":                 lt.bankAccount,
				"total_paid":                         lt.paid,
				"total_payable":                      lt.payable,
				"overpaid_amount":                    mifAmt,
				"gl_excess_amount":                   mifAmt,
				"converted_from_missing_in_fineract": true,
				"transaction_id":                     lt.lastTxID,
				"transaction_ids":                    paymentTxIDs(lt.payments),
				"payments":                           lt.payments,
			}
			glRef := glRefFromMIF(flags, loanID)
			flags = append(flags, models.ReconFlag{
				BatchID:           batchID,
				IssueCode:         models.IssueOverpayment,
				Severity:          "high",
				Status:            models.FlagOpen,
				Amount:            &amt,
				GLReference:       glRef,
				FineractReference: strOrNil(lt.lastTxID),
				EvidenceJSON:      mustJSON(evidence),
			})
			continue
		}

		if finOverpaid <= amountEpsilon {
			continue
		}
		if mifAmt > amountEpsilon {
			// Fineract already overpaid; linked GL excess is covered by the
			// overpayment workflow — do not also leave MISSING_IN_FINERACT open.
			mifDropLoans[loanID] = struct{}{}
		}
		amt := finOverpaid
		evidence := map[string]any{
			"reason":                     "cumulative loan payments exceed total_payable",
			"loan_id":                    loanID,
			"client_id":                  lt.clientID,
			"account_code":               lt.bankAccount,
			"gl_account_mapping":         lt.bankAccount,
			"total_paid":                 lt.paid,
			"total_payable":              lt.payable,
			"overpaid_amount":            finOverpaid,
			"transaction_id":             lt.lastTxID,
			"transaction_ids":            paymentTxIDs(lt.payments),
			"payments":                   lt.payments,
			"linked_missing_in_fineract": mifAmt > amountEpsilon,
			"missing_in_fineract_amount": mifAmt,
		}
		flags = append(flags, models.ReconFlag{
			BatchID:           batchID,
			IssueCode:         models.IssueOverpayment,
			Severity:          "high",
			Status:            models.FlagOpen,
			Amount:            &amt,
			FineractReference: strOrNil(lt.lastTxID),
			EvidenceJSON:      mustJSON(evidence),
		})
	}
	if len(mifDropLoans) > 0 {
		flags = dropMissingInFineractForLoans(flags, mifDropLoans)
	}

	e.applyInformationalExclusions(flags)

	return RunResult{
		Flags:               flags,
		GLExcludedByTrnCode: glExcluded,
	}, nil
}

func missingInFineractByLoan(flags []models.ReconFlag) map[string]float64 {
	out := make(map[string]float64)
	for _, flag := range flags {
		if flag.IssueCode != models.IssueMissingInFineract {
			continue
		}
		loanID := loanIDFromEvidence(flag.EvidenceJSON)
		if loanID == "" {
			continue
		}
		if flag.Amount != nil {
			out[loanID] += *flag.Amount
		}
	}
	return out
}

func loanIDFromEvidence(raw json.RawMessage) string {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return ""
	}
	loanID, _ := ev["loan_id"].(string)
	return loanID
}

func glRefFromMIF(flags []models.ReconFlag, loanID string) *string {
	for _, flag := range flags {
		if flag.IssueCode != models.IssueMissingInFineract {
			continue
		}
		if loanIDFromEvidence(flag.EvidenceJSON) != loanID {
			continue
		}
		if flag.GLReference != nil && *flag.GLReference != "" {
			return flag.GLReference
		}
	}
	return nil
}

func dropMissingInFineractForLoans(flags []models.ReconFlag, loans map[string]struct{}) []models.ReconFlag {
	out := flags[:0]
	for _, flag := range flags {
		if flag.IssueCode == models.IssueMissingInFineract {
			if loanID := loanIDFromEvidence(flag.EvidenceJSON); loanID != "" {
				if _, drop := loans[loanID]; drop {
					continue
				}
			}
		}
		out = append(out, flag)
	}
	return out
}

func paymentTxIDs(payments []map[string]any) []string {
	ids := make([]string, 0, len(payments))
	for _, p := range payments {
		if id, ok := p["transaction_id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func sortedAcctDateKeys(m map[acctDateKey]*glAggGroup) []acctDateKey {
	keys := make([]acctDateKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Account != keys[j].Account {
			return keys[i].Account < keys[j].Account
		}
		return keys[i].Date < keys[j].Date
	})
	return keys
}

func sortedFinKeys(m map[acctDateKey]*finAggGroup) []acctDateKey {
	keys := make([]acctDateKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Account != keys[j].Account {
			return keys[i].Account < keys[j].Account
		}
		return keys[i].Date < keys[j].Date
	})
	return keys
}

func soleKey(m map[string]struct{}) string {
	if len(m) != 1 {
		return ""
	}
	for k := range m {
		return k
	}
	return ""
}

func loanCandidates(f *finAggGroup) []map[string]any {
	loans := make([]string, 0, len(f.loans))
	for l := range f.loans {
		loans = append(loans, l)
	}
	sort.Strings(loans)
	out := make([]map[string]any, 0, len(loans))
	for _, l := range loans {
		out = append(out, map[string]any{"loan_id": l})
	}
	return out
}

func glRefOf(grp *glAggGroup) *string {
	if grp == nil || len(grp.entries) == 0 {
		return nil
	}
	return strOrNil(grp.entries[0].ReferenceID)
}

func firstStr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func (e *Engine) filterGLRows(rows []models.ReconBatchRow) ([]models.GLTransaction, map[string]int, error) {
	excluded := make(map[string]int)
	out := make([]models.GLTransaction, 0, len(rows))
	for _, r := range rows {
		var g models.GLTransaction
		if err := json.Unmarshal(r.NormalizedRow, &g); err != nil {
			return nil, nil, fmt.Errorf("gl row %d: %w", r.RowNumber, err)
		}
		code := models.EffectiveGLTrnCode(g)
		if !e.cfg.Exclusions.GLTrnCodeInScope(code) {
			if code == "" {
				code = "(blank)"
			}
			excluded[code]++
			continue
		}
		out = append(out, g)
	}
	return out, excluded, nil
}

func (e *Engine) applyInformationalExclusions(flags []models.ReconFlag) {
	for i := range flags {
		if excluded, reason := e.flagExcludedByDate(flags[i]); excluded {
			flags[i].Status = models.FlagInformational
			ev := map[string]any{}
			_ = json.Unmarshal(flags[i].EvidenceJSON, &ev)
			ev["excluded_recon_period"] = true
			if reason != "" {
				ev["exclusion_reason"] = reason
			}
			flags[i].EvidenceJSON = mustJSON(ev)
		}
	}
}

func (e *Engine) flagExcludedByDate(flag models.ReconFlag) (bool, string) {
	for _, d := range breakDatesFromEvidence(flag.EvidenceJSON) {
		if excluded, reason := e.cfg.Exclusions.IsDateExcluded(d); excluded {
			return true, reason
		}
	}
	return false, ""
}

func breakDatesFromEvidence(raw json.RawMessage) []time.Time {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil
	}
	keys := []string{"posting_date", "transaction_date", "gl_posting_date", "fineract_tx_date"}
	var out []time.Time
	seen := make(map[string]struct{})
	for _, key := range keys {
		s, _ := ev[key].(string)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		if t, err := time.Parse("2006-01-02", s); err == nil {
			out = append(out, t)
		}
	}
	return out
}

func ConfigFromProfile(p *models.ConnectionProfile) Config {
	if p == nil {
		return Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}
	}
	return Config{
		DayDriftToleranceDays:      p.DayDriftToleranceDays,
		GLPostingLagThresholdHours: p.GLPostingLagThresholdHours,
		Exclusions:                 p.ReconExclusions,
	}
}

func parseGLRows(rows []models.ReconBatchRow) ([]models.GLTransaction, error) {
	out := make([]models.GLTransaction, 0, len(rows))
	for _, r := range rows {
		var g models.GLTransaction
		if err := json.Unmarshal(r.NormalizedRow, &g); err != nil {
			return nil, fmt.Errorf("gl row %d: %w", r.RowNumber, err)
		}
		out = append(out, g)
	}
	return out, nil
}

func parseFinRows(rows []models.ReconBatchRow) ([]models.FineractTransaction, error) {
	out := make([]models.FineractTransaction, 0, len(rows))
	for _, r := range rows {
		var f models.FineractTransaction
		if err := json.Unmarshal(r.NormalizedRow, &f); err != nil {
			return nil, fmt.Errorf("fineract row %d: %w", r.RowNumber, err)
		}
		out = append(out, f)
	}
	return out, nil
}

func daysBetween(a, b time.Time) int {
	da := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	diff := da.Sub(db).Hours() / 24
	return int(math.Abs(diff))
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
