package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/actions"
	"github.com/kifiya/recon/internal/config"
	"github.com/kifiya/recon/internal/exports"
	"github.com/kifiya/recon/internal/fineract"
	"github.com/kifiya/recon/internal/ingestion"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/position"
	"github.com/kifiya/recon/internal/recon"
	"github.com/kifiya/recon/internal/recon/threeway"
	"github.com/kifiya/recon/internal/repository"
	"github.com/kifiya/recon/internal/rules"
)

type Server struct {
	cfg            config.Config
	store          *repository.Store
	actionSvc      *actions.Service
	exportGen      *exports.Generator
	mqExportGen    *exports.MQGenerator
	positionSvc    *position.Service
	rulesEngine    *rules.Engine
	fineractClient *fineract.Client
}

func NewServer(cfg config.Config, store *repository.Store) *Server {
	return &Server{
		cfg:         cfg,
		store:       store,
		exportGen:   exports.NewGenerator(store, cfg.ExportsDir),
		mqExportGen: exports.NewMQGenerator(store, cfg.ExportsDir),
		positionSvc: position.NewService(store),
		rulesEngine: rules.NewEngine(store),
		actionSvc:   actions.NewService(store, nil),
	}
}

func (s *Server) SetFineractClient(c *fineract.Client) {
	s.fineractClient = c
	s.actionSvc = actions.NewService(s.store, c)
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{s.cfg.CORSOrigin},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
	}))

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/profiles", s.listProfiles)
		r.Post("/profiles", s.createProfile)
		r.Get("/profiles/{id}", s.getProfile)
		r.Put("/profiles/{id}", s.updateProfile)

		r.Get("/batches", s.listBatches)
		r.Post("/batches", s.createBatch)
		r.Post("/batches/run-recon", s.bulkRunRecon)
		r.Get("/batches/{id}", s.getBatch)
		r.Post("/batches/{id}/upload", s.uploadBatch)
		r.Post("/batches/{id}/upload-ledger", s.uploadLedgerBatch)
		r.Post("/batches/{id}/run-recon", s.runRecon)
		r.Post("/batches/{id}/run-loan-integrity", s.runLoanIntegrity)
		r.Post("/batches/{id}/dry-run", s.runBatchDryRun)
		r.Get("/batches/{id}/dry-run", s.getBatchDryRun)
		r.Post("/batches/{id}/dry-run/approve", s.approveBatchDryRun)
		r.Post("/batches/{id}/dry-run/execute", s.executeBatchDryRun)
		r.Post("/batches/{id}/export", s.exportBatch)
		r.Post("/batches/{id}/export-overview", s.exportBatchOverview)
		r.Post("/batches/{id}/export-mq", s.exportBatchMQ)
		r.Post("/batches/{id}/finalize", s.finalizeBatch)
		r.Get("/batches/{id}/summary", s.batchSummary)
		r.Get("/batches/{id}/flags", s.listFlags)
		r.Get("/batches/{id}/exports", s.listExports)
		r.Post("/batches/{id}/runs/{run_id}/changes-export", s.changesExport)

		r.Get("/flags/{id}", s.getFlag)
		r.Post("/flags/{id}/propose-action", s.proposeAction)

		r.Post("/actions/{id}/approve", s.approveAction)
		r.Post("/actions/{id}/reject", s.rejectAction)

		r.Get("/exports/{id}/download", s.downloadExport)

		r.Get("/position/cumulative", s.cumulativePosition)
		r.Get("/position/aging", s.agingReport)
		r.Post("/position/snapshot", s.snapshotPosition)

		r.Get("/mappings", s.listMappings)
		r.Post("/mappings", s.createMapping)
		r.Get("/mappings/schema", s.mappingSchema)
		r.Get("/mappings/{id}", s.getMapping)
		r.Put("/mappings/{id}", s.updateMapping)
		r.Delete("/mappings/{id}", s.deleteMapping)

		r.Get("/rules", s.listRules)
		r.Post("/rules", s.createRule)
		r.Get("/rules/schema", s.ruleSchema)
		r.Put("/rules/{id}", s.updateRule)
		r.Delete("/rules/{id}", s.deleteRule)
		r.Get("/rules/{id}/preview", s.previewBulk)
	})

	return r
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.ListConnectionProfiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if profiles == nil {
		profiles = []models.ConnectionProfile{}
	}
	writeJSON(w, http.StatusOK, profiles)
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	var req profileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}
	if req.BaseURL == "" {
		writeError(w, http.StatusBadRequest, fmt.Errorf("base_url is required"))
		return
	}
	if req.FineractTenantID == "" {
		req.FineractTenantID = "default"
	}

	encrypted, err := s.encryptProfileCredentials(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	lag := parsePositiveInt(req.GLPostingLagThresholdHours, 48)
	drift := parsePositiveInt(req.DayDriftToleranceDays, 1)

	p, err := s.store.CreateConnectionProfile(r.Context(), req.Name, req.BaseURL, req.AuthMode, encrypted, req.FineractTenantID, lag, drift, req.ReconExclusions)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func parsePositiveInt(n json.Number, fallback int) int {
	if n == "" {
		return fallback
	}
	v, err := n.Int64()
	if err != nil || v <= 0 {
		return fallback
	}
	return int(v)
}

func (s *Server) listBatches(w http.ResponseWriter, r *http.Request) {
	filter := models.BatchListFilter{}
	if v := r.URL.Query().Get("status"); v != "" {
		st := models.BatchStatus(v)
		filter.Status = &st
	}
	if v := r.URL.Query().Get("profile_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid profile_id"))
			return
		}
		filter.ProfileID = &id
	}
	if v := r.URL.Query().Get("uploaded_after"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid uploaded_after"))
			return
		}
		filter.UploadedAfter = &t
	}
	if v := r.URL.Query().Get("uploaded_before"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid uploaded_before"))
			return
		}
		end := t.Add(24 * time.Hour)
		filter.UploadedBefore = &end
	}
	batches, err := s.store.ListBatches(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, batches)
}

