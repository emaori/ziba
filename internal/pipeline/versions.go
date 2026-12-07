package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/emaori/ziba/internal/config"
)

// Versions fingerprints the actual production instructions and schemas. A
// replay can identify changed requests without claiming to test a new model.
type Versions struct {
	Prompts string `json:"prompts"`
	Schema  string `json:"schema"`
}

func SpecificationVersions(interests config.Interests) Versions {
	return Versions{
		Prompts: fingerprint([]string{assessSystemPrompt(interests), summarySystemPrompt(interests, false), summarySystemPrompt(interests, true)}),
		Schema:  fingerprint([]any{assessmentSchema(interests), forStrictMode(assessmentSchema(interests))}),
	}
}

func fingerprint(value any) string {
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
