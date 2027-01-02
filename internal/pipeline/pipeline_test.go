package pipeline

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
)

type stubAnalyzer struct {
	assessment     Assessment
	summary        string
	summaryUsage   Usage
	assessErr      error
	summarizeErr   error
	summarizeCalls int
}

func scorePtr(value domain.RelevanceScore) *domain.RelevanceScore { return &value }

func (s *stubAnalyzer) Assess(context.Context, domain.Article) (Assessment, error) {
	return s.assessment, s.assessErr
}

func (s *stubAnalyzer) Summarize(context.Context, SummaryInput) (string, Usage, error) {
	s.summarizeCalls++
	return s.summary, s.summaryUsage, s.summarizeErr
}

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestAnalyzeSeparatesEligibilityAndPriority(t *testing.T) {
	for _, tt := range []struct {
		name       string
		relevance  domain.RelevanceScore
		value      domain.RelevanceScore
		categories []string
		priority   domain.RelevanceScore
		summarized bool
	}{
		{"low value remains eligible", 60, 10, []string{"Go"}, 25, true},
		{"high value cannot bypass relevance", 59, 100, []string{"Go"}, 88, false},
		{"valuable partial match", 60, 90, []string{"Go"}, 81, true},
		{"ordinary direct match", 90, 60, []string{"Go"}, 69, true},
		{"zero value remains eligible", 100, 0, []string{"Go"}, 30, true},
		{"no matching category", 100, 100, nil, 100, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubAnalyzer{assessment: Assessment{Categories: tt.categories,
				Relevance: tt.relevance, ReadingValue: scorePtr(tt.value), Reason: "two assessments",
				Usage: Usage{Input: 100, Output: 20}}, summary: "A useful summary."}
			got, err := New(stub, 60, testLogger()).Analyze(t.Context(), domain.Article{URL: "https://example.com/a", FullText: "Article text."})
			if err != nil {
				t.Fatal(err)
			}
			if got.Relevance == nil || *got.Relevance != tt.relevance || got.ReadingValue == nil || *got.ReadingValue != tt.value {
				t.Fatalf("components = %v / %v", got.Relevance, got.ReadingValue)
			}
			if got.Score != tt.priority {
				t.Errorf("priority = %d, want %d", got.Score, tt.priority)
			}
			if (stub.summarizeCalls == 1) != tt.summarized {
				t.Errorf("summary calls = %d, wanted summary %v", stub.summarizeCalls, tt.summarized)
			}
			if got.AnalyzedAt.IsZero() || got.InputTokens != 100 || got.OutputTokens != 20 {
				t.Errorf("assessment or usage was lost: %+v", got)
			}
		})
	}
}

func TestAnalyzeKeepsAssessmentWhenSummaryFails(t *testing.T) {
	stub := &stubAnalyzer{assessment: Assessment{Categories: []string{"AI"}, Relevance: 80, ReadingValue: scorePtr(90), Usage: Usage{Input: 100, Output: 20}},
		summarizeErr: errors.New("model unavailable"), summaryUsage: Usage{Input: 200, Output: 5}}
	got, err := New(stub, 60, testLogger()).Analyze(t.Context(), domain.Article{FullText: "Article text."})
	if err != nil {
		t.Fatal(err)
	}
	if stub.summarizeCalls != 1 || got.Score != 87 || got.Relevance == nil || got.ReadingValue == nil || got.Summary != "" {
		t.Fatalf("assessment lost after summary failure: %+v", got)
	}
	if got.InputTokens != 300 || got.OutputTokens != 25 {
		t.Errorf("charged usage lost: %d / %d", got.InputTokens, got.OutputTokens)
	}
}

func TestAnalyzePropagatesAssessmentError(t *testing.T) {
	stub := &stubAnalyzer{assessErr: errors.New("boom")}
	got, err := New(stub, 60, testLogger()).Analyze(t.Context(), domain.Article{FullText: "Article text."})
	if err == nil || stub.summarizeCalls != 0 || !got.AnalyzedAt.IsZero() {
		t.Fatalf("assessment failure = %+v, %v", got, err)
	}
}

func TestAnalyzeMissingTextHasUnknownReadingValue(t *testing.T) {
	for _, quality := range []domain.ContentQuality{"", domain.ContentComplete, domain.ContentUnavailable} {
		t.Run(string(quality), func(t *testing.T) {
			stub := &stubAnalyzer{assessment: Assessment{Categories: []string{"AI"}, Relevance: 90, ReadingValue: scorePtr(100), ContentQuality: quality, Usage: Usage{Input: 1200, Output: 80}}}
			got, err := New(stub, 60, testLogger()).Analyze(t.Context(), domain.Article{FullText: " \n "})
			if err != nil {
				t.Fatal(err)
			}
			if got.ReadingValue != nil || got.ContentQuality != domain.ContentUnavailable || got.Relevance == nil || *got.Relevance != 90 || stub.summarizeCalls != 0 {
				t.Errorf("unsupported judgment from missing text: %+v", got)
			}
			if got.InputTokens != 1200 || got.OutputTokens != 80 {
				t.Error("assessment usage lost")
			}
		})
	}
}

