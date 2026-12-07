package job

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

func TestRetrievalFailureRetainsFallbackAndRecovers(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	var available atomic.Bool
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !available.Load() {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/article" {
			http.Redirect(w, r, "/recovered", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><title>Recovered article</title><article><p>" + strings.Repeat("Detailed AI engineering findings from a recovered article. ", 40) + "</p></article></html>"))
	}))
	defer server.Close()
	source := seedSource(t, db, server.URL)
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{{SourceID: source, URL: server.URL + "/article", Title: "AI engineering", Text: "Source excerpt", CollectedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := runner.Drain(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("retrieval attempted %d times within one drain", requests.Load())
	}
	pending, err := db.UnprocessedRawItems(t.Context(), 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("retry queue: %v, %v", pending, err)
	}
	article, err := db.Article(t.Context(), 1)
	if err != nil || article.FullText != "Source excerpt" {
		t.Fatalf("fallback lost: %+v, %v", article, err)
	}
	article.Categories, article.Entities = []string{"AI"}, []string{}
	relevance, value := domain.RelevanceScore(80), domain.RelevanceScore(50)
	article.Relevance, article.ReadingValue = &relevance, &value
	article.AnalyzedAt, article.Summary = time.Now(), "Old excerpt summary"
	if err := db.SaveAnalysis(t.Context(), article); err != nil {
		t.Fatal(err)
	}
	available.Store(true)
	if err := runner.Drain(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	pending, err = db.UnprocessedRawItems(t.Context(), 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("retrieval not completed: %v, %v", pending, err)
	}
	recovered, err := db.Article(t.Context(), article.ID)
	if err != nil || !strings.Contains(recovered.FullText, "Detailed AI engineering") || recovered.Summary != "" || recovered.Relevance != nil {
		t.Fatalf("recovery retained stale assessment: %+v, %v", recovered, err)
	}
	stats, err := db.Articles(t.Context(), []string{"AI"}, 60)
	if err != nil || stats.Total != 1 {
		t.Fatalf("recovery created duplicates: %+v, %v", stats, err)
	}
	reports := reportsAtStage(t, db, "full_text")
	if len(reports) != 1 || reports[0].RecoveredAt == nil {
		t.Fatalf("recovery report = %+v", reports)
	}
}

func TestRetrievalFailuresBecomeTerminalWithoutLosingFallback(t *testing.T) {
	db := testStore(t)
	runner := testRunner(t, db)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "blocked", http.StatusForbidden)
	}))
	defer server.Close()
	source := seedSource(t, db, server.URL)
	if _, err := db.SaveRawItems(t.Context(), []domain.RawItem{{SourceID: source, URL: server.URL + "/article", Title: "Article", Text: "Retained excerpt", CollectedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := runner.Drain(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 4 {
		t.Fatalf("requests = %d, want initial attempt and three retries", requests.Load())
	}
	queues, err := db.Backlogs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if queues[1].Failed != 1 || queues[1].Pending != 0 {
		t.Fatalf("retrieval backlog = %+v", queues[1])
	}
	article, err := db.Article(t.Context(), 1)
	if err != nil || article.FullText != "Retained excerpt" {
		t.Fatalf("terminal failure lost fallback: %+v, %v", article, err)
	}
}
