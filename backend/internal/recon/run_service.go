package recon

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type RunService struct {
	store *repository.Store
}

func NewRunService(store *repository.Store) *RunService {
	return &RunService{store: store}
}

type RunCounts struct {
	FlagsInserted       int            `json:"flags_inserted"`
	FlagsUpdated        int            `json:"flags_updated"`
	FlagsSuperseded     int            `json:"flags_superseded"`
	SupersededFlagIDs   []uuid.UUID    `json:"superseded_flag_ids,omitempty"`
	FlagTotal           int            `json:"flag_total"`
	GLExcludedByTrnCode map[string]int `json:"gl_excluded_by_trn_code,omitempty"`
	GLExcludedRowCount  int            `json:"gl_excluded_row_count,omitempty"`
}

func (s *RunService) UpsertReconFlags(ctx context.Context, batchID uuid.UUID, result RunResult) (*models.ReconRun, error) {
	flags := AssignFlagFingerprints(result.Flags)
	run, err := s.store.CreateRun(ctx, batchID, models.RunTypeRecon)
	if err != nil {
		return nil, err
	}

	upsert, err := s.store.UpsertFlagsForRun(ctx, run.ID, flags)
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, err
	}

	supersededIDs, err := s.store.SupersedeFlagsNotInFingerprints(ctx, batchID, models.ReconEngineIssueCodes, fingerprintSet(flags))
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, err
	}

	glExcludedTotal := 0
	for _, n := range result.GLExcludedByTrnCode {
		glExcludedTotal += n
	}
	counts, _ := json.Marshal(RunCounts{
		FlagsInserted:       upsert.Inserted,
		FlagsUpdated:        upsert.Updated,
		FlagsSuperseded:     len(supersededIDs),
		SupersededFlagIDs:   supersededIDs,
		FlagTotal:           len(flags),
		GLExcludedByTrnCode: result.GLExcludedByTrnCode,
		GLExcludedRowCount:  glExcludedTotal,
	})
	_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusCompleted, counts, nil)
	run.Status = models.RunStatusCompleted
	run.Counts = counts
	return run, nil
}

func (s *RunService) UpsertLoanIntegrityFlags(ctx context.Context, batchID uuid.UUID, flags []models.ReconFlag) (*models.ReconRun, error) {
	flags = AssignFlagFingerprints(flags)
	run, err := s.store.CreateRun(ctx, batchID, models.RunTypeLoanIntegrity)
	if err != nil {
		return nil, err
	}

	upsert, err := s.store.UpsertFlagsForRun(ctx, run.ID, flags)
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, err
	}

	supersededIDs, err := s.store.SupersedeFlagsNotInFingerprints(ctx, batchID, models.LoanIntegrityIssueCodes, fingerprintSet(flags))
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, err
	}

	counts, _ := json.Marshal(RunCounts{
		FlagsInserted:     upsert.Inserted,
		FlagsUpdated:      upsert.Updated,
		FlagsSuperseded:   len(supersededIDs),
		SupersededFlagIDs: supersededIDs,
		FlagTotal:         len(flags),
	})
	_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusCompleted, counts, nil)
	run.Status = models.RunStatusCompleted
	run.Counts = counts
	return run, nil
}

type ThreeWayRunCounts struct {
	RunCounts
	TwoWaySuperseded int `json:"two_way_superseded,omitempty"`
}

func (s *RunService) UpsertThreeWayFlags(ctx context.Context, batchID uuid.UUID, flags []models.ReconFlag) (*models.ReconRun, int, error) {
	flags = dedupeThreeWayFlags(flags)
	flags = AssignFlagFingerprints(flags)
	run, err := s.store.CreateRun(ctx, batchID, models.RunTypeThreeWayRecon)
	if err != nil {
		return nil, 0, err
	}

	upsert, err := s.store.UpsertFlagsForRun(ctx, run.ID, flags)
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, 0, err
	}

	supersededIDs, err := s.store.SupersedeFlagsNotInFingerprints(ctx, batchID, models.ThreeWayIssueCodes, fingerprintSet(flags))
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, 0, err
	}

	twoWaySuperseded, err := s.supersedeTwoWayConflicts(ctx, batchID, flags)
	if err != nil {
		_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusFailed, nil, strPtr(err.Error()))
		return nil, 0, err
	}

	counts, _ := json.Marshal(ThreeWayRunCounts{
		RunCounts: RunCounts{
			FlagsInserted:     upsert.Inserted,
			FlagsUpdated:      upsert.Updated,
			FlagsSuperseded:   len(supersededIDs),
			SupersededFlagIDs: supersededIDs,
			FlagTotal:         len(flags),
		},
		TwoWaySuperseded: twoWaySuperseded,
	})
	_ = s.store.CompleteRun(ctx, run.ID, models.RunStatusCompleted, counts, nil)
	run.Status = models.RunStatusCompleted
	run.Counts = counts
	return run, twoWaySuperseded, nil
}

