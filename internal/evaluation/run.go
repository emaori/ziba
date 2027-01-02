package evaluation

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/pipeline"
)

const policyVersion = "article-policy-v2: relevance eligibility, 30/70 rounded priority, unknown value unranked, 64000 runes, neutral summaries"

func Run(ctx context.Context, suite Suite, opts Options) (Report, error) {
	if opts.Mode != "live" {
		if opts.FastModel == "" {
			opts.FastModel = "fixture-fast"
		}
		if opts.CapableModel == "" {
			opts.CapableModel = "fixture-capable"
		}
	}
	r := Report{Version: 1, Started: time.Now().UTC(), Mode: opts.Mode, CodeVersion: opts.CodeVersion, Policy: policyVersion, Suite: suite, SuiteHash: hash(suite), FastModel: opts.FastModel, CapableModel: opts.CapableModel, FastEffort: opts.FastEffort, CapableEffort: opts.CapableEffort, MaxRequests: opts.MaxRequests, MaxTokens: opts.MaxTokens, MaxOutputTokens: opts.MaxOutputTokens, InputRate: opts.InputRate, OutputRate: opts.OutputRate}
	r.Selection = Selection{Providers: opts.Providers, Cases: opts.Cases, Tags: opts.Tags, Split: opts.Split, Repeat: opts.Repeat}
	if !slices.Contains([]string{"offline", "live", "replay"}, opts.Mode) {
		return r, fmt.Errorf("mode must be offline, live or replay")
	}
	if opts.Repeat < 1 || opts.Repeat > 100 {
		return r, fmt.Errorf("repeat must be between 1 and 100")
	}
	if len(opts.Providers) == 0 {
		return r, fmt.Errorf("select at least one provider")
	}
	seen := map[string]bool{}
	for _, p := range opts.Providers {
		if !slices.Contains([]string{"openai", "claude"}, p) || seen[p] {
			return r, fmt.Errorf("invalid or duplicate provider %q", p)
		}
		seen[p] = true
	}
	if opts.Mode == "live" && (!opts.AllowLive || opts.APIKey == "" || len(opts.Providers) != 1 || opts.FastModel == "" || opts.CapableModel == "" || opts.MaxRequests < 1 || opts.MaxTokens < 1 || opts.MaxOutputTokens < 1) {
		return r, fmt.Errorf("live requires allow-live, one provider, key, both models and positive request/token/output limits")
	}
	if opts.Mode == "replay" && opts.Replay == nil {
		return r, fmt.Errorf("replay requires a saved report")
	}
	r.Evidence = "scripted"
	if opts.Mode == "live" {
		r.Evidence = "model"
	}
	if opts.Mode == "replay" {
		r.Evidence = opts.Replay.Evidence
	}
	if (opts.InputRate == nil) != (opts.OutputRate == nil) || (opts.InputRate != nil && (*opts.InputRate < 0 || *opts.OutputRate < 0)) {
		return r, fmt.Errorf("supply both nonnegative input and output prices per million tokens")
	}
	if err := validateSelection(suite, opts); err != nil {
		return r, err
	}
	selectedCases := 0
	for _, c := range suite.Cases {
		if selected(c, opts) {
			selectedCases++
		}
	}
	opts.progress(ProgressEvent{Stage: ProgressRunStarted, Cases: selectedCases, Total: selectedCases * len(opts.Providers) * opts.Repeat})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &meter{opts: opts}
	for _, c := range suite.Cases {
		for _, provider := range opts.Providers {
			for trial := 1; trial <= opts.Repeat; trial++ {
				res := Result{CaseID: c.ID, Provider: provider, Trial: trial, InputHash: caseHash(c), Versions: pipeline.SpecificationVersions(c.Interests)}
				notify := func(stage ProgressStage) {
					opts.progress(ProgressEvent{Stage: stage, CaseID: c.ID, Provider: provider, Trial: trial, Repeat: opts.Repeat, Status: res.Status, Reason: progressReason(res), Duration: time.Duration(res.DurationMS) * time.Millisecond})
				}
				finish := func() {
					r.Results = append(r.Results, res)
					if selected(c, opts) {
						notify(ProgressTestDone)
					}
				}
				if !selected(c, opts) {
					res.Status = NotRun
					res.Reason = "selection filter"
					finish()
					continue
				}
				if err := ctx.Err(); err != nil {
					res.Status = NotRun
					res.Reason = err.Error()
					finish()
					continue
				}
				notify(ProgressTestStarted)
				if opts.Mode == "live" && c.OfflineOnly {
					res.Status = Skip
					res.Reason = "protocol fixture is offline only"
					finish()
					continue
				}
				if m.blocked != "" {
					res.Status = Skip
					res.Reason = m.blocked
					finish()
					continue
				}
				m.provider, m.script, m.recorded, m.exchanges = provider, slices.Clone(c.Script), nil, nil
				if opts.Mode == "replay" {
					previous := findResult(opts.Replay.Results, provider, c.ID, trial)
					if previous == nil || len(previous.Exchanges) == 0 || previous.InputHash != res.InputHash {
						res.Status = Skip
						res.Reason = "no matching recorded input/expectations"
						finish()
						continue
					}
					m.recorded = slices.Clone(previous.Exchanges)
				}
				key, fast, capable := opts.APIKey, opts.FastModel, opts.CapableModel
				if opts.Mode != "live" {
					key = "offline-no-key"
				}
				client := &http.Client{Transport: m, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				var analyzer pipeline.Analyzer
				var err error
				if provider == "openai" {
					analyzer, err = pipeline.NewOpenAI(pipeline.OpenAIOptions{APIKey: key, FastModel: fast, CapableModel: capable, FastEffort: opts.FastEffort, CapableEffort: opts.CapableEffort, Interests: c.Interests, HTTPClient: client})
				} else {
					analyzer, err = pipeline.NewClaude(pipeline.ClaudeOptions{APIKey: key, FastModel: fast, CapableModel: capable, Interests: c.Interests, HTTPClient: client})
				}
				if err != nil {
					return r, err
				}
				analyzer = progressAnalyzer{Analyzer: analyzer, notify: notify}
				p := pipeline.New(analyzer, c.Interests.Threshold, log)
				summaryError := false
				p.SetObserver(func(_ context.Context, problem domain.ProcessingProblem, recovered bool) {
					if problem.Stage == "summarization" && !recovered {
						summaryError = true
					}
				})
				start := time.Now()
				article, analysisErr := p.Analyze(ctx, c.Input.Article())
				res.DurationMS = time.Since(start).Milliseconds()
				notify(ProgressChecking)
				res.Output = Output{Categories: article.Categories, Relevance: article.Relevance, ReadingValue: article.ReadingValue, Eligible: article.Eligible(domain.RelevanceScore(c.Interests.Threshold)), Quality: article.ContentQuality, ContentReason: article.ContentQualityReason, Reason: article.ScoreReason, Summary: article.Summary, InputTokens: article.InputTokens, OutputTokens: article.OutputTokens}
				if article.Relevance != nil && article.ReadingValue != nil {
					priority := article.Score
					res.Output.Priority = &priority
				}
				if analysisErr != nil {
					res.Output.Error = redact(analysisErr.Error(), opts.APIKey)
				}
				res.Exchanges = slices.Clone(m.exchanges)
				res.Checks = checkExpected(res, c.Expected, summaryError, false)
				if r.Evidence == "scripted" && c.OfflineExpected != nil {
					res.Checks = append(res.Checks, checkExpected(res, *c.OfflineExpected, summaryError, true)...)
				}
				if opts.Mode == "offline" && len(m.script) != 0 {
					res.Checks = append(res.Checks, Check{Name: "script consumed", Status: Fail, Actual: fmt.Sprintf("%d unused replies", len(m.script))})
				}
				if opts.Mode == "replay" && len(m.recorded) != 0 {
					res.Checks = append(res.Checks, Check{Name: "recorded exchanges consumed", Status: Fail, Actual: fmt.Sprintf("%d unused exchanges", len(m.recorded))})
				}
				res.Status = checksStatus(res.Checks)
				if m.blocked != "" {
					res.Status = Fail
					res.Reason = m.blocked
					if len(res.Exchanges) == 0 {
						res.Status = Skip
					}
				}
				if res.Status == Pass && r.Evidence == "model" && !c.OfflineOnly {
					res.Status = ReviewNeeded
					res.Reason = "automated checks passed; semantic and summary rubric needs human review"
				}
				finish()
				if r.Evidence == "model" && !c.OfflineOnly && len(res.Exchanges) > 0 {
					r.Feedback = append(r.Feedback, Feedback{CaseID: c.ID, Provider: provider, Trial: trial})
				}
			}
		}
	}
	r.Requests, r.InputTokens, r.OutputTokens, r.UnreportedUsage = m.requests, m.input, m.output, m.unknown
	if opts.Mode == "live" && opts.InputRate != nil && m.unknown == 0 {
		cost := (float64(m.input)*(*opts.InputRate) + float64(m.output)*(*opts.OutputRate)) / 1e6
		r.EstimatedCost = &cost
	}
	opts.progress(ProgressEvent{Stage: ProgressRunChecks})
	r.Relations = checkRelations(r)
	r.Database = databaseChecks(ctx, opts.DatabaseURL)
	if err := ctx.Err(); err != nil {
		r.RunChecks = append(r.RunChecks, Check{Name: "run completed", Status: Fail, Actual: err.Error()})
	}
	updateMetrics(&r)
	r.Variation = variations(r)
	if opts.Baseline != nil {
		r.Differences = Compare(*opts.Baseline, r)
	}
	r.Finished = time.Now().UTC()
	status := Pass
	if r.Failed() {
		status = Fail
	} else if slices.ContainsFunc(r.Results, func(result Result) bool { return result.Status == ReviewNeeded }) {
		status = ReviewNeeded
	} else if !slices.ContainsFunc(r.Results, func(result Result) bool { return result.Status == Pass || result.Status == ReviewNeeded }) {
		status = Skip
	}
	reason := ""
	if err := ctx.Err(); err != nil {
		reason = err.Error()
	}
	opts.progress(ProgressEvent{Stage: ProgressRunDone, Status: status, Reason: reason, Duration: r.Finished.Sub(r.Started)})
	return r, nil
}

func findResult(results []Result, provider, id string, trial int) *Result {
	for i := range results {
		r := &results[i]
		if r.Provider == provider && r.CaseID == id && r.Trial == trial {
			return r
		}
	}
	return nil
}

func selected(c Case, o Options) bool {
	if len(o.Cases) > 0 && !slices.Contains(o.Cases, c.ID) {
		return false
	}
	if o.Split != "" && c.Split != o.Split {
		return false
	}
	if len(o.Tags) > 0 && !slices.ContainsFunc(o.Tags, func(t string) bool { return slices.Contains(c.Tags, t) }) {
		return false
	}
	return true
}

func validateSelection(s Suite, o Options) error {
	for _, id := range o.Cases {
		if !slices.ContainsFunc(s.Cases, func(c Case) bool { return c.ID == id }) {
			return fmt.Errorf("unknown case %q", id)
		}
	}
	for _, tag := range o.Tags {
		if !slices.ContainsFunc(s.Cases, func(c Case) bool { return slices.Contains(c.Tags, tag) }) {
			return fmt.Errorf("unknown tag %q", tag)
		}
	}
	if !slices.ContainsFunc(s.Cases, func(c Case) bool { return selected(c, o) }) {
		return fmt.Errorf("selection matches no cases")
	}
	return nil
}

func checksStatus(checks []Check) Status {
	for _, c := range checks {
		if c.Status == Fail {
			return Fail
		}
	}
	return Pass
}

func (r Report) Failed() bool {
	for _, res := range r.Results {
		if res.Status == Fail {
			return true
		}
	}
	for _, checks := range [][]Check{r.Relations, r.Database, r.RunChecks} {
		for _, c := range checks {
			if c.Status == Fail {
				return true
			}
		}
	}
	for _, d := range r.Differences {
		if d.Regression {
			return true
		}
	}
	return false
}

func categoriesEqual(a, b []string) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func joined(values []string) string { return strings.Join(values, ", ") }
