package recon

import (
	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

type pendingGL struct {
	idx      int
	txn      models.GLTransaction
	loanID   string
	clientID string
}

// passLoanLevelDateMatch pairs unmatched GL and Fineract postings at the loan
// level when cumulative amounts agree but calendar dates differ. This prevents
// offsetting MISSING_IN_FINERACT / MISSING_IN_GL flags when the customer paid
// the correct total but GL and Fineract recorded payments on different dates.
func (e *Engine) passLoanLevelDateMatch(
	batchID uuid.UUID,
	glTxns []models.GLTransaction,
	finTxns []models.FineractTransaction,
	matchedGL map[int]bool,
	matchedFin map[string]bool,
	glAgg map[acctDateKey]*glAggGroup,
	finAgg map[acctDateKey]*finAggGroup,
	consumedFin map[acctDateKey]bool,
	loanPeriodIndex map[string][]loanPeriod,
) []models.ReconFlag {
	byLoanGL := make(map[string][]pendingGL)
	for i, g := range glTxns {
		if matchedGL[i] || g.AccountCode == "" {
			continue
		}
		key := acctDateKey{Account: g.AccountCode, Date: g.PostingDate.Format("2006-01-02")}
		if grp := glAgg[key]; grp != nil && grp.indices == nil {
			continue
		}
		assign := assignLoan(g.AccountCode, g.PostingDate, loanPeriodIndex)
		if assign.LoanID == "" {
			continue
		}
		byLoanGL[assign.LoanID] = append(byLoanGL[assign.LoanID], pendingGL{
			idx:      i,
			txn:      g,
			loanID:   assign.LoanID,
			clientID: assign.ClientID,
		})
	}

	byLoanFin := make(map[string][]models.FineractTransaction)
	for _, f := range finTxns {
		if !f.HasRepayment() || matchedFin[f.TransactionID] || f.LoanID == "" {
			continue
		}
		key := acctDateKey{Account: f.GLAccountMapping, Date: f.TransactionDate.Format("2006-01-02")}
		if consumedFin[key] {
			continue
		}
		byLoanFin[f.LoanID] = append(byLoanFin[f.LoanID], f)
	}

	var flags []models.ReconFlag
	for loanID, gls := range byLoanGL {
		fins := byLoanFin[loanID]
		if len(fins) == 0 {
			continue
		}
		var glSum, finSum float64
		for _, g := range gls {
			glSum += g.txn.Amount
		}
		for _, f := range fins {
			finSum += f.Amount
		}
		if !amountsEqual(glSum, finSum) || glSum <= amountEpsilon {
			continue
		}
		ok, pairs := pairGLFinByAmount(gls, fins)
		if !ok {
			for _, g := range gls {
				matchedGL[g.idx] = true
				removeGLFromAgg(glAgg, g.txn, g.idx)
			}
			for _, f := range fins {
				matchedFin[f.TransactionID] = true
				removeFinFromAgg(finAgg, consumedFin, f)
			}
			amt := glSum
			flags = append(flags, models.ReconFlag{
				BatchID:    batchID,
				IssueCode:  models.IssueNeedsManualReview,
				Severity:   "low",
				Status:     models.FlagInformational,
				Amount:     &amt,
				GLReference: strOrNil(gls[0].txn.ReferenceID),
				EvidenceJSON: mustJSON(map[string]any{
					"reason":         "loan totals match but line-level amount pairing is ambiguous",
					"matching_basis": "loan_level_amount",
					"loan_id":        loanID,
					"client_id":      firstNonEmptyStr(gls[0].clientID, fins[0].ClientID),
					"gl_line_count":  len(gls),
					"fin_line_count": len(fins),
					"gl_total":       glSum,
					"fin_total":      finSum,
				}),
			})
			continue
		}

		for _, p := range pairs {
			gl := gls[p[0]]
			fin := fins[p[1]]
			matchedGL[gl.idx] = true
			matchedFin[fin.TransactionID] = true
			removeGLFromAgg(glAgg, gl.txn, gl.idx)
			removeFinFromAgg(finAgg, consumedFin, fin)

			driftDays := daysBetween(gl.txn.PostingDate, fin.TransactionDate)
			if driftDays <= e.cfg.DayDriftToleranceDays {
				continue
			}
			amt := gl.txn.Amount
			flags = append(flags, models.ReconFlag{
				BatchID:           batchID,
				IssueCode:         models.IssueDayDrift,
				Severity:          "medium",
				Status:            models.FlagOpen,
				Amount:            &amt,
				GLReference:       strOrNil(gl.txn.ReferenceID),
				FineractReference: strOrNil(fin.TransactionID),
				EvidenceJSON: mustJSON(map[string]any{
					"reason":             "posting date differs beyond tolerance",
					"matching_basis":     "loan_level_amount",
					"loan_id":            loanID,
					"client_id":          firstNonEmptyStr(fin.ClientID, gl.clientID),
					"gl_posting_date":    gl.txn.PostingDate.Format("2006-01-02"),
					"fineract_tx_date":   fin.TransactionDate.Format("2006-01-02"),
					"drift_days":         driftDays,
					"tolerance_days":     e.cfg.DayDriftToleranceDays,
					"reference_id":       gl.txn.ReferenceID,
					"transaction_id":     fin.TransactionID,
					"amount":             gl.txn.Amount,
					"account_code":       gl.txn.AccountCode,
					"gl_account_mapping": fin.GLAccountMapping,
				}),
			})
		}
	}
	return flags
}

func pairGLFinByAmount(gls []pendingGL, fins []models.FineractTransaction) (bool, [][2]int) {
	if len(gls) == 0 || len(gls) != len(fins) {
		return false, nil
	}
	finUsed := make([]bool, len(fins))
	pairs := make([][2]int, 0, len(gls))
	for gi, g := range gls {
		found := -1
		for fi, f := range fins {
			if finUsed[fi] {
				continue
			}
			if amountsEqual(g.txn.Amount, f.Amount) {
				found = fi
				break
			}
		}
		if found < 0 {
		 return false, nil
		}
		finUsed[found] = true
		pairs = append(pairs, [2]int{gi, found})
	}
	return true, pairs
}

func removeGLFromAgg(glAgg map[acctDateKey]*glAggGroup, g models.GLTransaction, idx int) {
	key := acctDateKey{Account: g.AccountCode, Date: g.PostingDate.Format("2006-01-02")}
	grp := glAgg[key]
	if grp == nil {
		return
	}
	grp.total -= g.Amount
	remaining := grp.indices[:0]
	for _, i := range grp.indices {
		if i != idx {
			remaining = append(remaining, i)
		}
	}
	grp.indices = remaining
	postDate := g.PostingDate.Format("2006-01-02")
	dropped := false
	entries := grp.entries[:0]
	for _, e := range grp.entries {
		if !dropped && e.ReferenceID == g.ReferenceID && amountsEqual(e.Amount, g.Amount) && e.PostingDate == postDate {
			dropped = true
			continue
		}
		entries = append(entries, e)
	}
	grp.entries = entries
	if len(grp.indices) == 0 || amountsEqual(grp.total, 0) {
		grp.indices = nil
	}
}

func removeFinFromAgg(finAgg map[acctDateKey]*finAggGroup, consumedFin map[acctDateKey]bool, f models.FineractTransaction) {
	key := acctDateKey{Account: f.GLAccountMapping, Date: f.TransactionDate.Format("2006-01-02")}
	grp := finAgg[key]
	if grp == nil {
		return
	}
	grp.total -= f.Amount
	remaining := grp.txIDs[:0]
	for _, id := range grp.txIDs {
		if id != f.TransactionID {
			remaining = append(remaining, id)
		}
	}
	grp.txIDs = remaining
	if len(grp.txIDs) == 0 || amountsEqual(grp.total, 0) {
		consumedFin[key] = true
	}
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
