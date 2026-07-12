package exports

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/models"
)

var overviewHeaders = []string{
	"bank_account_number", "gl_total", "fineract_total", "total_payable",
	"variance(fineract-gl)", "gl_reference",
}

const overviewMaxRefs = 50

type overviewAccount struct {
	glTotal       float64
	finTotal      float64
	payableByLoan map[string]float64
	glRefs        []string
	glRefSeen     map[string]struct{}
}

func (a *overviewAccount) addGLRef(ref string) {
	if ref == "" {
		return
	}
	if a.glRefSeen == nil {
		a.glRefSeen = make(map[string]struct{})
	}
	if _, ok := a.glRefSeen[ref]; ok {
		return
	}
	a.glRefSeen[ref] = struct{}{}
	a.glRefs = append(a.glRefs, ref)
}

func (a *overviewAccount) totalPayable() float64 {
	var sum float64
	for _, v := range a.payableByLoan {
		sum += v
	}
	return sum
}

func (a *overviewAccount) glReferences() string {
	if len(a.glRefs) <= overviewMaxRefs {
		return strings.Join(a.glRefs, ";")
	}
	shown := strings.Join(a.glRefs[:overviewMaxRefs], ";")
	return fmt.Sprintf("%s (+%d more)", shown, len(a.glRefs)-overviewMaxRefs)
}

// GenerateOverview produces a per-bank-account summary export: GL total,
// Fineract total, loan total_payable, Fineract-minus-GL variance, and the GL
// references that make up the GL total. Accounts are the loan-associated bank
// accounts (Fineract gl_account_mapping); GL totals honour the batch's
// trn_code exclusions so they match the reconciliation engine.
func (g *Generator) GenerateOverview(ctx context.Context, batchID uuid.UUID) (*models.ReconExport, error) {
	exclusions := g.batchExclusions(ctx, batchID)

	finRows, err := g.store.GetBatchRows(ctx, batchID, models.SourceFineract)
	if err != nil {
		return nil, err
	}
	glRows, err := g.store.GetBatchRows(ctx, batchID, models.SourceGL)
	if err != nil {
		return nil, err
	}

	accounts := make(map[string]*overviewAccount)
	get := func(acct string) *overviewAccount {
		a := accounts[acct]
		if a == nil {
			a = &overviewAccount{payableByLoan: make(map[string]float64)}
			accounts[acct] = a
		}
		return a
	}

	for _, r := range finRows {
		var f models.FineractTransaction
		if err := json.Unmarshal(r.NormalizedRow, &f); err != nil {
			continue
		}
		if f.GLAccountMapping == "" {
			continue
		}
		a := get(f.GLAccountMapping)
		if _, seen := a.payableByLoan[f.LoanID]; !seen {
			a.payableByLoan[f.LoanID] = f.TotalPayable
		}
		if f.HasRepayment() {
			a.finTotal += f.Amount
		}
	}

	for _, r := range glRows {
		var gl models.GLTransaction
		if err := json.Unmarshal(r.NormalizedRow, &gl); err != nil {
			continue
		}
		a := accounts[gl.AccountCode]
		if a == nil {
			// Only report GL against loan-associated bank accounts.
			continue
		}
		if !exclusions.GLTrnCodeInScope(models.EffectiveGLTrnCode(gl)) {
			continue
		}
		a.glTotal += gl.Amount
		a.addGLRef(gl.ReferenceID)
	}

	acctKeys := make([]string, 0, len(accounts))
	for k := range accounts {
		acctKeys = append(acctKeys, k)
	}
	sort.Strings(acctKeys)

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(overviewHeaders); err != nil {
		return nil, err
	}
	for _, acct := range acctKeys {
		a := accounts[acct]
		payable := a.totalPayable()
		variance := a.finTotal - a.glTotal
		row := []string{
			acct,
			fmt.Sprintf("%.2f", a.glTotal),
			fmt.Sprintf("%.2f", a.finTotal),
			fmt.Sprintf("%.2f", payable),
			fmt.Sprintf("%.2f", variance),
			a.glReferences(),
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}

	contentHash := hashContent(buf.Bytes())
	scopeKey := "overview"
	if existing, err := g.store.FindExportByScopeHash(ctx, batchID, scopeKey, contentHash); err == nil {
		return existing, nil
	}

	if err := os.MkdirAll(g.exportsDir, 0o755); err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("batch_%s_overview_%s.csv", batchID.String(), time.Now().UTC().Format("20060102T150405"))
	path := filepath.Join(g.exportsDir, filename)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return g.store.CreateExportRecord(ctx, batchID, absPath, "overview", scopeKey, contentHash, nil)
}

func (g *Generator) batchExclusions(ctx context.Context, batchID uuid.UUID) models.ReconExclusions {
	batch, err := g.store.GetBatch(ctx, batchID)
	if err != nil || batch.ConnectionProfileID == nil {
		return models.ReconExclusions{}
	}
	p, err := g.store.GetConnectionProfile(ctx, *batch.ConnectionProfileID)
	if err != nil {
		return models.ReconExclusions{}
	}
	return p.ReconExclusions
}