func TestDeterministicIsDeterministic(t *testing.T) {
	analyzer := NewDeterministic(config.Interests{Topics: []config.Interest{{Topic: "Go", Priority: 1}, {Topic: "Cooking", Priority: 3}}})
	article := domain.Article{Title: "Go concurrency", FullText: "Goroutines", URL: "https://example.com/go"}
	first, err := analyzer.Assess(t.Context(), article)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := analyzer.Assess(t.Context(), article)
	if !reflect.DeepEqual(first, second) || first.Relevance != 90 || first.ReadingValue == nil {
		t.Errorf("offline assessment = %+v / %+v", first, second)
	}
	unrelated, _ := analyzer.Assess(t.Context(), domain.Article{Title: "Roman traffic", FullText: "Cars."})
	if unrelated.Relevance != 0 || len(unrelated.Categories) != 0 {
		t.Errorf("unrelated assessment = %+v", unrelated)
	}
}

func TestAnalyzeMarksAndSummarizesMismatchedContentAsLimited(t *testing.T) {
	stub := &stubAnalyzer{
		assessment: Assessment{
			Categories:     []string{"Economics"},
			Relevance:      80,
			ReadingValue:   scorePtr(90),
			ContentQuality: domain.ContentMismatched,
			ContentReason:  "the body is an index of unrelated newsletters",
		},
		summary: "A cautious overview based on trustworthy metadata.",
	}
	p := New(stub, 60, testLogger())

	got, err := p.Analyze(context.Background(), domain.Article{
		Title:    "Effects of banking consolidation",
		URL:      "https://example.com/banking",
		FullText: "Latest newsletters. Cooking. Sport. Continue reading.",
	})
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if stub.summarizeCalls != 1 {
		t.Fatalf("summarize called %d times, want 1", stub.summarizeCalls)
	}
	if got.ContentQuality != domain.ContentMismatched || !got.LimitedOverview() {
		t.Errorf("quality = %q, limited = %v", got.ContentQuality, got.LimitedOverview())
	}
	if got.ContentQualityReason != "the body is an index of unrelated newsletters" {
		t.Errorf("content reason = %q", got.ContentQualityReason)
	}
}

func TestSummaryPromptExcludesMismatchedBody(t *testing.T) {
	a := domain.Article{
		Title:    "Effects of banking consolidation",
		URL:      "https://example.com/banking",
		FullText: "UNRELATED NEWSLETTER INDEX",
	}
	prompt := summaryInput(a, domain.ContentMismatched).prompt()
	if strings.Contains(prompt, a.FullText) {
		t.Error("mismatched body was sent to the summarizer")
	}
	if !strings.Contains(prompt, a.Title) {
		t.Error("trustworthy title is missing from the limited-summary prompt")
	}
	if got := summaryInput(a, domain.ContentComplete).prompt(); !strings.Contains(got, a.FullText) {
		t.Error("complete body was omitted from an ordinary summary prompt")
	}
}

func TestSummaryPreservesFindingsNextToLinks(t *testing.T) {
	for _, separator := range []string{" ", "\n", "\n\n"} {
		for _, address := range []string{"https://example.org/", "https://example.org/data?id=YWJjZA==", "https://example.org/data?id=YWJjZA="} {
			const finding = "No effect was found in 1/3 of the TCP/IP trials."
			if got := strings.TrimSpace(summaryText(address + separator + finding)); got != finding {
				t.Errorf("after %q: got %q, want %q", address+separator, got, finding)
			}
		}
	}
}

func TestSummaryEvidenceBoundaries(t *testing.T) {
	for _, body := range []string{"private@example.org", "https://example.org/private", "www.example.org/private",
		"//example.org/private", "example.org/path?subscriber=private", "IMAPS://private/mailbox",
		strings.Repeat(" ", maxArticleRunes-3) + "private@example.org later evidence",
		strings.Repeat("\u3000", maxArticleRunes-4) + "news.example.org:443/private-sale later evidence"} {
		a := domain.Article{Title: "Title", FullText: body}
		if !summaryInput(a, domain.ContentComplete).empty() {
			t.Errorf("address-only input reached the summary stage")
		}
	}
	a := domain.Article{Title: "Study", FullText: "AI findings: private@example.org " + newsletterAddresses + " https://news.example.org/ 25% reduction."}
	for _, topic := range []string{"AI", "Study"} {
		analyzer := NewDeterministic(config.Interests{Topics: []config.Interest{{Topic: topic, Priority: 1}}})
		got, err := New(analyzer, 60, testLogger()).Analyze(t.Context(), a)
		if err != nil || got.Summary != "[offline] AI findings: 25% reduction." || got.FullText != a.FullText {
			t.Fatalf("offline summary = %q, err = %v", got.Summary, err)
		}
	}
}
