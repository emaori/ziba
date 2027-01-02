package evaluation

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/domain"
)

func TestSDKRetriesConsumeLiveBudgetAndSecretsAreRedacted(t *testing.T) {
	for _, provider := range []string{"openai", "claude"} {
		t.Run(provider, func(t *testing.T) {
			calls := 0
			key := "private-evaluation-key-104"
			o := Options{Mode: "live", AllowLive: true, APIKey: key, Providers: []string{provider}, Repeat: 1, FastModel: "fixture-fast", CapableModel: "fixture-capable", MaxRequests: 2, MaxTokens: 200000, MaxOutputTokens: 256, Cases: []string{"direct-evidence"}, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				body, _ := json.Marshal(map[string]any{"error": map[string]string{"type": "rate_limit_error", "message": "retry test for " + key}})
				res := response(r, 429, body)
				res.Header.Set("Retry-After-Ms", "1")
				return res, nil
			})}
			r, err := Run(t.Context(), suiteForTest(t), o)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 2 || r.Requests != 2 || r.UnreportedUsage != 2 || !r.Failed() {
				t.Fatalf("SDK retries escaped budget: calls=%d requests=%d unknown=%d", calls, r.Requests, r.UnreportedUsage)
			}
			data := mustJSON(t, r)
			if bytes.Contains(data, []byte(key)) {
				t.Fatal("provider error leaked API key")
			}
			if !bytes.Contains(data, []byte("[REDACTED]")) {
				t.Fatal("test did not exercise error redaction")
			}
		})
	}
}

func TestCancelledRunCannotReportSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err := Run(ctx, suiteForTest(t), offlineOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !r.Failed() || len(r.RunChecks) != 1 {
		t.Fatal("cancelled run reported success")
	}
	for _, res := range r.Results {
		if res.Status != NotRun {
			t.Fatal("cancelled case not marked NOT RUN")
		}
	}
}

func TestCompareFlagsLostDatabaseAndRelationCoverage(t *testing.T) {
	base := Report{Database: []Check{{Name: "SQL", Status: Pass}}, Relations: []Check{{Name: "pair", Status: Pass}}}
	candidate := Report{Database: []Check{{Name: "SQL", Status: Skip}}}
	differences := Compare(base, candidate)
	if len(differences) != 2 || !differences[0].Regression || !differences[1].Regression {
		t.Fatalf("lost coverage: %+v", differences)
	}
}

func suiteForTest(t *testing.T) Suite {
	t.Helper()
	s, err := DefaultSuite()
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func offlineOptions() Options {
	return Options{Mode: "offline", Providers: []string{"openai", "claude"}, Repeat: 1, CodeVersion: "test"}
}

func TestOfflineExercisesBothProductionAdaptersWithoutNetwork(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-never-send-this-key")
	t.Setenv("ANTHROPIC_API_KEY", "nor-this-key")
	t.Setenv("ZIBA_DATABASE_URL", "postgres://invalid-production-host/ziba")
	o := offlineOptions()
	o.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("offline forwarded to network"); return nil, nil })
	r, err := Run(t.Context(), suiteForTest(t), o)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range r.Results {
		if res.Status != Pass {
			t.Errorf("%s/%s: %s %+v", res.Provider, res.CaseID, res.Status, res.Checks)
		}
	}
	if r.Failed() || len(r.Results) != 2*len(r.Suite.Cases) {
		t.Fatalf("incomplete/failed report: %+v", r.Metrics)
	}
	for _, check := range r.Database {
		if check.Status != Skip {
			t.Fatalf("inherited production database: %+v", check)
		}
	}
	for _, check := range r.Relations {
		if check.Status != Pass {
			t.Errorf("relation: %+v", check)
		}
	}
	if r.Metrics.ClassificationPrecision == nil || *r.Metrics.ClassificationPrecision != 1 || r.Metrics.ClassificationRecall == nil || *r.Metrics.ClassificationRecall != 1 {
		t.Fatalf("classification metrics: %+v", r.Metrics)
	}
	if r.Metrics.SummarySupported != nil || r.Metrics.TopKValue != nil {
		t.Fatal("unreviewed semantic metrics must remain unknown")
	}
	data, _ := json.Marshal(r)
	if bytes.Contains(data, []byte("must-never-send")) {
		t.Fatal("credential in report")
	}
}

