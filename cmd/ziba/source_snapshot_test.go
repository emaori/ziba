package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/job"
)

func TestCollectionSourceSnapshot(t *testing.T) {
	for _, path := range []struct {
		name string
		run  func(*job.Runner, context.Context, int) error
	}{
		{"manual", (*job.Runner).Daily},
		{"scheduled", (*job.Runner).ScheduledCollection},
	} {
		t.Run(path.name, func(t *testing.T) {
			ctx := t.Context()
			conn := startupDatabase(t)
			// Only the loopback sidecar is contacted. The ordinary article client
			// refuses loopback, leaving the excerpt and its origin in the archive.
			sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ URL string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				fmt.Fprintf(w, `<rss version="2.0"><channel><title>Fixture</title>
					<item><title>Before</title><link>%[1]s/before</link><pubDate>Tue, 31 Dec 2024 23:59:59 +0000</pubDate><description>Retained excerpt</description></item>
					<item><title>Boundary</title><link>%[1]s/at</link><pubDate>Wed, 01 Jan 2025 00:00:00 +0000</pubDate><description>Retained excerpt</description></item>
					</channel></rss>`, req.URL)
			}))
			defer sidecar.Close()
			t.Setenv("ZIBA_BROWSER_URL", sidecar.URL)
			server, err := newServeSetup(ctx, analyzerOffline)
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			db := server.store
			build := func() *job.Runner {
				t.Helper()
				if path.name == "scheduled" {
					runner, err := server.currentRunner(ctx, analyzerOffline)
					if err != nil {
						t.Fatal(err)
					}
					return runner
				}
				command, err := newSetup(ctx, analyzerOffline)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(command.Close)
				return command.runner
			}

			interests := config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "Systems", Priority: 1}}}
			feed := domain.Source{Name: "Feed", Type: domain.SourceTypeRSS, URL: sidecar.URL + "/old", Enabled: true,
				BrowserFetch: true, CollectFrom: domain.CollectFrom{Grace: 24 * time.Hour}}
			mail := domain.Source{Name: "Mail", Type: domain.SourceTypeNewsletter, URL: "imap://127.0.0.1:0/INBOX",
				Newsletter: &domain.NewsletterOptions{Folder: "INBOX", Username: "reader", Password: "initial"}}
			if err := db.FinishSetup(ctx, interests, []domain.Source{feed, mail}, false); err != nil {
				t.Fatal(err)
			}
			startupSQL(t, conn, `UPDATE sources SET created_at='2025-01-02T00:00:00Z' WHERE type='rss'`)
			a, err := db.Configuration(ctx)
			if err != nil || len(a.Sources) != 2 {
				t.Fatalf("setup did not persist snapshot A: %v", err)
			}
			runnerA := build()

			feed.Name, feed.Enabled, feed.Roundup, feed.BrowserFetch = "Renamed", false, true, false
			feed.CollectFrom = domain.CollectFrom{All: true}
			mail.Newsletter.Password = "replacement"
			added := domain.Source{Name: "Added", Type: domain.SourceTypeRSS, URL: sidecar.URL + "/new", Enabled: true,
				BrowserFetch: true, CollectFrom: domain.CollectFrom{All: true}}
			if err := db.SaveConfiguration(ctx, interests, []domain.Source{feed, mail, added}); err != nil {
				t.Fatal(err)
			}
			// A row's xmin changes even on a no-op UPDATE.
			versions := func() string {
				t.Helper()
				var value string
				if err := conn.QueryRow(ctx, "SELECT string_agg(id || ':' || xmin::text, ',' ORDER BY id) FROM sources").Scan(&value); err != nil {
					t.Fatal(err)
				}
				return value
			}
			b, err := db.Configuration(ctx)
			if err != nil || len(b.Sources) != 3 || b.Sources[0].Name != "Added" || !b.Sources[0].Enabled ||
				b.Sources[1].Newsletter == nil || b.Sources[1].Newsletter.Password != "replacement" ||
				b.Sources[2].Name != "Renamed" || b.Sources[2].Enabled || b.Sources[2].ID != a.Sources[0].ID ||
				!b.Sources[2].CreatedAt.Equal(a.Sources[0].CreatedAt) {
				t.Fatalf("Settings did not persist snapshot B: %v", err)
			}
			saved := versions()
			check := func(runner *job.Runner, want []string) {
				t.Helper()
				if err := path.run(runner, ctx, 2); err != nil {
					t.Fatal(err)
				}
				got, err := db.Configuration(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got.Sources, b.Sources) || versions() != saved {
					t.Fatal("collection rewrote saved sources")
				}
				var failed bool
				if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM reports WHERE stage='collection')").Scan(&failed); err != nil || failed {
					t.Fatalf("unexpected collection failure, check disabled sources: %v", err)
				}
				var urls []string
				if err := conn.QueryRow(ctx, `
					SELECT array_agg(CASE WHEN r.url LIKE s.url || '/%' AND a.full_text='Retained excerpt'
						THEN r.url ELSE 'missing content or origin' END ORDER BY r.url) FROM raw_items r
					JOIN sources s ON s.id=r.source_id
					LEFT JOIN article_origins o ON o.raw_item_id=r.id
					LEFT JOIN articles a ON a.id=o.article_id AND a.source_id=s.id`).Scan(&urls); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(urls, want) {
					t.Fatalf("articles with original content and provenance = %v, want %v", urls, want)
				}
			}
			check(runnerA, []string{feed.URL + "/at"})
			check(build(), []string{added.URL + "/at", added.URL + "/before", feed.URL + "/at"})
		})
	}
}
