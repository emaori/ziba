package pipeline

import (
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/config"
)

func schemaInterests() config.Interests {
	return config.Interests{
		Threshold: 60,
		Topics:    []config.Interest{{Topic: "AI", Priority: 1}, {Topic: ".NET", Priority: 2}},
	}
}

func TestAssessmentSchema(t *testing.T) {
	schema := assessmentSchema(schemaInterests())
	properties := schema["properties"].(map[string]any)
	for _, field := range schema["required"].([]string) {
		if _, ok := properties[field]; !ok {
			t.Errorf("required field %s has no definition", field)
		}
	}
	for _, field := range []string{"categories", "relevance", "reading_value"} {
		if _, ok := properties[field]; !ok {
			t.Errorf("missing %s", field)
		}
	}
	if _, ok := properties["score"]; ok {
		t.Error("the model is asked for a blended score")
	}
	types := properties["reading_value"].(map[string]any)["type"].([]string)
	if len(types) != 2 || types[1] != "null" {
		t.Fatalf("reading value cannot be unknown: %v", types)
	}
}

// The categories the model is allowed to choose are the reader's own, so the
// tab bar stays stable and is never the model's invention.
func TestAssessmentSchemaConstrainsCategoriesToTheInterests(t *testing.T) {
	schema := assessmentSchema(schemaInterests())
	categories := schema["properties"].(map[string]any)["categories"].(map[string]any)
	items := categories["items"].(map[string]any)

	got, ok := items["enum"].([]string)
	if !ok {
		t.Fatalf("categories items have no enum: %v", items)
	}
	if len(got) != 2 || got[0] != "AI" || got[1] != ".NET" {
		t.Errorf("enum = %v, want the configured interests", got)
	}
}

// No provider carries a default model name. A name in code is a claim about
// what exists, made once and never revisited, and a stale one fails at the
// first real article rather than at startup.
func TestNewClaudeRequiresModels(t *testing.T) {
	tests := []struct {
		name string
		opts ClaudeOptions
		want string
	}{
		{"no key", ClaudeOptions{FastModel: "a", CapableModel: "b"}, "ANTHROPIC_API_KEY"},
		{"no fast model", ClaudeOptions{APIKey: "k", CapableModel: "b"}, "ZIBA_FAST_MODEL"},
		{"no capable model", ClaudeOptions{APIKey: "k", FastModel: "a"}, "ZIBA_CAPABLE_MODEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewClaude(tt.opts)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not name %s", err, tt.want)
			}
		})
	}

	if _, err := NewClaude(ClaudeOptions{APIKey: "k", FastModel: "a", CapableModel: "b"}); err != nil {
		t.Errorf("a complete configuration was refused: %v", err)
	}
}