func (s *Server) createBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConnectionProfileID *uuid.UUID `json:"connection_profile_id,omitempty"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	b, err := s.store.CreateBatch(r.Context(), req.ConnectionProfileID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) getBatch(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	b, err := s.store.GetBatch(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) uploadBatch(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	_ = s.store.UpdateBatchStatus(r.Context(), batchID, models.BatchValidating, nil)

	if err := os.MkdirAll(s.cfg.UploadsDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	glFile, glHeader, err := r.FormFile("gl_csv")
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("gl_csv required"))
		return
	}
	defer glFile.Close()

	finFile, finHeader, err := r.FormFile("fineract_csv")
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("fineract_csv required"))
		return
	}
	defer finFile.Close()

	glPath := filepath.Join(s.cfg.UploadsDir, batchID.String()+"_gl_"+glHeader.Filename)
	finPath := filepath.Join(s.cfg.UploadsDir, batchID.String()+"_fin_"+finHeader.Filename)
	if err := saveUploadedFile(glFile, glPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := saveUploadedFile(finFile, finPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	glF, _ := os.Open(glPath)
	defer glF.Close()
	finF, _ := os.Open(finPath)
	defer finF.Close()

	glMapping, err := s.resolveUploadMapping(r.Context(), r, "gl_mapping_id", models.SourceGL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	finMapping, err := s.resolveUploadMapping(r.Context(), r, "fineract_mapping_id", models.SourceFineract)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	glResult, err := ingestion.Parse(models.SourceGL, batchID, glF, glMapping)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	finResult, err := ingestion.Parse(models.SourceFineract, batchID, finF, finMapping)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	var ledgerResult *ingestion.ParseResult
	var ledgerPath string
	var ledgerMapping *models.ColumnMapping
	ledgerFile, ledgerHeader, ledgerErr := r.FormFile("ledger_csv")
	if ledgerErr == nil && s.cfg.EnableThreeWayRecon {
		defer ledgerFile.Close()
		ledgerMapping, err = s.resolveUploadMapping(r.Context(), r, "ledger_mapping_id", models.SourceLedger)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		ledgerPath = filepath.Join(s.cfg.UploadsDir, batchID.String()+"_ledger_"+ledgerHeader.Filename)
		if err := saveUploadedFile(ledgerFile, ledgerPath); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		ledgerF, err := os.Open(ledgerPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		ledgerResult, err = ingestion.Parse(models.SourceLedger, batchID, ledgerF, ledgerMapping)
		ledgerF.Close()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	} else if ledgerErr == nil {
		ledgerFile.Close()
	}

	allErrors := append(glResult.Errors, finResult.Errors...)
	if ledgerResult != nil {
		allErrors = append(allErrors, ledgerResult.Errors...)
	}
	if len(allErrors) > 0 {
		report := ingestion.ErrorsToJSON(allErrors)
		_ = s.store.UpdateBatchStatus(r.Context(), batchID, models.BatchFailed, report)
		const maxUploadErrorsInResponse = 500
		respErrors := allErrors
		errorsTruncated := false
		if len(allErrors) > maxUploadErrorsInResponse {
			respErrors = allErrors[:maxUploadErrorsInResponse]
			errorsTruncated = true
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"status":           "failed",
			"errors":           respErrors,
			"error_count":      len(allErrors),
			"errors_truncated": errorsTruncated,
		})
		return
	}

	if err := s.store.InsertBatchRows(r.Context(), glResult.Rows); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.store.InsertBatchRows(r.Context(), finResult.Rows); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if ledgerResult != nil {
		if err := s.store.InsertBatchRows(r.Context(), ledgerResult.Rows); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}

	var ledgerRef *string
	if ledgerPath != "" {
		ledgerRef = &ledgerPath
	}
	_ = s.store.UpdateBatchFiles(r.Context(), batchID, glPath, finPath, ledgerRef)
	usedMappings := map[models.RowSource]*uuid.UUID{
		models.SourceGL:       mappingID(glMapping),
		models.SourceFineract: mappingID(finMapping),
	}
	if ledgerResult != nil {
		usedMappings[models.SourceLedger] = mappingID(ledgerMapping)
	}
	_ = s.store.SetBatchMappings(r.Context(), batchID, usedMappings)
	_ = s.store.UpdateBatchStatus(r.Context(), batchID, models.BatchValidated, nil)

	resp := map[string]any{
		"status":        "validated",
		"gl_rows":       len(glResult.Rows),
		"fineract_rows": len(finResult.Rows),
		"three_way":     ledgerResult != nil,
	}
	if ledgerResult != nil {
		resp["ledger_rows"] = len(ledgerResult.Rows)
	} else if ledgerErr == nil && !s.cfg.EnableThreeWayRecon {
		resp["ledger_ignored"] = true
		resp["ledger_note"] = "Three-way reconciliation is disabled; ledger CSV was not loaded."
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) runRecon(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	outcome, err := s.executeReconBatch(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, outcome)
}

func (s *Server) bulkRunRecon(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BatchIDs []uuid.UUID `json:"batch_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.BatchIDs) == 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("batch_ids is required"))
		return
	}
	if len(req.BatchIDs) > 50 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("maximum 50 batches per request"))
		return
	}

	results := make([]reconBatchOutcome, 0, len(req.BatchIDs))
	for _, batchID := range req.BatchIDs {
		outcome, err := s.executeReconBatch(r.Context(), batchID)
		if err != nil {
			results = append(results, reconBatchOutcome{
				BatchID: batchID,
				Status:  "failed",
				Error:   err.Error(),
			})
			continue
		}
		results = append(results, *outcome)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

type reconBatchOutcome struct {
	BatchID           uuid.UUID       `json:"batch_id"`
	Status            string          `json:"status"`
	Error             string          `json:"error,omitempty"`
	RunID             *uuid.UUID      `json:"run_id,omitempty"`
	ThreeWayRunID     *uuid.UUID      `json:"three_way_run_id,omitempty"`
	Counts            json.RawMessage `json:"counts,omitempty"`
	ThreeWayCounts    json.RawMessage `json:"three_way_counts,omitempty"`
	ChangesExportID   *uuid.UUID      `json:"changes_export_id,omitempty"`
	FlagCount         int             `json:"flag_count,omitempty"`
	ThreeWayFlagCount int             `json:"three_way_flag_count,omitempty"`
	ThreeWayMode      bool            `json:"three_way_mode,omitempty"`
}

func (s *Server) executeReconBatch(ctx context.Context, batchID uuid.UUID) (*reconBatchOutcome, error) {
	batch, err := s.store.GetBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if batch.Status != models.BatchValidated && batch.Status != models.BatchReconComplete {
		return nil, fmt.Errorf("batch %s must be validated or recon_complete", batchID)
	}

	_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchReconRunning, nil)

	cfg := recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}
	if batch.ConnectionProfileID != nil {
		if p, err := s.store.GetConnectionProfile(ctx, *batch.ConnectionProfileID); err == nil {
			cfg = recon.ConfigFromProfile(p)
		}
	}

	glRows, err := s.store.GetBatchRows(ctx, batchID, models.SourceGL)
	if err != nil {
		_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchFailed, nil)
		return nil, err
	}
	finRows, err := s.store.GetBatchRows(ctx, batchID, models.SourceFineract)
	if err != nil {
		_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchFailed, nil)
		return nil, err
	}

	engine := recon.NewEngine(cfg)
	result, err := engine.Run(batchID, glRows, finRows, time.Now().UTC())
	if err != nil {
		_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchFailed, nil)
		return nil, err
	}

	runSvc := recon.NewRunService(s.store)
	run, err := runSvc.UpsertReconFlags(ctx, batchID, result)
	if err != nil {
		_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchFailed, nil)
		return nil, err
	}

	flagCount := len(result.Flags)
	if s.cfg.EnableThreeWayRecon {
		threeWayRun, threeWayFlagCount, err := s.runThreeWayRecon(ctx, batchID, cfg, glRows, finRows)
		if err != nil {
			_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchFailed, nil)
			return nil, err
		}
		flagCount += threeWayFlagCount
		_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchReconComplete, nil)

		var counts recon.RunCounts
		_ = json.Unmarshal(run.Counts, &counts)
		changesExp, err := s.exportGen.GenerateRunChanges(ctx, batchID, run.ID, run.StartedAt, counts.SupersededFlagIDs, counts.FlagsInserted, counts.FlagsUpdated)
		if err != nil {
			return nil, err
		}

		outcome := &reconBatchOutcome{
			BatchID:           batchID,
			Status:            "recon_complete",
			RunID:             &run.ID,
			Counts:            run.Counts,
			ChangesExportID:   &changesExp.ID,
			FlagCount:         flagCount,
			ThreeWayFlagCount: threeWayFlagCount,
			ThreeWayMode:      threeWayFlagCount > 0 || batch.LedgerFileRef != nil,
		}
		if threeWayRun != nil {
			outcome.ThreeWayRunID = &threeWayRun.ID
			outcome.ThreeWayCounts = threeWayRun.Counts
		}
		return outcome, nil
	}

	_ = s.store.UpdateBatchStatus(ctx, batchID, models.BatchReconComplete, nil)

	var counts recon.RunCounts
	_ = json.Unmarshal(run.Counts, &counts)
	changesExp, err := s.exportGen.GenerateRunChanges(ctx, batchID, run.ID, run.StartedAt, counts.SupersededFlagIDs, counts.FlagsInserted, counts.FlagsUpdated)
	if err != nil {
		return nil, err
	}

	return &reconBatchOutcome{
		BatchID:         batchID,
		Status:          "recon_complete",
		RunID:           &run.ID,
		Counts:          run.Counts,
		ChangesExportID: &changesExp.ID,
		FlagCount:       flagCount,
	}, nil
}

