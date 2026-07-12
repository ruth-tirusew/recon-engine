package models

import (
	"strings"
	"time"
)

type ExcludedReconPeriod struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason,omitempty"`
}

type ReconExclusions struct {
	ExcludedReconPeriods []ExcludedReconPeriod `json:"excluded_recon_periods,omitempty"`
	IncludedGLTrnCodes   []string              `json:"included_gl_trn_codes,omitempty"`
	ExcludedGLTrnCodes   []string              `json:"excluded_gl_trn_codes,omitempty"`
}

func normalizeTrnCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (e ReconExclusions) GLTrnCodeInScope(code string) bool {
	code = normalizeTrnCode(code)
	if len(e.IncludedGLTrnCodes) > 0 {
		for _, c := range e.IncludedGLTrnCodes {
			if normalizeTrnCode(c) == code {
				return true
			}
		}
		return false
	}
	for _, c := range e.ExcludedGLTrnCodes {
		if normalizeTrnCode(c) == code {
			return false
		}
	}
	return true
}

func (e ReconExclusions) IsDateExcluded(t time.Time) (bool, string) {
	if t.IsZero() {
		return false, ""
	}
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for _, p := range e.ExcludedReconPeriods {
		from, err1 := time.Parse("2006-01-02", strings.TrimSpace(p.From))
		to, err2 := time.Parse("2006-01-02", strings.TrimSpace(p.To))
		if err1 != nil || err2 != nil {
			continue
		}
		from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
		to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
		if !d.Before(from) && !d.After(to) {
			return true, p.Reason
		}
	}
	return false, ""
}

func EffectiveGLTrnCode(g GLTransaction) string {
	if code := normalizeTrnCode(g.TrnCode); code != "" {
		return code
	}
	return normalizeTrnCode(g.Narration)
}