func TestOfflineSummaryIndependentOfProfile(t *testing.T) {
	opts := offlineOptions()
	opts.Cases = []string{"direct-evidence", "priority-preference"}
	report, err := Run(t.Context(), suiteForTest(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range opts.Providers {
		first := findResult(report.Results, provider, opts.Cases[0], 1)
		second := findResult(report.Results, provider, opts.Cases[1], 1)
		for _, result := range []*Result{first, second} {
			if result == nil || result.Status != Pass || len(result.Exchanges) != 2 ||
				result.Exchanges[0].Stage != "assessment" || result.Exchanges[1].Stage != "summary" {
				t.Fatalf("%s: expected two successful stages per profile", provider)
			}
		}
		if bytes.Equal(first.Exchanges[0].Request, second.Exchanges[0].Request) {
			t.Errorf("%s: reordered priorities did not reach assessment", provider)
		}
		if !bytes.Equal(first.Exchanges[1].Request, second.Exchanges[1].Request) {
			t.Errorf("%s: reordered priorities changed summary request", provider)
		}
	}
}

func TestReplayUsesSavedResponsesAndFrozenUnicodeInputs(t *testing.T) {
	o := offlineOptions()
	o.Cases = []string{"direct-evidence", "unicode-64001", "malformed", "summary-incomplete"}
	baseline, err := Run(t.Context(), suiteForTest(t), o)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "baseline")
	markdownPath, err := Save(dir, baseline)
	if err != nil {
		t.Fatal(err)
	}
	if markdownPath != filepath.Join(dir, "report.md") {
		t.Fatalf("unexpected first report path: %s", markdownPath)
	}
	jsonPath := filepath.Join(dir, "report.json")
	baselineJSON, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := ReadReport(bytes.NewReader(baselineJSON))
	if err != nil {
		t.Fatal(err)
	}
	o.Mode = "replay"
	o.Replay = &saved
	o.Baseline = &saved
	o.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("replay reached network"); return nil, nil })
	r, err := Run(t.Context(), saved.Suite, o)
	if err != nil {
		t.Fatal(err)
	}
	if r.Failed() {
		t.Fatalf("replay failures: %+v %+v", r.Results, r.Differences)
	}
	for _, res := range r.Results {
		if res.Status == NotRun {
			continue
		}
		old := findResult(saved.Results, res.Provider, res.CaseID, res.Trial)
		if !bytes.Equal(mustJSON(t, res.Output), mustJSON(t, old.Output)) {
			t.Fatalf("replay output changed %s", res.CaseID)
		}
		for i, e := range res.Exchanges {
			if e.RequestHash != old.Exchanges[i].RequestHash {
				t.Fatalf("request changed %s", res.CaseID)
			}
		}
	}
	replayPath, err := Save(dir, r)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(replayPath) != dir || replayPath == markdownPath {
		t.Fatalf("replay did not get a new report path inside %s: %s", dir, replayPath)
	}
	if data, err := os.ReadFile(jsonPath); err != nil || !bytes.Equal(data, baselineJSON) {
		t.Fatalf("baseline report changed: %v", err)
	}
	replayedJSON, err := os.ReadFile(strings.TrimSuffix(replayPath, ".md") + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadReport(bytes.NewReader(replayedJSON)); err != nil || got.Mode != "replay" {
		t.Fatalf("saved replay has mode %q: %v", got.Mode, err)
	}
}

