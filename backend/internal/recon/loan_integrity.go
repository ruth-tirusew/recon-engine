package recon

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

const (
	defaultReopenGapDays = 5
)

type LoanRecord struct {
	LoanID    string
	ClientID  string
	OpenedAt  time.Time
	ClosedAt  *time.Time
	Active    bool
	Product   string
	Events    []models.LoanStatusEvent
}

// ClassifyLoanIntegrity analyzes loan timelines per client and returns flags.
func ClassifyLoanIntegrity(batchID uuid.UUID, timelines []models.LoanTimeline) []models.ReconFlag {
	byClient := make(map[string][]LoanRecord)
	for _, tl := range timelines {
		rec := timelineToRecord(tl)
		byClient[tl.ClientID] = append(byClient[tl.ClientID], rec)
	}

	var flags []models.ReconFlag
	for clientID, loans := range byClient {
		if len(loans) <= 1 {
			continue
		}
		sort.Slice(loans, func(i, j int) bool {
			return loans[i].OpenedAt.Before(loans[j].OpenedAt)
		})

		classification, evidence := classifyClientLoans(clientID, loans)
		if classification == models.IssueGenuineSequential {
			continue
		}

		issueCode := classification
		severity := "medium"
		status := models.FlagOpen
		if classification == models.IssueNeedsManualReview {
			severity = "low"
		}
		if isTransactionDerivedTimeline(loans) &&
			(classification == models.IssueDuplicateActiveLoan || classification == models.IssueErroneousReopen) {
			issueCode = models.IssueNeedsManualReview
			severity = "low"
			status = models.FlagInformational
			evidence["provisional_classification"] = classification
			evidence["timeline_source"] = "transaction_csv"
			evidence["reason"] = "loan integrity finding from transaction CSV only; confirm with Fineract loan timeline API before action"
		}

		flags = append(flags, models.ReconFlag{
			BatchID:    batchID,
			IssueCode:  issueCode,
			Severity:   severity,
			Status:     status,
			EvidenceJSON: mustJSON(evidence),
		})
	}
	return flags
}

func timelineToRecord(tl models.LoanTimeline) LoanRecord {
	var events []models.LoanStatusEvent
	_ = json.Unmarshal(tl.StatusEvents, &events)
	rec := LoanRecord{
		LoanID:   tl.LoanID,
		ClientID: tl.ClientID,
		Events:   events,
	}
	for _, e := range events {
		switch e.Status {
		case "submitted", "approved", "disbursed":
			if rec.OpenedAt.IsZero() || e.EventDate.Before(rec.OpenedAt) {
				rec.OpenedAt = e.EventDate
			}
			if e.Status == "disbursed" {
				rec.Active = true
			}
		case "closed", "written-off":
			d := e.EventDate
			rec.ClosedAt = &d
			rec.Active = false
		case "reopened":
			rec.Active = true
			rec.ClosedAt = nil
		}
	}
	if rec.OpenedAt.IsZero() && len(events) > 0 {
		rec.OpenedAt = events[0].EventDate
	}
	return rec
}

