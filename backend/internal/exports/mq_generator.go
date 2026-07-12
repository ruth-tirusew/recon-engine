package exports

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/cbs"
	"github.com/kifiya/recon/internal/models"
	"github.com/kifiya/recon/internal/repository"
)

type MQGenerator struct {
	store      *repository.Store
	exportsDir string
}

func NewMQGenerator(store *repository.Store, exportsDir string) *MQGenerator {
	return &MQGenerator{store: store, exportsDir: exportsDir}
}

type MQManifestEntry struct {
	File      string `json:"file"`
	FlagID    string `json:"flag_id"`
	IssueCode string `json:"issue_code"`
	Queue     string `json:"queue"`
	Procedure string `json:"procedure"`
	DryRun    bool   `json:"dry_run"`
}

type MQExportResult struct {
	Export    *models.ReconExport `json:"export"`
	Directory string              `json:"directory,omitempty"`
	Manifest  []MQManifestEntry   `json:"manifest"`
	Count     int                 `json:"count"`
}

func (g *MQGenerator) Generate(ctx context.Context, batchID uuid.UUID, issueFilter string) (*MQExportResult, error) {
	flags, err := g.store.ListFlags(ctx, batchID, issueFilter)
	if err != nil {
		return nil, err
	}

	dir := filepath.Join(g.exportsDir, fmt.Sprintf("batch_%s_mq", batchID.String()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	var manifest []MQManifestEntry
	seq := 0
	for _, flag := range flags {
		if flag.Status != models.FlagOpen && flag.Status != models.FlagAwaitingGLPosting {
			continue
		}
		actions, err := g.store.ListActions(ctx, flag.ID)
		if err != nil {
			continue
		}
		var action *models.ReconAction
		for i := range actions {
			a := actions[i]
			if a.ActionType == "cbs_mq_reconciliation" || a.ActionType == "cbs_mq_revert_transfer" {
				action = &a
				break
			}
		}
		if action == nil {
			payload, actionType, err := cbs.BuildPayloadForFlag(&flag)
			if err != nil {
				continue
			}
			action = &models.ReconAction{
				ActionType:  actionType,
				PayloadJSON: payload,
			}
		}

		env, err := cbs.EnvelopeFromActionPayload(action.PayloadJSON)
		if err != nil {
			continue
		}
		env.FlagID = flag.ID.String()
		env.IssueCode = flag.IssueCode
		env.DryRun = true

		seq++
		filename := fmt.Sprintf("%03d_%s_%s.json", seq, env.Headers["procedure"], flag.ID.String())
		path := filepath.Join(dir, filename)
		b, _ := json.MarshalIndent(env, "", "  ")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			return nil, err
		}
		manifest = append(manifest, MQManifestEntry{
			File:      filename,
			FlagID:    flag.ID.String(),
			IssueCode: flag.IssueCode,
			Queue:     env.Queue,
			Procedure: env.Headers["procedure"],
			DryRun:    true,
		})
	}

	manifestPath := filepath.Join(dir, "manifest.json")
	manifestDoc := map[string]any{
		"batch_id":     batchID.String(),
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"entries":      manifest,
	}
	mb, _ := json.MarshalIndent(manifestDoc, "", "  ")
	if err := os.WriteFile(manifestPath, mb, 0o644); err != nil {
		return nil, err
	}

	zipName := fmt.Sprintf("batch_%s_mq.zip", batchID.String())
	zipPath := filepath.Join(g.exportsDir, zipName)
	if err := zipDirectory(dir, zipPath); err != nil {
		return nil, err
	}
	zipBytes, err := os.ReadFile(zipPath)
	if err != nil {
		return nil, err
	}
	contentHash := hashBytes(zipBytes)
	scopeKey := "mq"
	if issueFilter != "" {
		scopeKey = "mq:" + issueFilter
	}
	if existing, err := g.store.FindExportByScopeHash(ctx, batchID, scopeKey, contentHash); err == nil {
		absDir, _ := filepath.Abs(dir)
		return &MQExportResult{
			Export:    existing,
			Directory: absDir,
			Manifest:  manifest,
			Count:     len(manifest),
		}, nil
	}

	absZip, err := filepath.Abs(zipPath)
	if err != nil {
		absZip = zipPath
	}
	exp, err := g.store.CreateExportRecord(ctx, batchID, absZip, "mq", scopeKey, contentHash, nil)
	if err != nil {
		return nil, err
	}

	absDir, _ := filepath.Abs(dir)
	return &MQExportResult{
		Export:    exp,
		Directory: absDir,
		Manifest:  manifest,
		Count:     len(manifest),
	}, nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func zipDirectory(srcDir, destZip string) error {
	out, err := os.Create(destZip)
	if err != nil {
		return err
	}
	defer out.Close()

	w := zip.NewWriter(out)
	defer w.Close()

	return filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		entry, err := w.Create(rel)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(entry, f)
		return err
	})
}

func (g *MQGenerator) GenerateFromActions(ctx context.Context, batchID uuid.UUID) (*MQExportResult, error) {
	return g.Generate(ctx, batchID, "")
}
