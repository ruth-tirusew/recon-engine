package actions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/google/uuid"

	"github.com/kifiya/recon/internal/fineract"
)

func ActionIdempotencyKey(flagID uuid.UUID, actionType string, payload json.RawMessage) string {
	var ap fineract.ActionPayload
	_ = json.Unmarshal(payload, &ap)
	ap.DryRun = true
	canonical, _ := json.Marshal(ap)
	base := flagID.String() + ":" + actionType + ":"
	sum := sha256.Sum256(append([]byte(base), canonical...))
	return hex.EncodeToString(sum[:16])
}

func AttemptIdempotencyKey(actionID uuid.UUID, payload json.RawMessage) string {
	var body map[string]any
	_ = json.Unmarshal(payload, &body)
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	canonical := make(map[string]any, len(body))
	for _, k := range keys {
		canonical[k] = body[k]
	}
	b, _ := json.Marshal(canonical)
	base := actionID.String() + ":"
	sum := sha256.Sum256(append([]byte(base), b...))
	return hex.EncodeToString(sum[:16])
}
