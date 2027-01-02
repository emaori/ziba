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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
	"github.com/emaori/ziba/internal/store"
	"github.com/jackc/pgx/v5"
)

// Reuse handler-test stores, never production configuration or a real feed.
type browserSmokeStore struct {
	*configurableFakeStore
	fail bool
}

func (s *browserSmokeStore) Article(_ context.Context, id int64) (domain.Article, error) {
	for _, article := range s.articles {
		if article.ID == id {
			return article, nil
		}
	}
	if id != s.article.ID {
		return domain.Article{}, pgx.ErrNoRows
	}
	return s.article, nil
}

func (s *browserSmokeStore) SaveConfiguration(ctx context.Context, interests config.Interests, sources []domain.Source) error {
	if s.fail {
		return fmt.Errorf("synthetic unavailable configuration write")
	}
	return s.configurableFakeStore.SaveConfiguration(ctx, interests, sources)
}

func (s *browserSmokeStore) SetArchived(_ context.Context, id int64, archived bool) error {
	for i := range s.articles {
		if s.articles[i].ID != id {
			continue
		}
		if archived && !s.articles[i].Archived() {
			s.articles[i].ArchivedAt = date(2026, 12, 20)
		}
		if !archived {
			s.articles[i].ArchivedAt = time.Time{}
		}
		return nil
	}
	return pgx.ErrNoRows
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

func (s *browserSmokeStore) Archive(_ context.Context, limit, offset int, _ []string) ([]domain.Article, error) {
	start := min(offset, len(s.articles))
	return s.articles[start:min(start+limit, len(s.articles))], nil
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
		} else {
			digest.Read++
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
			article.SourceID, article.SourceName = 1, "Synthetic feed"
			value := domain.RelevanceScore(82)
			article.Relevance, article.ReadingValue = &value, &value
			article.URL = "https://example.invalid/article"
			article.FullText = "First paragraph.\n<script>window.__zibaInjected = true</script>\nLast paragraph."
			configuration := store.Configuration{
				Configured: kind != "setup", Interests: testInterests(),
				Schedule: config.CollectionSchedule{},
				Sources:  []domain.Source{{ID: 1, Name: "Synthetic feed", Type: domain.SourceTypeRSS, URL: "https://example.invalid/feed", Enabled: true}},
			}
			if kind == "setup" {
				configuration.Interests = config.Interests{Threshold: 60}
				configuration.Schedule, _ = config.ParseCollectionSchedule("", "")
				configuration.Sources = nil
			}
			fixture := &browserSmokeStore{configurableFakeStore: &configurableFakeStore{
				fakeStore:     &fakeStore{article: article},
				configuration: configuration,
			}, fail: kind == "error"}
			if kind == "populated" {
				fixture.digest = domain.Digest{Date: time.Now()}
				fixture.configuration.Linkwarden = linkwarden.Configuration{Enabled: true, URL: "https://links.example.invalid", Auth: linkwarden.AuthToken, Token: "synthetic"}
				for i := range 10 {
					fixture.configuration.Interests.Topics = append(fixture.configuration.Interests.Topics, config.Interest{Topic: fmt.Sprintf("Systems %02d", i+1), Priority: 3})
				}
				for i := range 101 {
					item := article
					item.ID += int64(i)
					if i == 1 {
						item.Summary = strings.Repeat("A long Unicode summary with whole words and context. ", 55) + "\nSecond paragraph."
					}
					if i == 2 {
						item.URL = "imap://example.invalid/essay"
						item.FullText = "Stored newsletter text.\nA second paragraph."
					}
					if i > 0 {
						item.Title = fmt.Sprintf("Synthetic count article %03d", i+1)
					}
					if i == 3 {
						item.Title = "Ingestion at scale · " + strings.Repeat("地球🌍", 36)
					}
					if i == 4 {
						item.ContentQuality = domain.ContentMismatched
						item.ReadingValue = nil
						item.Score = 0
						item.FullText = "MISMATCHED"
					}
					if i == 5 {
						item.URL = "imap://example.invalid/long"
						item.FullText = strings.Repeat("Long newsletter text. ", 200)
					}
					item.PublishedAt = date(2026, 12, 20).AddDate(0, 0, -(i % 30))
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
			s.statistics = &smokeStatistics{statisticsFixtureStore: statistics, library: fixture}
			s.linkwarden = &fakeLinkwardenClient{collections: []linkwarden.Collection{{ID: 1, Name: "Reading list"}}, tags: []linkwarden.Tag{{ID: 3, Name: "Robotics"}}}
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

// The browser fixture models publication and read dates independently.
// SQL coverage verifies database filtering against controlled rows.
type smokeStatistics struct {
	*statisticsFixtureStore
	library *browserSmokeStore
}

func (s *smokeStatistics) ReadingActivity(ctx context.Context, period, minimum int, interests []string) (store.Activity, error) {
	a, _ := s.fakeStore.ReadingActivity(ctx, period, minimum, interests)
	for i := range a.Days {
		for _, article := range s.library.articles {
			if article.PublishedAt.Equal(a.Days[i].Date) {
				a.Days[i].Published++
				a.Published++
				if article.ReadingValue != nil && int(article.Score) >= minimum {
					a.Days[i].High++
					a.High++
				}
			}
			if article.Archived() && i == period-1 {
				a.Days[i].Read++
				a.Read++
				a.Active = 1
			}
		}
	}
	row := a.ReadingCount
	row.ID = 1
	row.Name = "Synthetic feed"
	a.Sources = []store.ReadingCount{row}
	row.Name = "Robotics"
	a.Interests = []store.ReadingCount{row}
	return a, nil
}
func (s *smokeStatistics) ActivityArticles(ctx context.Context, q store.ActivityQuery) ([]domain.Article, error) {
	var rows []domain.Article
	for _, a := range s.library.articles {
		if q.Metric == "read" {
			if !a.Archived() {
				continue
			}
		} else if a.PublishedAt.Before(date(2026, 12, 20).AddDate(0, 0, 1-q.Period)) || (q.Metric == "high" && (a.ReadingValue == nil || int(a.Score) < q.Minimum)) {
			continue
		}
		a.FullText = ""
		rows = append(rows, a)
	}
	slices.SortStableFunc(rows, func(a, b domain.Article) int {
		if q.Metric == "read" {
			return b.ArchivedAt.Compare(a.ArchivedAt)
		}
		if q.Metric == "high" && a.Score != b.Score {
			return int(b.Score) - int(a.Score)
		}
		return b.PublishedAt.Compare(a.PublishedAt)
	})
	return rows[min(len(rows), q.Offset):min(len(rows), q.Offset+10)], nil
}
