//go:build browsersmoke

package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/store"
	"github.com/jackc/pgx/v5"
)

// Reuse handler-test stores, never production configuration or a real feed.
type browserSmokeStore struct {
	*configurableFakeStore
	fail bool
}

func (s *browserSmokeStore) Article(_ context.Context, id int64) (domain.Article, error) {
	if id != s.article.ID {
		return domain.Article{}, pgx.ErrNoRows
	}
	return s.article, nil
}

func (s *browserSmokeStore) SetArchived(_ context.Context, _ int64, archived bool) error {
	s.article.ArchivedAt = time.Time{}
	if archived {
		s.article.ArchivedAt = time.Now()
	}
	for i := range s.articles {
		if s.articles[i].ID == s.article.ID {
			s.articles[i].ArchivedAt = s.article.ArchivedAt
		}
	}
	return nil
}

func (s *browserSmokeStore) ArticlesByInterest(_ context.Context, interest string, _ domain.RelevanceScore, limit, offset int) ([]domain.Article, error) {
	if s.fail {
		return nil, fmt.Errorf("synthetic unavailable database")
	}
	var eligible []domain.Article
	for _, article := range s.articles {
		if article.ArchivedAt.IsZero() && slices.Contains(article.Categories, interest) {
			eligible = append(eligible, article)
		}
	}
	start := min(offset, len(eligible))
	return eligible[start:min(start+limit, len(eligible))], nil
}

func (s *browserSmokeStore) CountArticlesByInterest(ctx context.Context, interest string, threshold domain.RelevanceScore) (int, error) {
	articles, err := s.ArticlesByInterest(ctx, interest, threshold, len(s.articles), 0)
	return len(articles), err
}

func (s *browserSmokeStore) LatestDigest(ctx context.Context) (domain.Digest, error) {
	if s.fail {
		return domain.Digest{}, fmt.Errorf("synthetic unavailable database")
	}
	digest, err := s.fakeStore.LatestDigest(ctx)
	digest.Articles = nil
	for _, article := range s.articles {
		if article.ArchivedAt.IsZero() {
			digest.Articles = append(digest.Articles, article)
		}
	}
	return digest, err
}

func TestBrowserSmoke(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, kind := range []string{"setup", "populated", "empty", "error"} {
		var handler http.Handler
		var mu sync.Mutex
		reset := func() error {
			article := sampleArticle()
			article.Title = "A safe synthetic article"
			article.URL = "https://example.invalid/article"
			article.FullText = "First paragraph.\n<script>window.__zibaInjected = true</script>\nLast paragraph."
			configuration := store.Configuration{
				Configured: kind != "setup", Interests: testInterests(),
				Schedule: config.CollectionSchedule{},
				Sources:  []domain.Source{{ID: 1, Name: "Synthetic feed", Type: domain.SourceTypeRSS, URL: "https://example.invalid/feed", Enabled: true}},
			}
			if kind == "setup" {
				configuration.Interests = config.Interests{Threshold: 60}
				configuration.Sources = nil
			}
			fixture := &browserSmokeStore{configurableFakeStore: &configurableFakeStore{
				fakeStore:     &fakeStore{article: article},
				configuration: configuration,
			}, fail: kind == "error"}
			if kind == "populated" {
				fixture.digest = domain.Digest{Date: time.Now()}
				for i := range 101 {
					item := article
					item.ID += int64(i)
					if i > 0 {
						item.Title = fmt.Sprintf("Synthetic count article %03d", i+1)
					}
					fixture.articles = append(fixture.articles, item)
				}
			}
			s, err := newServer(fixture, configuration.Interests, "synthetic-smoke-token")
			if err != nil {
				return err
			}
			statistics := statisticsFixture(0, 0, 0)
			if kind == "populated" {
				statistics = statisticsFixture(30, 30, 20)
			}
			if kind == "error" {
				statistics.failure = "sources"
			}
			s.statistics = statistics
			handler = s.Handler()
			return nil
		}
		if err := reset(); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The fake stores are deliberately simple. Serialize access, including
			// status polling and the test-only reset between browser contexts.
			mu.Lock()
			defer mu.Unlock()
			if r.URL.Path == "/__reset" {
				if err := reset(); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)
		urls[kind] = server.URL
	}
	encoded, err := json.Marshal(urls)
	if err != nil {
		t.Fatal(err)
	}
	// Development-only preview: expose the same safe handlers for manual review.
	if preview := os.Getenv("ZIBA_SMOKE_PREVIEW"); preview != "" {
		if err := os.WriteFile(preview, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("safe fixture URLs written to %s", preview)
		<-t.Context().Done()
		return
	}
	cmd := exec.CommandContext(t.Context(), "node", "ui/node_modules/@playwright/test/cli.js", "test", "--config", "ui/playwright.config.mjs")
	cmd.Dir = root
	report := os.Getenv("ZIBA_SMOKE_REPORT")
	if report == "" {
		report = filepath.Join(t.TempDir(), "browser-report.json")
	}
	cmd.Env = append(os.Environ(), "ZIBA_SMOKE_URLS="+string(encoded), "ZIBA_SMOKE_REPORT="+report)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	runErr := cmd.Run()
	// Use a fresh report so a prior successful run cannot hide omitted execution.
	evidence, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("browser smoke report: %v (runner: %v)", err, runErr)
	}
	if err := os.MkdirAll(filepath.Join(root, "ui/results"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ui/results/report.json"), evidence, 0o644); err != nil {
		t.Fatal(err)
	}
	if runErr != nil {
		t.Fatalf("browser smoke: %v", runErr)
	}
	guard := exec.CommandContext(t.Context(), "node", ".github/scripts/check-evidence.mjs", "browser", report)
	guard.Dir = root
	guard.Stdout, guard.Stderr = os.Stdout, os.Stderr
	if err := guard.Run(); err != nil {
		t.Fatalf("browser smoke evidence: %v", err)
	}
}
