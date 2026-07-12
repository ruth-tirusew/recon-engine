// One-shot utility to re-run reconciliation for an existing batch.
// Usage: go run ./cmd/recon-batch <batch-id>
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/config"
	"github.com/kifiya/recon/internal/db"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/recon"
	"github.com/kifiya/recon/internal/repository"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/recon-batch <batch-id>")
		os.Exit(1)
	}

	batchID, err := uuid.Parse(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid batch id:", err)
		os.Exit(1)
	}

	cfg := config.Load()
	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "db connect:", err)
		os.Exit(1)
	}
	defer pool.Close()

	store := repository.New(pool)
	batch, err := store.GetBatch(ctx, batchID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "batch not found:", err)
		os.Exit(1)
	}

	reconCfg := recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}
	if batch.ConnectionProfileID != nil {
		if p, err := store.GetConnectionProfile(ctx, *batch.ConnectionProfileID); err == nil {
			reconCfg = recon.ConfigFromProfile(p)
		}
	}

	glRows, err := store.GetBatchRows(ctx, batchID, models.SourceGL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load gl rows:", err)
		os.Exit(1)
	}
	finRows, err := store.GetBatchRows(ctx, batchID, models.SourceFineract)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load fineract rows:", err)
		os.Exit(1)
	}

	result, err := recon.NewEngine(reconCfg).Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		fmt.Fprintln(os.Stderr, "recon run:", err)
		os.Exit(1)
	}

	runSvc := recon.NewRunService(store)
	if _, err := runSvc.UpsertReconFlags(ctx, batchID, result); err != nil {
		fmt.Fprintln(os.Stderr, "upsert flags:", err)
		os.Exit(1)
	}
	if err := store.UpdateBatchStatus(ctx, batchID, models.BatchReconComplete, nil); err != nil {
		fmt.Fprintln(os.Stderr, "update status:", err)
		os.Exit(1)
	}

	var unassociated int
	for _, f := range result.Flags {
		if f.IssueCode == models.IssueUnassociatedGLAccount {
			unassociated++
		}
	}
	fmt.Printf("recon complete: %d flags (%d unassociated GL accounts)\n", len(result.Flags), unassociated)
}
