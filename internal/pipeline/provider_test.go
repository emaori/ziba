package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/domain"
)

func providerForTest(t *testing.T, name string, transport roundTripperFunc) Analyzer {
	t.Helper()
	client := &http.Client{Transport: transport}
	var analyzer Analyzer
	var err error
	if name == "OpenAI" {
		analyzer, err = NewOpenAI(OpenAIOptions{
			APIKey: "test-key", FastModel: "fast", CapableModel: "capable",
			Interests: schemaInterests(), HTTPClient: client,
		})
	} else {
		analyzer, err = NewClaude(ClaudeOptions{
			APIKey: "test-key", FastModel: "fast", CapableModel: "capable",
			Interests: schemaInterests(), HTTPClient: client,
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	return analyzer
}

func providerReply(name, content, reason string) *http.Response {
	var reply any
	if name == "OpenAI" {
		reply = map[string]any{
			"choices": []any{map[string]any{
				"message":       map[string]any{"role": "assistant", "content": content},
				"finish_reason": reason,
			}},
			"usage": map[string]int{"prompt_tokens": 11, "completion_tokens": 7},
		}
	} else {
		reply = map[string]any{
			"content":     []any{map[string]any{"type": "text", "text": content}},
			"stop_reason": reason,
			"usage":       map[string]int{"input_tokens": 11, "output_tokens": 7},
		}
	}
	data, _ := json.Marshal(reply)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(data))),
	}
}

func requestArticleText(t *testing.T, req *http.Request) string {
	t.Helper()
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	for _, message := range body.Messages {
		if message.Role != "user" {
			continue
		}
		var text string
		if err := json.Unmarshal(message.Content, &text); err == nil {
			return text
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(message.Content, &blocks); err != nil {
			t.Fatal(err)
		}
		for _, block := range blocks {
			text += block.Text
		}
		return text
	}
	t.Fatal("request has no user message")
	return ""
}

func TestProvidersSendFullStoredArticle(t *testing.T) {
	a := domain.Article{
		Title: "A study with a late conclusion", Author: "A researcher",
		URL:      "https://example.com/study",
		FullText: strings.Repeat("Evidence with Unicode: 世界.\n", 1000) + "FINAL FINDING: the treatment failed.",
	}
	for _, name := range []string{"OpenAI", "Claude"} {
		t.Run(name, func(t *testing.T) {
			var sent string
			content := `{"categories":["AI"],"entities":[],"tone":"analysis","content_quality":"complete","content_reason":"Full article.","relevance":80,"reading_value":80,"reason":"Relevant research."}`
			reason := "stop"
			if name == "Claude" {
				reason = "end_turn"
			}
			analyzer := providerForTest(t, name, func(req *http.Request) (*http.Response, error) {
				sent = requestArticleText(t, req)
				return providerReply(name, content, reason), nil
			})
			if _, err := analyzer.Assess(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(sent, a.FullText) {
				t.Error("assessment request omitted stored text after the former 12,000-character cutoff")
			}
			content = "The treatment failed."
			for _, quality := range []domain.ContentQuality{
				domain.ContentComplete, domain.ContentLimited, domain.ContentMismatched, domain.ContentUnavailable,
			} {
				t.Run(string(quality), func(t *testing.T) {
					if _, _, err := analyzer.Summarize(context.Background(), a, Assessment{ContentQuality: quality}); err != nil {
						t.Fatal(err)
					}
					wantBody := quality == domain.ContentComplete || quality == domain.ContentLimited
					if strings.Contains(sent, a.FullText) != wantBody {
						t.Errorf("summary request includes full body = %v, want %v", !wantBody, wantBody)
					}
					if !strings.Contains(sent, a.Title) || !strings.Contains(sent, a.Author) || !strings.Contains(sent, a.URL) {
						t.Error("summary request lost article metadata")
					}
				})
			}
		})
	}
}

func TestProvidersRejectIncompleteSummariesAndKeepUsage(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"OpenAI", "length"}, {"OpenAI", "content_filter"},
		{"Claude", "max_tokens"}, {"Claude", "model_context_window_exceeded"}, {"Claude", "refusal"},
	} {
		t.Run(tc.name+"/"+tc.reason, func(t *testing.T) {
			analyzer := providerForTest(t, tc.name, func(*http.Request) (*http.Response, error) {
				return providerReply(tc.name, "A summary cut off before its conclusion", tc.reason), nil
			})
			summary, usage, err := analyzer.Summarize(context.Background(), domain.Article{FullText: "Article body."}, Assessment{})
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("error = %v, want the stop reason %q", err, tc.reason)
			}
			if summary != "" {
				t.Errorf("incomplete summary returned: %q", summary)
			}
			if usage != (Usage{Input: 11, Output: 7}) {
				t.Errorf("usage = %+v, want charged tokens retained", usage)
			}
		})
	}
}

