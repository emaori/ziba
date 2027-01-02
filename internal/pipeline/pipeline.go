// Package pipeline turns a stored article into a curated one: what it is
// about, how relevant it is, and — only when it clears the threshold — a
// neutral summary of the article.
//
// The two stages are separate interfaces on purpose. They are the seam that
// lets tests run without a network and without cost, and lets the expensive
// stage use a different model from the cheap one.
package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

// Assessment identifies the article and rates it against configured interests
// in one model call.
type Assessment struct {
	Categories     []string
	Entities       []string
	Tone           string
	ContentQuality domain.ContentQuality
	ContentReason  string
	Relevance      domain.RelevanceScore
	ReadingValue   *domain.RelevanceScore
	Reason         string
	Usage          Usage
}

// Usage is the provider-reported token count for one or more calls.
type Usage struct {
	Input  int
	Output int
}

// Plus returns the two added together, so a stage can report its whole cost.
func (u Usage) Plus(other Usage) Usage {
	return Usage{Input: u.Input + other.Input, Output: u.Output + other.Output}
}

// Total is what the two come to. Input and output are priced differently, so
// this is a size and not a cost — the page that shows it says so.
func (u Usage) Total() int { return u.Input + u.Output }

// Assessor identifies and rates an article in one pass.
type Assessor interface {
	Assess(ctx context.Context, a domain.Article) (Assessment, error)
}

// Summarizer summarizes only the permitted evidence, and reports what it cost.
type Summarizer interface {
	Summarize(ctx context.Context, input SummaryInput) (string, Usage, error)
}

// Analyzer is everything the pipeline needs from a model provider. Keeping the
// two stages as separate interfaces and joining them here means an
// implementation can satisfy both, while a test can replace just one.
type Analyzer interface {
	Assessor
	Summarizer
}

// Pipeline runs the two model stages in order.
type Pipeline struct {
	observer  func(context.Context, domain.ProcessingProblem, bool)
	analyzer  Analyzer
	threshold domain.RelevanceScore
	log       *slog.Logger
}

// SetObserver attaches ingestion diagnostics. The callback must isolate its own
// persistence errors; it cannot change the processing result.
func (p *Pipeline) SetObserver(observer func(context.Context, domain.ProcessingProblem, bool)) {
	p.observer = observer
}

func (p *Pipeline) report(ctx context.Context, a domain.Article, stage, reason, fallback string, recovered bool) {
	if p.observer != nil {
		p.observer(ctx, domain.ProcessingProblem{SourceID: a.SourceID, ArticleID: a.ID,
			Stage: stage, Reason: reason, Fallback: fallback, Materials: []domain.ReportMaterial{domain.ArticleMaterial(a)}}, recovered)
	}
}

// New builds a pipeline. The relevance threshold gates eligibility and summary
// generation; reading value only changes an eligible article's position.
func New(analyzer Analyzer, threshold int, log *slog.Logger) *Pipeline {
	return &Pipeline{
		analyzer:  analyzer,
		threshold: domain.RelevanceScore(threshold),
		log:       log,
	}
}

// Analyze returns the article enriched with independent assessments and, when
// eligible and usable input exists, a neutral summary.
func (p *Pipeline) Analyze(ctx context.Context, a domain.Article) (domain.Article, error) {
	assessment, err := p.analyzer.Assess(ctx, a)
	if err != nil {
		p.report(ctx, a, "assessment", err.Error(), "Analysis remains queued for automatic retry", false)
		return a, fmt.Errorf("assess %s: %w", a.URL, err)
	}
	assessment.Relevance = domain.ClampScore(assessment.Relevance)
	assessment.ContentQuality = normalizedContentQuality(assessment.ContentQuality, a.FullText)
	if assessment.ContentQuality == domain.ContentMismatched || assessment.ContentQuality == domain.ContentUnavailable {
		assessment.ReadingValue = nil
	} else if assessment.ReadingValue != nil {
		value := domain.ClampScore(*assessment.ReadingValue)
		assessment.ReadingValue = &value
	}
	a.Categories = assessment.Categories
	a.Entities = assessment.Entities
	a.Tone = assessment.Tone
	a.ContentQuality = assessment.ContentQuality
	a.ContentQualityReason = assessment.ContentReason
	a.Relevance = &assessment.Relevance
	a.ReadingValue = assessment.ReadingValue
	a.Score = 0
	if a.ReadingValue != nil {
		a.Score = domain.ReadingPriority(assessment.Relevance, *a.ReadingValue)
	}
	a.ScoreReason = assessment.Reason
	a.AnalyzedAt = time.Now().UTC()
	p.report(ctx, a, "assessment", "", "", true)
	if a.ContentQuality != domain.ContentComplete {
		reason := a.ContentQualityReason
		if reason == "" {
			reason = "Assessment detected " + string(a.ContentQuality) + " article text"
		}
		p.report(ctx, a, "content_quality", reason, "Use available text or a limited overview; unreliable text stays hidden in the reader", false)
	} else {
		p.report(ctx, a, "content_quality", "", "", true)
	}

	// Recorded before the threshold is tested, because an article that is judged
	// and then dropped still cost something to judge, and a page reporting only
	// what was summarized would understate the bill by every article that was
	// looked at and set aside.
	spent := assessment.Usage

	// Avoid a model call when retrieval produced no text.
	if strings.TrimSpace(a.FullText) == "" || a.ContentQuality == domain.ContentUnavailable {
		p.log.Debug("no text retrieved, not summarized", "url", a.URL)
		a.InputTokens, a.OutputTokens = spent.Input, spent.Output
		return a, nil
	}

	if !a.Eligible(p.threshold) {
		p.log.Debug("not eligible, not summarized",
			"url", a.URL, "relevance", assessment.Relevance, "threshold", p.threshold)
		a.InputTokens, a.OutputTokens = spent.Input, spent.Output
		return a, nil
	}

	input := summaryInput(a, a.ContentQuality)
	if input.empty() {
		a.InputTokens, a.OutputTokens = spent.Input, spent.Output
		return a, nil
	}
	summary, summaryUsage, err := p.analyzer.Summarize(ctx, input)
	spent = spent.Plus(summaryUsage)
	a.InputTokens, a.OutputTokens = spent.Input, spent.Output
	if err != nil {
		// The article keeps its score and stays in the digest; only the summary
		// is missing, and that is worth far less than losing the analysis.
		p.log.Warn("summary unavailable", "url", a.URL, "error", err)
		p.report(ctx, a, "summarization", err.Error(), "Keep assessment without a summary", false)
		return a, nil
	}
	if strings.TrimSpace(summary) == "" {
		p.report(ctx, a, "summarization", "Summarizer returned an empty summary", "Keep assessment without a summary", false)
		return a, nil
	}
	a.Summary = summary
	p.report(ctx, a, "summarization", "", "", true)
	return a, nil
}

func normalizedContentQuality(quality domain.ContentQuality, text string) domain.ContentQuality {
	if strings.TrimSpace(text) == "" {
		return domain.ContentUnavailable
	}
	if quality != "" {
		return quality
	}
	return domain.ContentComplete
}

// Threshold reports the minimum relevance for eligibility and summarization.
func (p *Pipeline) Threshold() domain.RelevanceScore { return p.threshold }
