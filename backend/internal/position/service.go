package position

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type Service struct {
	store *repository.Store
}

func NewService(store *repository.Store) *Service {
	return &Service{store: store}
}

func (s *Service) SnapshotDaily(ctx context.Context, date time.Time) error {
	issueAgg := make(map[string]*struct {
		openCount, resolvedCount int
		openValue, resolvedValue float64
	})

	batches, err := s.store.ListBatches(ctx, models.BatchListFilter{})
	if err != nil {
		return err
	}
	for _, batch := range batches {
		batchFlags, err := s.store.ListFlags(ctx, batch.ID, "")
		if err != nil {
			continue
		}
		for _, f := range batchFlags {
			if issueAgg[f.IssueCode] == nil {
				issueAgg[f.IssueCode] = &struct {
					openCount, resolvedCount int
					openValue, resolvedValue float64
				}{}
			}
			a := issueAgg[f.IssueCode]
			amt := float64(0)
			if f.Amount != nil {
				amt = *f.Amount
			}
			if f.Status == models.FlagResolved {
				a.resolvedCount++
				a.resolvedValue += amt
			} else if f.Status == models.FlagSuperseded || f.Status == models.FlagInformational {
				continue
			} else {
				a.openCount++
				a.openValue += amt
			}
		}
	}

	for issue, a := range issueAgg {
		if err := s.store.UpsertPositionDaily(ctx, date, issue, a.openCount, a.openValue, a.resolvedCount, a.resolvedValue); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Cumulative(ctx context.Context) ([]models.CumulativePosition, error) {
	return s.store.OpenFlagsCumulative(ctx)
}

func (s *Service) Aging(ctx context.Context) ([]models.AgingBucket, error) {
	return s.store.AgingReport(ctx)
}

func (s *Service) BatchSummary(ctx context.Context, batchID uuid.UUID) (*models.BatchSummary, error) {
	return s.store.BatchSummary(ctx, batchID)
}