func TestSaveConcurrentRunsPreserveExistingFeedback(t *testing.T) {
	dir := t.TempDir()
	feedbackPath := filepath.Join(dir, "feedback.json")
	const edited = `[{"notes":"Keep this review"}]`
	if err := os.WriteFile(feedbackPath, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}

	runs := []string{"first", "second", "third", "fourth"}
	t.Run("save", func(t *testing.T) {
		for _, run := range runs {
			t.Run(run, func(t *testing.T) {
				t.Parallel()
				report := Report{CodeVersion: run}
				saved, err := Save(dir, report)
				if err != nil {
					t.Fatal(err)
				}
				name := filepath.Base(saved)
				if filepath.Dir(saved) != dir || !strings.HasPrefix(name, "report-") {
					t.Fatalf("expected a suffixed report in %s, got %s", dir, saved)
				}
				stem := strings.TrimSuffix(name, ".md")
				reportJSON, err := json.MarshalIndent(report, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				for name, want := range map[string][]byte{
					name:           []byte(Markdown(report)),
					stem + ".json": append(reportJSON, '\n'),
					"feedback" + strings.TrimPrefix(stem, "report") + ".json": []byte("null\n"),
				} {
					data, err := os.ReadFile(filepath.Join(dir, name))
					if err != nil || !bytes.Equal(data, want) {
						t.Fatalf("incorrect contents of %s: %v", name, err)
					}
				}
			})
		}
	})

	if data, err := os.ReadFile(feedbackPath); err != nil || string(data) != edited {
		t.Fatalf("edited feedback changed: %q, %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3*len(runs)+1 {
		t.Fatalf("expected a complete set for each run plus original feedback, got %v", entries)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLiveRequiresOptInAndRespectsActualAttemptBudget(t *testing.T) {
	for _, provider := range []string{"openai", "claude"} {
		t.Run(provider, func(t *testing.T) {
			s := suiteForTest(t)
			calls := 0
			o := Options{Mode: "live", Providers: []string{provider}, Repeat: 1, APIKey: "never-persist-this", FastModel: "fixture-fast", CapableModel: "fixture-capable", MaxRequests: 1, MaxTokens: 200000, MaxOutputTokens: 256, Cases: []string{"direct-evidence", "source-neutral"}}
			o.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body, _ := io.ReadAll(req.Body)
				var params map[string]any
				_ = json.Unmarshal(body, &params)
				key := "max_completion_tokens"
				if provider == "claude" {
					key = "max_tokens"
				}
				if params[key] != float64(256) {
					t.Fatalf("output cap missing: %s", body)
				}
				status, raw := envelope(provider, s.Cases[0].Script[0])
				return response(req, status, raw), nil
			})
			if _, err := Run(t.Context(), s, o); err == nil || calls != 0 {
				t.Fatal("live without explicit opt-in")
			}
			o.AllowLive = true
			r, err := Run(t.Context(), s, o)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 || r.Requests != 1 || !r.Failed() {
				t.Fatalf("budget not enforced: calls=%d requests=%d", calls, r.Requests)
			}
			first := findResult(r.Results, provider, "direct-evidence", 1)
			second := findResult(r.Results, provider, "source-neutral", 1)
			if first.Status != Fail || second.Status != Skip {
				t.Fatalf("budget states: %s, %s", first.Status, second.Status)
			}
			if bytes.Contains(mustJSON(t, r), []byte(o.APIKey)) {
				t.Fatal("credential persisted")
			}
			o.MaxRequests = 20
			o.MaxTokens = 1
			calls = 0
			r, err = Run(t.Context(), s, o)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 0 || r.Requests != 0 || findResult(r.Results, provider, "direct-evidence", 1).Status != Skip {
				t.Fatal("token reservation did not prevent call")
			}
		})
	}
}

func TestLiveUsageRepeatsAndReviewRemainDistinct(t *testing.T) {
	s := suiteForTest(t)
	c := s.Cases[0]
	o := Options{Mode: "live", Providers: []string{"openai"}, Repeat: 2, AllowLive: true, APIKey: "test", FastModel: "fixture-fast", CapableModel: "fixture-capable", MaxRequests: 4, MaxTokens: 15000, MaxOutputTokens: 256, Cases: []string{c.ID}}
	i := 0
	o.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		reply := c.Script[i%2]
		i++
		status, body := envelope("openai", reply)
		return response(req, status, body), nil
	})
	r, err := Run(t.Context(), s, o)
	if err != nil {
		t.Fatal(err)
	}
	if r.Failed() || r.Requests != 4 || r.InputTokens != 600 || r.OutputTokens != 120 || r.UnreportedUsage != 0 {
		t.Fatalf("usage/quality: %+v", r)
	}
	if len(r.Feedback) != 2 || len(r.Variation) != 1 || r.Variation[0].Trials != 2 || r.Variation[0].CategoryVariants != 1 {
		t.Fatalf("missing review/variation: %+v", r.Variation)
	}
	for _, res := range r.Results {
		if res.CaseID == c.ID && res.Status != ReviewNeeded {
			t.Fatalf("unreviewed live result passed: %s", res.Status)
		}
	}
	yes, no := true, false
	f := Feedback{CaseID: c.ID, Provider: "openai", Trial: 1, Classification: &yes, Relevance: &yes, ReadingValue: &yes, WorthReading: &no, SummarySupported: &yes, SummaryCoverage: &yes, SummaryClear: &yes, Notes: "Correctly scored, but not worth my time today."}
	reviewedReport, err := ApplyFeedback(r, []Feedback{f})
	if err != nil {
		t.Fatal(err)
	}
	if findResult(reviewedReport.Results, "openai", c.ID, 1).Status != Pass || findResult(r.Results, "openai", c.ID, 1).Status != ReviewNeeded {
		t.Fatal("review overwrote original report or did not finalize complete rubric")
	}
	if reviewedReport.Metrics.TopKValue == nil || *reviewedReport.Metrics.TopKValue != 0 {
		t.Fatal("top-K usefulness was confused with score agreement")
	}
	f.SummarySupported = &no
	bad, err := ApplyFeedback(reviewedReport, []Feedback{f})
	if err != nil {
		t.Fatal(err)
	}
	if !bad.Failed() || len(Compare(reviewedReport, bad)) == 0 || !slices.ContainsFunc(Compare(reviewedReport, bad), func(d Difference) bool { return d.Regression }) {
		t.Fatal("new factual error was not a regression")
	}
}

