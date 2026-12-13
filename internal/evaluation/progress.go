package evaluation

import (
	"context"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/pipeline"
)

// ProgressStage describes work that has actually started or finished. A model
// request has no predictable duration; callers must not infer time percentages.
type ProgressStage string

const (
	ProgressRunStarted  ProgressStage = "run started"
	ProgressTestStarted ProgressStage = "test started"
	ProgressAssessing   ProgressStage = "assessing"
	ProgressAssessed    ProgressStage = "assessed"
	ProgressSummarizing ProgressStage = "summarizing"
	ProgressSummarized  ProgressStage = "summarized"
	ProgressChecking    ProgressStage = "checking"
	ProgressTestDone    ProgressStage = "test done"
	ProgressRunChecks   ProgressStage = "run checks"
	ProgressRunDone     ProgressStage = "run done"
)

type ProgressEvent struct {
	Stage    ProgressStage
	CaseID   string
	Provider string
	Trial    int
	Repeat   int
	Total    int
	Cases    int
	Status   Status
	Reason   string
	Duration time.Duration
}

func (o Options) progress(event ProgressEvent) {
	if o.Progress != nil {
		o.Progress(event)
	}
}

func progressReason(result Result) string {
	if result.Reason != "" {
		return result.Reason
	}
	var failed []string
	for _, check := range result.Checks {
		if check.Status == Fail {
			failed = append(failed, check.Name)
		}
	}
	return strings.Join(failed, ", ")
}

// Observe the actual analyzer methods, including calls skipped by the pipeline,
// without modifying production adapters, prompts, retries or token accounting.
type progressAnalyzer struct {
	pipeline.Analyzer
	notify func(ProgressStage)
}

func (a progressAnalyzer) Assess(ctx context.Context, article domain.Article) (pipeline.Assessment, error) {
	a.notify(ProgressAssessing)
	assessment, err := a.Analyzer.Assess(ctx, article)
	a.notify(ProgressAssessed)
	return assessment, err
}

func (a progressAnalyzer) Summarize(ctx context.Context, article domain.Article, assessment pipeline.Assessment) (string, pipeline.Usage, error) {
	a.notify(ProgressSummarizing)
	summary, usage, err := a.Analyzer.Summarize(ctx, article, assessment)
	a.notify(ProgressSummarized)
	return summary, usage, err
}