func TestProviderInputSafetyLimit(t *testing.T) {
	for _, name := range []string{"OpenAI", "Claude"} {
		for _, tc := range []struct {
			label   string
			count   int
			quality domain.ContentQuality
			want    domain.ContentQuality
		}{
			{"below cap", maxArticleRunes - 1, domain.ContentComplete, domain.ContentComplete},
			{"at cap", maxArticleRunes, domain.ContentComplete, domain.ContentComplete},
			{"above cap", maxArticleRunes + 1, domain.ContentComplete, domain.ContentLimited},
			{"mismatched", maxArticleRunes + 1, domain.ContentMismatched, domain.ContentMismatched},
			{"unavailable", maxArticleRunes + 1, domain.ContentUnavailable, domain.ContentUnavailable},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				a := domain.Article{Title: "Long article", FullText: strings.Repeat("界", tc.count)}
				var sent string
				content, _ := json.Marshal(map[string]any{
					"categories": []string{"AI"}, "entities": []string{}, "tone": "analysis",
					"relevance": 80, "reading_value": 80, "reason": "Relevant.", "content_quality": tc.quality, "content_reason": "Model judgement.",
				})
				reason := "stop"
				if name == "Claude" {
					reason = "end_turn"
				}
				analyzer := providerForTest(t, name, func(req *http.Request) (*http.Response, error) {
					sent = requestArticleText(t, req)
					return providerReply(name, string(content), reason), nil
				})
				as, err := analyzer.Assess(context.Background(), a)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Count(sent, "界"); got != min(tc.count, maxArticleRunes) {
					t.Errorf("sent %d Unicode characters, want %d", got, min(tc.count, maxArticleRunes))
				}
				if strings.Contains(sent, "[truncated]") != (tc.count > maxArticleRunes) {
					t.Error("truncation marker does not match input coverage")
				}
				if as.ContentQuality != tc.want {
					t.Errorf("content quality = %q, want %q", as.ContentQuality, tc.want)
				}
				if tc.want == domain.ContentLimited && !strings.Contains(as.ContentReason, "64000 of 64001") {
					t.Errorf("content reason does not explain clipping: %q", as.ContentReason)
				}
				if as.Usage != (Usage{Input: 11, Output: 7}) {
					t.Errorf("usage was lost: %+v", as.Usage)
				}
				content = []byte("A summary.")
				if _, _, err := analyzer.Summarize(context.Background(), a, as); err != nil {
					t.Fatal(err)
				}
				wantCharacters := min(tc.count, maxArticleRunes)
				if tc.want == domain.ContentMismatched || tc.want == domain.ContentUnavailable {
					wantCharacters = 0
				}
				if got := strings.Count(sent, "界"); got != wantCharacters {
					t.Errorf("summary received %d body characters, want %d", got, wantCharacters)
				}
			})
		}
	}
}

func TestProvidersDecodeIndependentAssessments(t *testing.T) {
	for _, provider := range []string{"OpenAI", "Claude"} {
		for _, quality := range []domain.ContentQuality{domain.ContentComplete, domain.ContentLimited, domain.ContentMismatched, domain.ContentUnavailable} {
			t.Run(provider+"/"+string(quality), func(t *testing.T) {
				content, _ := json.Marshal(map[string]any{"categories": []string{"AI", "AI", "Invented", ".NET"}, "entities": []string{}, "tone": "analysis", "content_quality": quality, "content_reason": "Body evidence", "relevance": 120, "reading_value": -10, "reason": "Separate judgments"})
				stop := "stop"
				if provider == "Claude" {
					stop = "end_turn"
				}
				analyzer := providerForTest(t, provider, func(*http.Request) (*http.Response, error) {
					return providerReply(provider, string(content), stop), nil
				})
				result, err := analyzer.Assess(t.Context(), domain.Article{FullText: "Article text."})
				if err != nil {
					t.Fatal(err)
				}
				if result.Relevance != 100 || strings.Join(result.Categories, ",") != "AI,.NET" {
					t.Fatalf("invalid assessment: %+v", result)
				}
				unknown := quality == domain.ContentMismatched || quality == domain.ContentUnavailable
				if unknown && result.ReadingValue != nil {
					t.Errorf("reading value inferred from untrustworthy text: %v", result.ReadingValue)
				}
				if !unknown && (result.ReadingValue == nil || *result.ReadingValue != 0) {
					t.Errorf("zero reading value not preserved: %v", result.ReadingValue)
				}
			})
		}
	}
}

func TestProvidersRejectIncompleteAssessments(t *testing.T) {
	for _, provider := range []string{"OpenAI", "Claude"} {
		t.Run(provider, func(t *testing.T) {
			stop := "length"
			if provider == "Claude" {
				stop = "max_tokens"
			}
			analyzer := providerForTest(t, provider, func(*http.Request) (*http.Response, error) {
				return providerReply(provider, `{"categories":["AI"],"entities":[],"tone":"analysis","content_quality":"complete","content_reason":"Evidence","relevance":90,"reading_value":80,"reason":"Relevant"}`, stop), nil
			})
			if _, err := analyzer.Assess(t.Context(), domain.Article{FullText: "Article text."}); err == nil || !strings.Contains(err.Error(), stop) {
				t.Fatalf("incomplete assessment accepted: %v", err)
			}
		})
	}
}