func TestCompareShowsMovementWithinBandsWithoutCallingItRegression(t *testing.T) {
	o := offlineOptions()
	o.Providers = []string{"openai"}
	o.Cases = []string{"direct-evidence"}
	r, err := Run(t.Context(), suiteForTest(t), o)
	if err != nil {
		t.Fatal(err)
	}
	after := r
	after.Results = slices.Clone(r.Results)
	res := findResult(after.Results, "openai", "direct-evidence", 1)
	v := domain.RelevanceScore(88)
	res.Output.Relevance = &v
	res.Output.Summary = "Different wording of the same supported facts."
	diffs := Compare(r, after)
	if len(diffs) != 1 || diffs[0].Regression || !diffs[0].Comparable {
		t.Fatalf("tolerated change: %+v", diffs)
	}
	res.InputHash = "changed expectations"
	diffs = Compare(r, after)
	if len(diffs) != 1 || diffs[0].Comparable {
		t.Fatal("changed expectations were silently accepted")
	}
	after.Results = nil
	diffs = Compare(r, after)
	if !slices.ContainsFunc(diffs, func(d Difference) bool { return d.Regression }) {
		t.Fatal("removed coverage was silently accepted")
	}
}

func TestSuiteValidationRejectsAmbiguousCasesBeforeCalls(t *testing.T) {
	for _, mutate := range []func(*Suite){func(s *Suite) { s.Cases[0].ID = s.Cases[1].ID }, func(s *Suite) { s.Cases[0].Rules = []string{"unknown"} }, func(s *Suite) { s.Cases[0].Expected.Relevance = &Range{80, 60} }, func(s *Suite) { s.Cases[0].Input.Repeat = 100001 }, func(s *Suite) { s.Relations[0].B = "absent" }} {
		s := suiteForTest(t)
		mutate(&s)
		if _, err := LoadSuite(bytes.NewReader(mustJSON(t, s))); err == nil {
			t.Fatal("invalid suite accepted")
		}
	}
	if _, err := LoadSuite(strings.NewReader(`{"typo":1}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	o := offlineOptions()
	o.Cases = []string{"typo"}
	if _, err := Run(t.Context(), suiteForTest(t), o); err == nil {
		t.Fatal("unknown selection accepted")
	}
}

func TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips(t *testing.T) {
	checks := databaseChecks(t.Context(), "")
	if len(checks) != 4 || checks[0].Status != Skip {
		t.Fatal("missing database did not skip explicitly")
	}
	checks = databaseChecks(t.Context(), "postgres://example.invalid/ziba")
	if len(checks) != 1 || checks[0].Status != Fail {
		t.Fatal("production database name not rejected before connecting")
	}
	url := os.Getenv("ZIBA_EVAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ZIBA_EVAL_TEST_DATABASE_URL not set; disposable SQL evaluation NOT RUN")
	}
	for _, check := range databaseChecks(t.Context(), url) {
		if check.Status != Pass {
			t.Errorf("%s: %s", check.Name, check.Actual)
		}
	}
}