func classifyClientLoans(clientID string, loans []LoanRecord) (string, map[string]any) {
	evidence := map[string]any{
		"client_id": clientID,
		"loans":     loansEvidence(loans),
	}

	activeCount := 0
	for _, l := range loans {
		if l.Active {
			activeCount++
		}
	}
	if activeCount > 1 {
		evidence["reason"] = "multiple active loans for same client"
		loanIDs := make([]string, 0, len(loans))
		for _, l := range loans {
			if l.Active {
				loanIDs = append(loanIDs, l.LoanID)
			}
		}
		sort.Strings(loanIDs)
		if len(loanIDs) >= 2 {
			evidence["loan_a"] = loanIDs[0]
			evidence["loan_b"] = loanIDs[1]
		}
		return models.IssueDuplicateActiveLoan, evidence
	}

	for i := 0; i < len(loans)-1; i++ {
		a, b := loans[i], loans[i+1]
		if a.ClosedAt != nil && b.OpenedAt.Before(*a.ClosedAt) {
			evidence["reason"] = "loan closed after next loan opened — suspected parallel/duplicate"
			evidence["loan_a"] = a.LoanID
			evidence["loan_b"] = b.LoanID
			evidence["loan_a_closed"] = a.ClosedAt.Format("2006-01-02")
			evidence["loan_b_opened"] = b.OpenedAt.Format("2006-01-02")
			return models.IssueDuplicateActiveLoan, evidence
		}

		if a.ClosedAt != nil {
			gap := b.OpenedAt.Sub(*a.ClosedAt).Hours() / 24
			hasReopen := hasEvent(b, "reopened")
			hasDisbursement := hasEvent(b, "disbursed")
			if hasReopen && !hasDisbursement && gap < defaultReopenGapDays {
				evidence["reason"] = "suspicious reopen without new disbursement"
				evidence["gap_days"] = gap
				evidence["loan_id"] = b.LoanID
				return models.IssueErroneousReopen, evidence
			}
		}
	}

	ambiguous := false
	for _, l := range loans {
		if len(l.Events) == 0 {
			ambiguous = true
		}
	}
	if ambiguous {
		evidence["reason"] = "insufficient timeline data for confident classification"
		return models.IssueNeedsManualReview, evidence
	}

	evidence["reason"] = "loans appear sequentially valid"
	return models.IssueGenuineSequential, evidence
}

func hasEvent(l LoanRecord, status string) bool {
	for _, e := range l.Events {
		if e.Status == status {
			return true
		}
	}
	return false
}

func loansEvidence(loans []LoanRecord) []map[string]any {
	out := make([]map[string]any, 0, len(loans))
	for _, l := range loans {
		item := map[string]any{
			"loan_id":  l.LoanID,
			"opened_at": l.OpenedAt.Format("2006-01-02"),
			"active":   l.Active,
			"events":   l.Events,
		}
		if l.ClosedAt != nil {
			item["closed_at"] = l.ClosedAt.Format("2006-01-02")
		}
		out = append(out, item)
	}
	return out
}

// BuildTimelinesFromTransactions creates minimal timelines from Fineract transaction rows when full API data unavailable.
func BuildTimelinesFromTransactions(batchID uuid.UUID, finRows []models.ReconBatchRow) []models.LoanTimeline {
	type loanKey struct {
		clientID string
		loanID   string
	}
	events := make(map[loanKey][]models.LoanStatusEvent)

	for _, r := range finRows {
		var f models.FineractTransaction
		if err := json.Unmarshal(r.NormalizedRow, &f); err != nil {
			continue
		}
		k := loanKey{clientID: f.ClientID, loanID: f.LoanID}
		status := "disbursed"
		if f.TransactionType != "" {
			status = mapTxTypeToStatus(f.TransactionType)
		}
		events[k] = append(events[k], models.LoanStatusEvent{
			Status:    status,
			EventDate: f.TransactionDate,
			Notes:     fmt.Sprintf("from transaction %s", f.TransactionID),
		})
	}

	var timelines []models.LoanTimeline
	for k, evs := range events {
		sort.Slice(evs, func(i, j int) bool {
			return evs[i].EventDate.Before(evs[j].EventDate)
		})
		b, _ := json.Marshal(evs)
		timelines = append(timelines, models.LoanTimeline{
			BatchID:      batchID,
			ClientID:     k.clientID,
			LoanID:       k.loanID,
			StatusEvents: b,
		})
	}
	return timelines
}

func mapTxTypeToStatus(txType string) string {
	switch txType {
	case "CLOSE", "close":
		return "closed"
	case "REOPEN", "reopen":
		return "reopened"
	case "DISBURSEMENT", "disbursement":
		return "disbursed"
	default:
		return "needs_manual_review"
	}
}

func isTransactionDerivedTimeline(loans []LoanRecord) bool {
	if len(loans) == 0 {
		return true
	}
	for _, l := range loans {
		if len(l.Events) == 0 {
			return true
		}
		for _, e := range l.Events {
			if !strings.HasPrefix(e.Notes, "from transaction") {
				return false
			}
		}
	}
	return true
}
