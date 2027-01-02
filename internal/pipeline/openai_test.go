package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go/v3"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
)

// A model name is required. OpenAI renames and retires models faster than a
// constant here could follow, so a stale default would fail at the first real
// article with an error about an unknown model rather than at startup.
func TestNewOpenAIRequiresModels(t *testing.T) {
	tests := []struct {
		name string
		opts OpenAIOptions
		want string
	}{
		{"no key", OpenAIOptions{FastModel: "a", CapableModel: "b"}, "OPENAI_API_KEY"},
		{"no fast model", OpenAIOptions{APIKey: "k", CapableModel: "b"}, "ZIBA_FAST_MODEL"},
		{"no capable model", OpenAIOptions{APIKey: "k", FastModel: "a"}, "ZIBA_CAPABLE_MODEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewOpenAI(tt.opts)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not name %s", err, tt.want)
			}
		})
	}

	if _, err := NewOpenAI(OpenAIOptions{APIKey: "k", FastModel: "a", CapableModel: "b"}); err != nil {
		t.Errorf("a complete configuration was refused: %v", err)
	}
}

// Omit temperature for the model families we tune with reasoning effort.
func TestTemperatureIsOmittedForReasoningModels(t *testing.T) {
	tests := []struct {
		model string
		send  bool
	}{
		{"gpt-4o-mini", true},
		{"gpt-4o", true},
		{"gpt-5.6", false},
		{"gpt-5.6-luna", false},
		{"gpt-5", false},
		{"gpt-6-luna", false},
		{"gpt-6.1-terra", false},
		{"o4-mini", false},
		{"o3", false},
		{"o1-preview", false},
	}
	for _, tt := range tests {
		value, send := temperature(tt.model)
		if send != tt.send {
			t.Errorf("temperature(%q) sent = %v, want %v", tt.model, send, tt.send)
		}
		if send && value != 0 {
			t.Errorf("temperature(%q) = %v, want 0: scoring should not vary between runs", tt.model, value)
		}
	}
}

// Strict mode refuses several keywords the shared schema uses. They have to be
// dropped for this provider, and the ones that matter have to survive.
func TestForStrictMode(t *testing.T) {
	schema := forStrictMode(assessmentSchema(schemaInterests()))
	properties := schema["properties"].(map[string]any)

	categories := properties["categories"].(map[string]any)
	for _, refused := range unsupportedByStrict {
		if _, present := categories[refused]; present {
			t.Errorf("categories still carries %q, which strict mode refuses", refused)
		}
	}
	score := properties["relevance"].(map[string]any)
	for _, refused := range unsupportedByStrict {
		if _, present := score[refused]; present {
			t.Errorf("score still carries %q, which strict mode refuses", refused)
		}
	}

	// What must survive: the model still cannot invent a category, add a field,
	// or leave one out.
	if schema["additionalProperties"] != false {
		t.Error("additionalProperties is no longer false")
	}
	if len(schema["required"].([]string)) != len(properties) {
		t.Errorf("required = %v, want every field", schema["required"])
	}
	items := categories["items"].(map[string]any)
	if _, ok := items["enum"].([]string); !ok {
		t.Error("the category enum was stripped; the model could invent one")
	}

	// And the original is untouched, since Anthropic honours those keywords.
	original := assessmentSchema(schemaInterests())["properties"].(map[string]any)
	if _, present := original["relevance"].(map[string]any)["maximum"]; !present {
		t.Error("stripping mutated the shared schema instead of copying it")
	}
}

// Both providers must answer the same question, or comparing them measures the
// prompts rather than the models.
func TestAssessmentPromptExplainsIndependentScores(t *testing.T) {
	prompt := assessSystemPrompt(schemaInterests())
	for _, instruction := range []string{"RELEVANCE", "READING VALUE", "reading_value must be null", "FastEndpoints", "never guarantees a match", "do not generate a blended score"} {
		if !strings.Contains(prompt, instruction) {
			t.Errorf("missing instruction: %s", instruction)
		}
	}
}