func (s *RunService) supersedeTwoWayConflicts(ctx context.Context, batchID uuid.UUID, threeWay []models.ReconFlag) (int, error) {
	existing, err := s.store.ListFlags(ctx, batchID, "")
	if err != nil {
		return 0, err
	}
	openActions, err := s.store.FlagIDsWithOpenActions(ctx, batchID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, tw := range threeWay {
		if tw.IssueCode != models.IssueMissingInLedger && tw.IssueCode != models.IssueMissingInFineract {
			continue
		}
		loanID, amount := loanAmountFromEvidence(tw.EvidenceJSON)
		if loanID == "" {
			continue
		}
		for _, f := range existing {
			if f.IssueCode != models.IssueMissingInFineract {
				continue
			}
			if hasThreeWayEvidence(f.EvidenceJSON) {
				continue
			}
			if models.StatusPreservedOnReconUpsert(f.Status) {
				continue
			}
			if f.Status != models.FlagOpen && f.Status != models.FlagAwaitingGLPosting {
				continue
			}
			if _, ok := openActions[f.ID]; ok {
				continue
			}
			fLoan, fAmount := loanAmountFromEvidence(f.EvidenceJSON)
			if fLoan == loanID && amountsClose(fAmount, amount) {
				if err := s.store.UpdateFlagStatus(ctx, f.ID, models.FlagSuperseded); err != nil {
					return n, err
				}
				n++
			}
		}
	}
	return n, nil
}

func loanAmountFromEvidence(raw json.RawMessage) (string, float64) {
	var ev map[string]any
	_ = json.Unmarshal(raw, &ev)
	loanID, _ := ev["loan_id"].(string)
	var amount float64
	switch v := ev["amount"].(type) {
	case float64:
		amount = v
	}
	if amount == 0 {
		switch v := ev["gl_amount"].(type) {
		case float64:
			amount = v
		}
	}
	if amount == 0 {
		switch v := ev["fineract_amount"].(type) {
		case float64:
			amount = v
		}
	}
	return loanID, amount
}

func amountsClose(a, b float64) bool {
	if a == 0 || b == 0 {
		return a == b
	}
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff < 0.01
}

func hasThreeWayEvidence(raw json.RawMessage) bool {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return false
	}
	_, ok := ev["presence"]
	return ok
}

func fingerprintSet(flags []models.ReconFlag) map[string]struct{} {
	set := make(map[string]struct{}, len(flags))
	for _, f := range flags {
		set[f.Fingerprint] = struct{}{}
	}
	return set
}

func strPtr(s string) *string { return &s }

// dedupeThreeWayFlags collapses multiple engine hits for the same loan/amount/issue
// (e.g. several ledger referenceIds) into one flag so re-runs do not inflate counts.
func dedupeThreeWayFlags(flags []models.ReconFlag) []models.ReconFlag {
	type key struct {
		issue string
		loan  string
		amt   string
	}
	seen := make(map[key]int, len(flags))
	out := make([]models.ReconFlag, 0, len(flags))
	for _, f := range flags {
		loanID, amount := loanAmountFromEvidence(f.EvidenceJSON)
		k := key{
			issue: f.IssueCode,
			loan:  loanID,
			amt:   fmt.Sprintf("%.2f", amount),
		}
		if idx, ok := seen[k]; ok && k.loan != "" {
			// Keep the first; merge a note when duplicate ledger events produced the same break.
			var ev map[string]any
			_ = json.Unmarshal(out[idx].EvidenceJSON, &ev)
			if ev == nil {
				ev = map[string]any{}
			}
			if _, ok := ev["duplicate_event_count"]; !ok {
				ev["duplicate_event_count"] = 2
			} else if n, ok := ev["duplicate_event_count"].(float64); ok {
				ev["duplicate_event_count"] = int(n) + 1
			} else if n, ok := ev["duplicate_event_count"].(int); ok {
				ev["duplicate_event_count"] = n + 1
			}
			out[idx].EvidenceJSON = mustJSON(ev)
			continue
		}
		seen[k] = len(out)
		out = append(out, f)
	}
	return out
}