func (s *Server) runThreeWayRecon(ctx context.Context, batchID uuid.UUID, cfg recon.Config, glRows, finRows []models.ReconBatchRow) (*models.ReconRun, int, error) {
	ledgerRows, err := s.store.GetBatchRows(ctx, batchID, models.SourceLedger)
	if err != nil {
		return nil, 0, err
	}
	if len(ledgerRows) == 0 {
		return nil, 0, nil
	}
	twCfg := threeway.Config{
		DayDriftToleranceDays:      cfg.DayDriftToleranceDays,
		GLPostingLagThresholdHours: cfg.GLPostingLagThresholdHours,
		Exclusions:                 cfg.Exclusions,
	}
	twEngine := threeway.NewEngine(twCfg)
	twResult, err := twEngine.Run(batchID, ledgerRows, glRows, finRows, time.Now().UTC())
	if err != nil {
		return nil, 0, err
	}
	runSvc := recon.NewRunService(s.store)
	run, _, err := runSvc.UpsertThreeWayFlags(ctx, batchID, twResult.Flags)
	if err != nil {
		return nil, 0, err
	}
	return run, len(twResult.Flags), nil
}

func (s *Server) uploadLedgerBatch(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.EnableThreeWayRecon {
		writeJSON(w, http.StatusNotImplemented, map[string]string{
			"error": "Three-way reconciliation is disabled. Upload GL and Fineract CSVs only.",
		})
		return
	}
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	batch, err := s.store.GetBatch(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if batch.Status != models.BatchValidated && batch.Status != models.BatchReconComplete {
		writeError(w, http.StatusBadRequest, fmt.Errorf("batch must be validated or recon_complete to attach ledger"))
		return
	}

	if err := r.ParseMultipartForm(128 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ledgerFile, ledgerHeader, err := r.FormFile("ledger_csv")
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("ledger_csv required"))
		return
	}
	defer ledgerFile.Close()

	if err := os.MkdirAll(s.cfg.UploadsDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ledgerPath := filepath.Join(s.cfg.UploadsDir, batchID.String()+"_ledger_"+ledgerHeader.Filename)
	if err := saveUploadedFile(ledgerFile, ledgerPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	ledgerMapping, err := s.resolveUploadMapping(r.Context(), r, "ledger_mapping_id", models.SourceLedger)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ledgerF, err := os.Open(ledgerPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ledgerResult, err := ingestion.Parse(models.SourceLedger, batchID, ledgerF, ledgerMapping)
	ledgerF.Close()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(ledgerResult.Errors) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"status":      "failed",
			"errors":      ledgerResult.Errors,
			"error_count": len(ledgerResult.Errors),
		})
		return
	}

	_ = s.store.DeleteBatchRowsBySource(r.Context(), batchID, models.SourceLedger)
	if err := s.store.InsertBatchRows(r.Context(), ledgerResult.Rows); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.store.UpdateBatchLedgerFile(r.Context(), batchID, ledgerPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = s.store.SetBatchMappings(r.Context(), batchID, map[models.RowSource]*uuid.UUID{models.SourceLedger: mappingID(ledgerMapping)})

	cfg := recon.Config{DayDriftToleranceDays: 1, GLPostingLagThresholdHours: 48}
	if batch.ConnectionProfileID != nil {
		if p, err := s.store.GetConnectionProfile(r.Context(), *batch.ConnectionProfileID); err == nil {
			cfg = recon.ConfigFromProfile(p)
		}
	}
	glRows, err := s.store.GetBatchRows(r.Context(), batchID, models.SourceGL)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	finRows, err := s.store.GetBatchRows(r.Context(), batchID, models.SourceFineract)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	threeWayRun, flagCount, err := s.runThreeWayRecon(r.Context(), batchID, cfg, glRows, finRows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = s.store.UpdateBatchStatus(r.Context(), batchID, models.BatchReconComplete, nil)

	resp := map[string]any{
		"status":          "three_way_complete",
		"ledger_rows":     len(ledgerResult.Rows),
		"three_way_flags": flagCount,
		"ledger_file_ref": ledgerPath,
	}
	if threeWayRun != nil {
		resp["three_way_run_id"] = threeWayRun.ID
		resp["three_way_counts"] = threeWayRun.Counts
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) changesExport(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	runID, err := uuid.Parse(chi.URLParam(r, "run_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	run, err := s.store.GetRun(r.Context(), runID)
	if err != nil || run.BatchID != batchID {
		writeError(w, http.StatusNotFound, fmt.Errorf("run not found"))
		return
	}
	var counts recon.RunCounts
	_ = json.Unmarshal(run.Counts, &counts)
	exp, err := s.exportGen.GenerateRunChanges(r.Context(), batchID, runID, run.StartedAt, counts.SupersededFlagIDs, counts.FlagsInserted, counts.FlagsUpdated)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, exp)
}

func (s *Server) runLoanIntegrity(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	finRows, err := s.store.GetBatchRows(r.Context(), batchID, models.SourceFineract)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	timelines := recon.BuildTimelinesFromTransactions(batchID, finRows)
	if err := s.store.UpsertLoanTimelines(r.Context(), timelines); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	stored, err := s.store.ListLoanTimelines(r.Context(), batchID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	flags := recon.ClassifyLoanIntegrity(batchID, stored)
	runSvc := recon.NewRunService(s.store)
	if _, err := runSvc.UpsertLoanIntegrityFlags(r.Context(), batchID, flags); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"timelines": len(stored),
		"flags":     len(flags),
	})
}

func (s *Server) runBatchDryRun(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	review, err := s.actionSvc.RunBatchDryRun(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

func (s *Server) getBatchDryRun(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	review, err := s.actionSvc.GetBatchDryRunReview(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, review)
}

func (s *Server) approveBatchDryRun(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		ApprovedBy  string      `json:"approved_by"`
		IssueCodes  []string    `json:"issue_codes"`
		LoanIDs     []string    `json:"loan_ids"`
		FlagIDs     []uuid.UUID `json:"flag_ids"`
		ActionIDs   []uuid.UUID `json:"action_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.ApprovedBy == "" {
		req.ApprovedBy = "operator"
	}
	result, err := s.actionSvc.ApproveBatchActions(r.Context(), batchID, actions.BatchApproveOptions{
		ApprovedBy: req.ApprovedBy,
		IssueCodes: req.IssueCodes,
		LoanIDs:    req.LoanIDs,
		FlagIDs:    req.FlagIDs,
		ActionIDs:  req.ActionIDs,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) executeBatchDryRun(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		ApprovedBy  string      `json:"approved_by"`
		FailFast    bool        `json:"fail_fast"`
		IssueCodes  []string    `json:"issue_codes"`
		LoanIDs     []string    `json:"loan_ids"`
		FlagIDs     []uuid.UUID `json:"flag_ids"`
		ActionIDs   []uuid.UUID `json:"action_ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.ApprovedBy == "" {
		req.ApprovedBy = "operator"
	}
	if err := s.ensureFineractClientForBatch(r.Context(), batchID); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.actionSvc.ExecuteBatchDryRun(r.Context(), batchID, actions.BatchExecuteOptions{
		ApprovedBy: req.ApprovedBy,
		FailFast:   req.FailFast,
		IssueCodes: req.IssueCodes,
		LoanIDs:    req.LoanIDs,
		FlagIDs:    req.FlagIDs,
		ActionIDs:  req.ActionIDs,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) exportBatch(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	exp, err := s.exportGen.Generate(r.Context(), batchID, exports.Options{
		ExcludeUnassociated: r.URL.Query().Get("exclude_unassociated") == "true",
		IncludeAllStatuses:  r.URL.Query().Get("include_all_statuses") == "true",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, exp)
}

func (s *Server) exportBatchOverview(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	exp, err := s.exportGen.GenerateOverview(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, exp)
}

func (s *Server) exportBatchMQ(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	issueCode := r.URL.Query().Get("issue_code")
	result, err := s.mqExportGen.Generate(r.Context(), batchID, issueCode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) finalizeBatch(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	batch, err := s.store.GetBatch(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}

	run, _ := s.store.CreateRun(r.Context(), batchID, models.RunTypeFinalize)
	var runID *uuid.UUID
	if run != nil {
		runID = &run.ID
	}

	exp, err := s.exportGen.GenerateFinal(r.Context(), batchID, runID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	if batch.Status != models.BatchFinalized {
		_ = s.store.UpdateBatchStatus(r.Context(), batchID, models.BatchFinalized, nil)
	}
	_ = s.positionSvc.SnapshotDaily(r.Context(), time.Now().UTC())

	if run != nil {
		counts, _ := json.Marshal(map[string]string{"export_id": exp.ID.String()})
		_ = s.store.CompleteRun(r.Context(), run.ID, models.RunStatusCompleted, counts, nil)
	}

	writeJSON(w, http.StatusOK, exp)
}

func (s *Server) batchSummary(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	summary, err := s.positionSvc.BatchSummary(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) listFlags(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	issueCode := r.URL.Query().Get("issue_code")
	limit := parseQueryInt(r, "limit", 0)
	offset := parseQueryInt(r, "offset", 0)
	sortField := r.URL.Query().Get("sort")
	sortDir := r.URL.Query().Get("sort_dir")

	if limit > 0 {
		flags, err := s.store.ListFlagsPage(r.Context(), batchID, issueCode, limit, offset, sortField, sortDir)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		total, err := s.store.CountFlags(r.Context(), batchID, issueCode)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"flags":  flags,
			"total":  total,
			"limit":  limit,
			"offset": offset,
		})
		return
	}

	flags, err := s.store.ListFlags(r.Context(), batchID, issueCode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, flags)
}

func (s *Server) getFlag(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	flag, err := s.store.GetFlag(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	actions, _ := s.store.ListActions(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"flag": flag, "actions": actions})
}

func (s *Server) proposeAction(w http.ResponseWriter, r *http.Request) {
	flagID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req actions.ProposeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.FlagID = flagID
	if req.DryRun == false && r.URL.Query().Get("dry_run") != "false" {
		req.DryRun = true
	}
	action, err := s.actionSvc.Propose(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, action)
}

func (s *Server) approveAction(w http.ResponseWriter, r *http.Request) {
	actionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		ApprovedBy string `json:"approved_by"`
		Execute    bool   `json:"execute"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.ApprovedBy == "" {
		req.ApprovedBy = "operator"
	}
	action, err := s.store.GetAction(r.Context(), actionID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	flag, err := s.store.GetFlag(r.Context(), action.FlagID)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if req.Execute {
		if err := s.ensureFineractClientForBatch(r.Context(), flag.BatchID); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	action, err = s.actionSvc.Approve(r.Context(), actionID, req.ApprovedBy, req.Execute)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, action)
}

func (s *Server) rejectAction(w http.ResponseWriter, r *http.Request) {
	actionID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.actionSvc.Reject(r.Context(), actionID); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "rejected"})
}

func (s *Server) listExports(w http.ResponseWriter, r *http.Request) {
	batchID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	exports, err := s.store.ListExports(r.Context(), batchID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if exports == nil {
		exports = []models.ReconExport{}
	}
	writeJSON(w, http.StatusOK, exports)
}

func (s *Server) downloadExport(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	exp, err := s.store.GetExport(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	path := exp.FileRef
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("export file not found"))
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
	http.ServeFile(w, r, path)
}

func (s *Server) cumulativePosition(w http.ResponseWriter, r *http.Request) {
	pos, err := s.positionSvc.Cumulative(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, pos)
}

func (s *Server) agingReport(w http.ResponseWriter, r *http.Request) {
	report, err := s.positionSvc.Aging(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) snapshotPosition(w http.ResponseWriter, r *http.Request) {
	if err := s.positionSvc.SnapshotDaily(r.Context(), time.Now().UTC()); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "snapshot_created"})
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListAutomationRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	var rule models.AutomationRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := rules.Validate(&rule); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	created, err := s.store.CreateAutomationRule(r.Context(), &rule)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var rule models.AutomationRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rule.ID = id
	if err := rules.Validate(&rule); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.store.UpdateAutomationRule(r.Context(), &rule)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.DeleteAutomationRule(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ruleSchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, rules.RuleSchema())
}

func (s *Server) previewBulk(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	preview, err := s.rulesEngine.PreviewBulk(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func saveUploadedFile(src io.Reader, dest string) error {
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, src)
	return err
}

func parseQueryInt(r *http.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// InitDefaultRules seeds default automation rules if none exist.
func (s *Server) InitDefaultRules(ctx context.Context) error {
	existing, err := s.store.ListAutomationRules(ctx)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}
	for _, rule := range rules.DefaultRules() {
		r := rule
		if _, err := s.store.CreateAutomationRule(ctx, &r); err != nil {
			return err
		}
	}
	return nil
}