// Send effort only to reasoning models and let the provider choose when unset.
// Sampling-tuned models receive temperature instead.
func TestReasoningEffortGoesOnlyToModelsThatReason(t *testing.T) {
	tests := []struct {
		name       string
		model      string
		effort     config.ReasoningEffort
		wantEffort string
		wantTemp   bool
	}{
		{"a reasoning model takes the effort", "gpt-5.6-luna", config.EffortLow, "low", false},
		{"unset leaves the choice to the provider", "gpt-5.6-terra", "", "", false},
		{"a model with a temperature is not sent an effort", "gpt-4o-mini", config.EffortLow, "", true},
		{"the o-series reasons too", "o4-mini", config.EffortMinimal, "minimal", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var params openai.ChatCompletionNewParams
			tune(&params, tt.model, tt.effort)

			if got := string(params.ReasoningEffort); got != tt.wantEffort {
				t.Errorf("reasoning_effort = %q, want %q", got, tt.wantEffort)
			}
			if got := params.Temperature.Valid(); got != tt.wantTemp {
				t.Errorf("temperature sent = %v, want %v", got, tt.wantTemp)
			}
		})
	}
}

func TestGPT6RequestsUseStageModelsAndEfforts(t *testing.T) {
	requests := []struct {
		model   string
		effort  string
		content string
	}{
		{
			model: "gpt-6-luna", effort: "low",
			content: `{"categories":["AI"],"entities":[],"tone":"analysis","content_quality":"complete","content_reason":"Complete article.","relevance":80,"reading_value":80,"reason":"Relevant findings."}`,
		},
		{
			model: "gpt-6.1-terra", effort: "none",
			content: "The study found no benefit.",
		},
	}

	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if calls >= len(requests) {
			t.Fatal("unexpected OpenAI request")
		}
		want := requests[calls]
		calls++
		var body struct {
			Model       string          `json:"model"`
			Effort      string          `json:"reasoning_effort"`
			Temperature json.RawMessage `json:"temperature"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != want.model || body.Effort != want.effort || body.Temperature != nil {
			t.Errorf("request %d: model=%q effort=%q temperature=%s, want %q/%q with temperature omitted",
				calls, body.Model, body.Effort, body.Temperature, want.model, want.effort)
		}
		return providerReply("OpenAI", want.content, "stop"), nil
	})}

	analyzer, err := NewOpenAI(OpenAIOptions{
		APIKey: "test-key", FastModel: "gpt-6-luna", CapableModel: "gpt-6.1-terra",
		FastEffort: config.EffortLow, CapableEffort: config.EffortNone,
		Interests: schemaInterests(), HTTPClient: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	article := domain.Article{Title: "Study results", FullText: "The study found no benefit."}
	assessment, err := analyzer.Assess(context.Background(), article)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := analyzer.Summarize(context.Background(), summaryInput(article, assessment.ContentQuality)); err != nil {
		t.Fatal(err)
	}
	if calls != len(requests) {
		t.Errorf("sent %d requests, want %d", calls, len(requests))
	}
}

// The category limit has to be stated in words, not only in the schema.
//
// maxItems is one of the keywords OpenAI's strict mode refuses, so it is
// stripped before the request is sent and the model is told nothing. The first
// real call returned four categories for an article that was squarely about
// one. Anthropic honours the schema, so without this the same article would be
// filed under a different number of interests depending on which company
// answered — the divergence that sharing the prompts exists to prevent.
func TestTheCategoryLimitSurvivesStrictMode(t *testing.T) {
	interests := schemaInterests()

	prompt := assessSystemPrompt(interests)
	if !strings.Contains(prompt, fmt.Sprintf("at most %d", maxCategories)) {
		t.Errorf("the assessment prompt never states the limit of %d categories", maxCategories)
	}

	// And in the one place a description survives stripping.
	stripped := forStrictMode(assessmentSchema(interests))
	categories := stripped["properties"].(map[string]any)["categories"].(map[string]any)
	if _, present := categories["maxItems"]; present {
		t.Fatal("maxItems survived; strict mode would refuse the call")
	}
	description, _ := categories["description"].(string)
	if !strings.Contains(description, fmt.Sprintf("at most %d", maxCategories)) {
		t.Errorf("the categories description does not state the limit: %q", description)
	}

	// Anthropic still gets the enforceable version.
	full := assessmentSchema(interests)["properties"].(map[string]any)["categories"].(map[string]any)
	if full["maxItems"] != maxCategories {
		t.Errorf("maxItems = %v, want %d", full["maxItems"], maxCategories)
	}

}
