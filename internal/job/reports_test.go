package job

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/collect"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/pipeline"
	"github.com/emaori/ziba/internal/store"
	"github.com/emaori/ziba/internal/testdb"
)

type reportingCollector struct {
	fail     bool
	messages []domain.NewsletterMessage
}

func (c *reportingCollector) Type() domain.SourceType { return domain.SourceTypeRSS }
func (c *reportingCollector) Collect(_ context.Context, s domain.Source) (domain.Collection, error) {
	if s.Name == "Broken" && c.fail {
		return domain.Collection{}, errors.New("HTTP 503 https://example.com/tracking/secret")
	}
	return domain.Collection{Messages: c.messages}, nil
}

func reportsAtStage(t *testing.T, db *store.Store, stage string) []domain.Report {
	t.Helper()
	all, err := db.Reports(t.Context(), domain.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var found []domain.Report
	for _, r := range all {
		if r.Stage == stage {
			found = append(found, r)
		}
	}
	return found
}

func TestCollectionReportsFirstFailureGroupsAndRecovers(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	runner.sources = testdb.SeedSources(t, db.Pool(),
		domain.Source{Name: "Broken", URL: "https://example.com/broken", Type: domain.SourceTypeRSS, Enabled: true},
		domain.Source{Name: "Healthy", URL: "https://example.com/healthy", Type: domain.SourceTypeRSS, Enabled: true},
	)
	fixture := &reportingCollector{fail: true}
	runner.registry = collect.NewRegistry(fixture)
	for i := 1; i <= 2; i++ {
		result, err := runner.Collect(t.Context())
		if err != nil || result.Failed != 1 || result.Sources != 2 {
			t.Fatalf("collection: %+v %v", result, err)
		}
		reports := reportsAtStage(t, db, "collection")
		if len(reports) != 1 || reports[0].Occurrences != i || reports[0].ArticleID != 0 {
			t.Fatalf("source report on attempt %d: %+v", i, reports)
		}
	}
	fixture.fail = false
	if _, err := runner.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	reports := reportsAtStage(t, db, "collection")
	if len(reports) != 1 || reports[0].RecoveredAt == nil || reports[0].ClosedAt != nil {
		t.Fatalf("recovery should preserve open history: %+v", reports)
	}
}

func TestNewsletterUncertaintyReportsRetainedMessageWithoutArticle(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	runner.sources = testdb.SeedSources(t, db.Pool(), domain.Source{Name: "Test feed", URL: "https://example.com/mail", Type: domain.SourceTypeRSS, Enabled: true})
	source := runner.sources[0].ID
	fixture := &reportingCollector{messages: []domain.NewsletterMessage{{SourceID: source, Key: "id:uncertain", Title: "Curator commentary", CollectedAt: time.Now(), Text: "Retained readable message", Classification: "uncertain", ClassificationReason: "conflicting evidence", Evidence: "3 headings; 2 references"}}}
	runner.registry = collect.NewRegistry(fixture)
	if _, err := runner.Collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	reports := reportsAtStage(t, db, "newsletter_classification")
	if len(reports) != 1 || reports[0].ArticleID != 0 || reports[0].MessageID == 0 {
		t.Fatalf("message-only report: %+v", reports)
	}
	detail, err := db.Report(t.Context(), reports[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Events[0].Classification != "uncertain" || detail.Events[0].Evidence == "" || len(detail.Materials) != 1 || detail.Materials[0].Text != "Retained readable message" {
		t.Fatalf("classification context: %+v", detail)
	}
	if count, err := db.CountArticles(t.Context()); err != nil || count != 0 {
		t.Fatalf("uncertainty promoted to article: %d %v", count, err)
	}
}

func TestRoundupReportsPreserveRetryAndRecovery(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	broken := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken {
			http.Error(w, "temporarily unavailable", 503)
			return
		}
		fmt.Fprint(w, fmt.Sprintf(issuePage, "https://example.com", "https://example.com"))
	}))
	defer server.Close()
	source := seedSource(t, db, server.URL)
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{{SourceID: source, Kind: domain.ItemKindRoundup, URL: server.URL + "/issue", Title: "Roundup", Text: "Retained issue excerpt", CollectedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if _, _, err := runner.Expand(t.Context(), 10); err != nil {
			t.Fatal(err)
		}
		reports := reportsAtStage(t, db, "roundup_expansion")
		if len(reports) != 1 || reports[0].Occurrences != i {
			t.Fatalf("failure not recorded: %+v", reports)
		}
	}
	broken = false
	if opened, _, err := runner.Expand(t.Context(), 10); err != nil || opened != 1 {
		t.Fatalf("retry: opened=%d err=%v", opened, err)
	}
	reports := reportsAtStage(t, db, "roundup_expansion")
	if reports[0].RecoveredAt == nil || reports[0].Occurrences != 2 {
		t.Fatalf("recovery erased failures: %+v", reports)
	}
}

type reportingAnalyzer struct {
	assessmentError, summaryError error
	quality                       domain.ContentQuality
}

func (a *reportingAnalyzer) Assess(context.Context, domain.Article) (pipeline.Assessment, error) {
	return pipeline.Assessment{Categories: []string{"AI"}, Entities: []string{}, Relevance: 90, ReadingValue: reportingValue(), ContentQuality: a.quality, ContentReason: "Detected content state"}, a.assessmentError
}
func (a *reportingAnalyzer) Summarize(context.Context, domain.Article, pipeline.Assessment) (string, pipeline.Usage, error) {
	return "A summary", pipeline.Usage{}, a.summaryError
}

func TestFallbacksAndAnalysisFailuresCreateReportsWithoutBlocking(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "forbidden", 403) }))
	defer server.Close()
	source := seedSource(t, db, server.URL)
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{
		{SourceID: source, URL: server.URL + "/blocked", Title: "Blocked", Text: "Feed excerpt retained", CollectedAt: time.Now()},
		{SourceID: source, URL: "imap://source/essay", Title: "Essay", Text: "Complete retained essay", CollectedAt: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	if processed, created, err := runner.Hydrate(t.Context(), 10); err != nil || processed != 2 || created != 2 {
		t.Fatalf("retrieval isolation: %d %d %v", processed, created, err)
	}
	reports := reportsAtStage(t, db, "full_text")
	if len(reports) != 1 || reports[0].ArticleID == 0 {
		t.Fatalf("fallback report missing article: %+v", reports)
	}
	detail, err := db.Report(t.Context(), reports[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range detail.Materials {
		if m.Kind == "Article" && strings.Contains(m.Text, "Feed excerpt retained") {
			found = true
		}
	}
	if !found || detail.Events[0].Fallback == "" {
		t.Fatal("fallback context missing")
	}
	analyzer := &reportingAnalyzer{assessmentError: errors.New("provider unavailable"), quality: domain.ContentComplete}
	runner.pipeline = pipeline.New(analyzer, 60, runner.log)
	runner.pipeline.SetObserver(runner.observeProblem)
	if _, _, failed, err := runner.Analyze(t.Context(), 10); err != nil || failed != 2 {
		t.Fatalf("assessment failures: %d %v", failed, err)
	}
	if reports := reportsAtStage(t, db, "assessment"); len(reports) != 2 || reports[0].Occurrences != 1 {
		t.Fatalf("first analysis failure absent: %+v", reports)
	}
	analyzer.assessmentError = nil
	analyzer.summaryError = errors.New("summary provider unavailable")
	analyzer.quality = domain.ContentLimited
	if analyzed, _, _, err := runner.Analyze(t.Context(), 10); err != nil || analyzed != 2 {
		t.Fatalf("summary fallback: %d %v", analyzed, err)
	}
	for _, report := range reportsAtStage(t, db, "assessment") {
		if report.RecoveredAt == nil || report.ClosedAt != nil {
			t.Fatalf("assessment recovery: %+v", report)
		}
	}
	for _, stage := range []string{"content_quality", "summarization"} {
		if reports := reportsAtStage(t, db, stage); len(reports) != 2 {
			t.Fatalf("%s reports: %+v", stage, reports)
		}
	}
	articles, err := db.UnanalyzedArticles(t.Context(), 10)
	if err != nil || len(articles) != 0 {
		t.Fatalf("summary failure changed retry behavior: %v %v", articles, err)
	}
}

func TestReportPersistenceFailureDoesNotBlockArticleProcessing(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	source := seedSource(t, db, "https://example.com/feed")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "forbidden", 403) }))
	defer server.Close()
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{{SourceID: source, URL: server.URL, Title: "Retained article", Text: "Source excerpt", CollectedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	// Deliberately make only the report table unavailable in this disposable DB.
	conn, err := pgx.Connect(t.Context(), databaseURL(t, os.Getenv("ZIBA_DATABASE_URL")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if err := testdb.Verify(conn.Config(), testDatabase); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(t.Context(), `ALTER TABLE reports RENAME TO unavailable_reports`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(context.Background(), `ALTER TABLE unavailable_reports RENAME TO reports`)
	if processed, created, err := runner.Hydrate(t.Context(), 10); err != nil || processed != 1 || created != 1 {
		t.Fatalf("reporting blocked retrieval: %d %d %v", processed, created, err)
	}
	analyzer := &reportingAnalyzer{quality: domain.ContentComplete}
	runner.pipeline = pipeline.New(analyzer, 60, runner.log)
	runner.pipeline.SetObserver(runner.observeProblem)
	if analyzed, _, _, err := runner.Analyze(t.Context(), 10); err != nil || analyzed != 1 {
		t.Fatalf("reporting blocked analysis: %d %v", analyzed, err)
	}
}

func TestReportingPreservesFourAttemptRoundupLimit(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 503) }))
	defer server.Close()
	source := seedSource(t, db, server.URL)
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{{SourceID: source, Kind: domain.ItemKindRoundup, URL: server.URL, Title: "Broken issue", CollectedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	for range maxRetries + 1 {
		if _, _, err := runner.Expand(t.Context(), 10); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, failed, err := runner.expandBatch(t.Context(), 10, time.Now()); err != nil || failed != 0 {
		t.Fatalf("terminal item retried: %d %v", failed, err)
	}
	reports := reportsAtStage(t, db, "roundup_expansion")
	if len(reports) != 1 || reports[0].Occurrences != 4 {
		t.Fatalf("retry history: %+v", reports)
	}
}

func reportingValue() *domain.RelevanceScore { value := domain.RelevanceScore(80); return &value }
