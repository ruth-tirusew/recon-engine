package threeway

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

const amountEpsilon = 0.01

type Config struct {
	DayDriftToleranceDays      int
	GLPostingLagThresholdHours int
	Exclusions                 models.ReconExclusions
}

type RunResult struct {
	Flags []models.ReconFlag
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

type glAgg struct {
	account string
	date    time.Time
	total   float64
	ref     string
}

type matchState struct {
	ledger *models.LedgerRepaymentEvent
	fin    *models.FineractTransaction
	gl     *glAgg
}

func (e *Engine) Run(batchID uuid.UUID, ledgerRows, glRows, finRows []models.ReconBatchRow, now time.Time) (RunResult, error) {
	ledgerEvents, err := parseLedgerRows(ledgerRows)
	if err != nil {
		return RunResult{}, err
	}
	glTxns, err := e.filterGLRows(glRows)
	if err != nil {
		return RunResult{}, err
	}
	finTxns, err := parseFinRows(finRows)
	if err != nil {
		return RunResult{}, err
	}

	glAggs := aggregateGL(glTxns)
	matchedFin := make(map[int]bool)
	matchedGL := make(map[int]bool)
	matchedLedger := make(map[int]bool)

	var flags []models.ReconFlag

	// Pass 1: anchor on ledger events
	for li, lev := range ledgerEvents {
		state := matchState{ledger: &lev}
		if fi := e.matchFineract(lev, finTxns, matchedFin); fi != nil {
			state.fin = fi
			for i, tx := range finTxns {
				if tx.TransactionID == fi.TransactionID {
					matchedFin[i] = true
					break
				}
			}
		}
		if gi, idx := e.matchGL(lev, glAggs, matchedGL); gi != nil {
			state.gl = gi
			matchedGL[idx] = true
		}
		matchedLedger[li] = true
		if flag := e.flagFromState(batchID, state, now); flag != nil {
			flags = append(flags, *flag)
		}
	}

	// Pass 2: fineract without ledger
	for fi, tx := range finTxns {
		if matchedFin[fi] || !tx.HasRepayment() {
			continue
		}
		state := matchState{fin: &tx}
		if gi, idx := e.matchFinFromGL(tx, glAggs, matchedGL); gi != nil {
			state.gl = gi
			matchedGL[idx] = true
		}
		if flag := e.flagFromState(batchID, state, now); flag != nil {
			flags = append(flags, *flag)
		}
	}

	// Pass 3: GL aggregates without ledger or fineract
	for gi, agg := range glAggs {
		if matchedGL[gi] {
			continue
		}
		state := matchState{gl: &agg}
		if flag := e.flagFromState(batchID, state, now); flag != nil {
			flags = append(flags, *flag)
		}
	}

	_ = matchedLedger
	return RunResult{Flags: flags}, nil
}

func (e *Engine) matchFineract(lev models.LedgerRepaymentEvent, finTxns []models.FineractTransaction, matched map[int]bool) *models.FineractTransaction {
	for i, tx := range finTxns {
		if matched[i] {
			continue
		}
		if tx.LoanID != lev.LoanID {
			continue
		}
		if tx.GLAccountMapping != lev.DebitAccount {
			continue
		}
		if !amountsEqual(tx.Amount, lev.TotalAmount) {
			continue
		}
		if !datesWithinTolerance(tx.TransactionDate, lev.EventDate, e.cfg.DayDriftToleranceDays) {
			continue
		}
		copy := tx
		return &copy
	}
	return nil
}

func (e *Engine) matchGL(lev models.LedgerRepaymentEvent, aggs []glAgg, matched map[int]bool) (*glAgg, int) {
	for i, agg := range aggs {
		if matched[i] {
			continue
		}
		if agg.account != lev.DebitAccount {
			continue
		}
		if !amountsEqual(agg.total, lev.TotalAmount) {
			continue
		}
		if !datesWithinTolerance(agg.date, lev.EventDate, e.cfg.DayDriftToleranceDays) {
			continue
		}
		copy := agg
		return &copy, i
	}
	return nil, -1
}

func (e *Engine) matchFinFromGL(tx models.FineractTransaction, aggs []glAgg, matched map[int]bool) (*glAgg, int) {
	for i, agg := range aggs {
		if matched[i] {
			continue
		}
		if agg.account != tx.GLAccountMapping {
			continue
		}
		if !amountsEqual(agg.total, tx.Amount) {
			continue
		}
		if !datesWithinTolerance(agg.date, tx.TransactionDate, e.cfg.DayDriftToleranceDays) {
			continue
		}
		copy := agg
		return &copy, i
	}
	return nil, -1
}

func (e *Engine) flagFromState(batchID uuid.UUID, s matchState, now time.Time) *models.ReconFlag {
	inLedger := s.ledger != nil
	inFin := s.fin != nil
	inGL := s.gl != nil

	if inLedger && inFin && inGL {
		if amountMismatch(s) {
			return e.buildFlag(batchID, models.IssueThreeWayAmountMismatch, "high", s, "amounts differ across matched systems")
		}
		return nil
	}

	issue := ""
	reason := ""
	switch {
	case inFin && inGL && !inLedger:
		issue = models.IssueMissingInLedger
		reason = "present in Fineract and GL but missing from CBS ledger"
	case inLedger && inGL && !inFin:
		issue = models.IssueMissingInFineract
		reason = "present in CBS ledger and GL but missing from Fineract"
	case inLedger && inFin && !inGL:
		if s.fin != nil && now.Sub(s.fin.TransactionDate) < time.Duration(e.cfg.GLPostingLagThresholdHours)*time.Hour {
			return e.buildFlag(batchID, models.IssueMissingInGL, "medium", s, "awaiting GL posting within lag threshold")
		}
		issue = models.IssueMissingInGL
		reason = "present in CBS ledger and Fineract but missing from GL"
	case inLedger && !inFin && !inGL:
		issue = models.IssueOrphanInLedger
		reason = "CBS ledger repayment with no Fineract or GL match"
	case inFin && !inLedger && !inGL:
		issue = models.IssueOrphanInFineract
		reason = "Fineract transaction with no CBS ledger or GL match"
	case inGL && !inLedger && !inFin:
		issue = models.IssueOrphanInGL
		reason = "GL posting with no CBS ledger or Fineract match"
	default:
		return nil
	}

	severity := "medium"
	if issue == models.IssueMissingInLedger {
		severity = "high"
	}
	return e.buildFlag(batchID, issue, severity, s, reason)
}

func amountMismatch(s matchState) bool {
	var amounts []float64
	if s.ledger != nil {
		amounts = append(amounts, s.ledger.TotalAmount)
	}
	if s.fin != nil {
		amounts = append(amounts, s.fin.Amount)
	}
	if s.gl != nil {
		amounts = append(amounts, s.gl.total)
	}
	if len(amounts) < 2 {
		return false
	}
	base := amounts[0]
	for _, a := range amounts[1:] {
		if !amountsEqual(base, a) {
			return true
		}
	}
	return false
}

func (e *Engine) buildFlag(batchID uuid.UUID, issue, severity string, s matchState, reason string) *models.ReconFlag {
	evidence := map[string]any{
		"reason": reason,
		"presence": map[string]bool{
			"ledger":    s.ledger != nil,
			"fineract":  s.fin != nil,
			"gl":        s.gl != nil,
		},
	}
	var amt float64
	if s.ledger != nil {
		evidence["loan_id"] = s.ledger.LoanID
		evidence["reference_id"] = s.ledger.ReferenceID
		evidence["ledger_amount"] = s.ledger.TotalAmount
		evidence["ledger_row_ids"] = s.ledger.LedgerRowIDs
		amt = s.ledger.TotalAmount
	}
	if s.fin != nil {
		evidence["loan_id"] = s.fin.LoanID
		evidence["fineract_amount"] = s.fin.Amount
		evidence["transaction_id"] = s.fin.TransactionID
		if amt == 0 {
			amt = s.fin.Amount
		}
	}
	if s.gl != nil {
		evidence["gl_amount"] = s.gl.total
		evidence["account_code"] = s.gl.account
		if amt == 0 {
			amt = s.gl.total
		}
	}

	var glRef, finRef *string
	if s.gl != nil && s.gl.ref != "" {
		glRef = &s.gl.ref
	}
	if s.fin != nil {
		finRef = &s.fin.TransactionID
	} else if s.ledger != nil {
		ref := s.ledger.ReferenceID
		finRef = &ref
	}

	evJSON, _ := json.Marshal(evidence)
	flag := &models.ReconFlag{
		BatchID:           batchID,
		IssueCode:         issue,
		Severity:          severity,
		Status:            models.FlagOpen,
		Amount:            &amt,
		GLReference:       glRef,
		FineractReference: finRef,
		EvidenceJSON:      evJSON,
	}
	if issue == models.IssueMissingInGL && s.fin != nil {
		// Preserve awaiting GL posting semantics for recent txs matched ledger+fin only.
		if reason == "awaiting GL posting within lag threshold" {
			flag.Status = models.FlagAwaitingGLPosting
		}
	}
	return flag
}

func aggregateGL(txns []models.GLTransaction) []glAgg {
	type key struct {
		account string
		date    string
	}
	groups := make(map[key]*glAgg)
	order := make([]key, 0)
	for _, g := range txns {
		d := g.PostingDate.Format("2006-01-02")
		k := key{account: g.AccountCode, date: d}
		grp, ok := groups[k]
		if !ok {
			grp = &glAgg{account: g.AccountCode, date: g.PostingDate, ref: g.ReferenceID}
			groups[k] = grp
			order = append(order, k)
		}
		grp.total += g.Amount
	}
	out := make([]glAgg, 0, len(order))
	for _, k := range order {
		grp := groups[k]
		grp.total = math.Round(grp.total*100) / 100
		out = append(out, *grp)
	}
	return out
}

func parseLedgerRows(rows []models.ReconBatchRow) ([]models.LedgerRepaymentEvent, error) {
	out := make([]models.LedgerRepaymentEvent, 0, len(rows))
	for _, row := range rows {
		var ev models.LedgerRepaymentEvent
		if err := json.Unmarshal(row.NormalizedRow, &ev); err != nil {
			return nil, fmt.Errorf("parse ledger row: %w", err)
		}
		out = append(out, ev)
	}
	return out, nil
}

func parseGLRows(rows []models.ReconBatchRow) ([]models.GLTransaction, error) {
	out := make([]models.GLTransaction, 0, len(rows))
	for _, row := range rows {
		var g models.GLTransaction
		if err := json.Unmarshal(row.NormalizedRow, &g); err != nil {
			return nil, fmt.Errorf("parse gl row: %w", err)
		}
		out = append(out, g)
	}
	return out, nil
}

func (e *Engine) filterGLRows(rows []models.ReconBatchRow) ([]models.GLTransaction, error) {
	out := make([]models.GLTransaction, 0, len(rows))
	for _, r := range rows {
		var g models.GLTransaction
		if err := json.Unmarshal(r.NormalizedRow, &g); err != nil {
			return nil, fmt.Errorf("parse gl row: %w", err)
		}
		code := models.EffectiveGLTrnCode(g)
		if !e.cfg.Exclusions.GLTrnCodeInScope(code) {
			continue
		}
		if excluded, _ := e.cfg.Exclusions.IsDateExcluded(g.PostingDate); excluded {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func parseFinRows(rows []models.ReconBatchRow) ([]models.FineractTransaction, error) {
	out := make([]models.FineractTransaction, 0, len(rows))
	for _, row := range rows {
		var f models.FineractTransaction
		if err := json.Unmarshal(row.NormalizedRow, &f); err != nil {
			return nil, fmt.Errorf("parse fineract row: %w", err)
		}
		out = append(out, f)
	}
	return out, nil
}

func datesWithinTolerance(a, b time.Time, days int) bool {
	a = time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	b = time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	diff := a.Sub(b)
	if diff < 0 {
		diff = -diff
	}
	return diff <= time.Duration(days)*24*time.Hour
}

func amountsEqual(a, b float64) bool {
	return math.Abs(a-b) < amountEpsilon
}
