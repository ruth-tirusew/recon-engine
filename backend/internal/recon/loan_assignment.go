package recon

import (
	"sort"
	"time"

	"github.com/kifiya/recon/internal/models"
)

const amountEpsilon = 0.01

type loanMeta struct {
	LoanID           string
	ClientID         string
	GLAccountMapping string
	DisbursementDate time.Time
}

type loanPeriod struct {
	loanMeta
	periodEnd time.Time // exclusive; zero means open-ended (last loan for client/account)
}

type loanAssignment struct {
	Status           string
	LoanID           string
	ClientID         string
	DisbursementDate time.Time
	CandidateLoans   []map[string]any
	Reason           string
}

func buildLoanPeriodIndex(finTxns []models.FineractTransaction) map[string][]loanPeriod {
	byLoan := make(map[string]loanMeta)
	for _, f := range finTxns {
		if f.LoanID == "" || f.GLAccountMapping == "" {
			continue
		}
		existing, ok := byLoan[f.LoanID]
		if !ok {
			byLoan[f.LoanID] = loanMeta{
				LoanID:           f.LoanID,
				ClientID:         f.ClientID,
				GLAccountMapping: f.GLAccountMapping,
				DisbursementDate: f.LoanDisbursementDate,
			}
			continue
		}
		if f.LoanDisbursementDate.Before(existing.DisbursementDate) || existing.DisbursementDate.IsZero() {
			existing.DisbursementDate = f.LoanDisbursementDate
			byLoan[f.LoanID] = existing
		}
	}

	byAccountClient := make(map[string]map[string][]loanMeta)
	for _, meta := range byLoan {
		if meta.DisbursementDate.IsZero() {
			continue
		}
		if byAccountClient[meta.GLAccountMapping] == nil {
			byAccountClient[meta.GLAccountMapping] = make(map[string][]loanMeta)
		}
		byAccountClient[meta.GLAccountMapping][meta.ClientID] = append(
			byAccountClient[meta.GLAccountMapping][meta.ClientID],
			meta,
		)
	}

	index := make(map[string][]loanPeriod)
	for account, clients := range byAccountClient {
		var periods []loanPeriod
		for _, loans := range clients {
			sort.Slice(loans, func(i, j int) bool {
				if loans[i].DisbursementDate.Equal(loans[j].DisbursementDate) {
					return loans[i].LoanID < loans[j].LoanID
				}
				return loans[i].DisbursementDate.Before(loans[j].DisbursementDate)
			})
			for i, loan := range loans {
				p := loanPeriod{loanMeta: loan}
				if i+1 < len(loans) {
					p.periodEnd = loans[i+1].DisbursementDate
				}
				periods = append(periods, p)
			}
		}
		index[account] = periods
	}
	return index
}

func assignLoan(account string, postingDate time.Time, index map[string][]loanPeriod) loanAssignment {
	periods := index[account]
	if len(periods) == 0 {
		return loanAssignment{
			Status: "unassigned",
			Reason: "no loan periods indexed for GL account",
		}
	}

	postDay := dateOnly(postingDate)
	var matches []loanPeriod
	for _, p := range periods {
		start := dateOnly(p.DisbursementDate)
		if postDay.Before(start) {
			continue
		}
		if !p.periodEnd.IsZero() && !postDay.Before(dateOnly(p.periodEnd)) {
			continue
		}
		matches = append(matches, p)
	}

	if len(matches) == 0 {
		return loanAssignment{
			Status: "unassigned",
			Reason: "no loan disbursement period covers posting date",
		}
	}
	if len(matches) > 1 {
		clientSet := make(map[string]struct{})
		for _, m := range matches {
			if m.ClientID != "" {
				clientSet[m.ClientID] = struct{}{}
			}
		}
		if len(clientSet) > 1 {
			candidates := make([]map[string]any, 0, len(matches))
			for _, m := range matches {
				candidates = append(candidates, map[string]any{
					"loan_id":                m.LoanID,
					"client_id":              m.ClientID,
					"loan_disbursement_date": m.DisbursementDate.Format("2006-01-02"),
				})
			}
			return loanAssignment{
				Status:         "ambiguous",
				CandidateLoans: candidates,
				Reason:         "multiple clients share GL account on posting date",
			}
		}
	}
	if len(matches) == 1 {
		m := matches[0]
		return loanAssignment{
			Status:           "assigned",
			LoanID:           m.LoanID,
			ClientID:         m.ClientID,
			DisbursementDate: m.DisbursementDate,
			Reason:           "posting date falls within loan disbursement period",
		}
	}

	candidates := make([]map[string]any, 0, len(matches))
	for _, m := range matches {
		candidates = append(candidates, map[string]any{
			"loan_id":                m.LoanID,
			"client_id":              m.ClientID,
			"loan_disbursement_date": m.DisbursementDate.Format("2006-01-02"),
		})
	}
	return loanAssignment{
		Status:         "ambiguous",
		CandidateLoans: candidates,
		Reason:         "multiple loan periods cover posting date",
	}
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func amountsEqual(a, b float64) bool {
	return abs(a-b) < amountEpsilon
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func assignmentEvidence(assign loanAssignment) map[string]any {
	ev := map[string]any{
		"assignment_status": assign.Status,
		"assignment_reason": assign.Reason,
	}
	if assign.LoanID != "" {
		ev["loan_id"] = assign.LoanID
	}
	if assign.ClientID != "" {
		ev["client_id"] = assign.ClientID
	}
	if !assign.DisbursementDate.IsZero() {
		ev["loan_disbursement_date"] = assign.DisbursementDate.Format("2006-01-02")
	}
	if len(assign.CandidateLoans) > 0 {
		ev["candidate_loans"] = assign.CandidateLoans
	}
	return ev
}
