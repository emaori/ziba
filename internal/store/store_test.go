package store

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/testdb"
)

// These tests run against a real PostgreSQL, because what they are testing is
// SQL. A fake would only prove that a fake behaves as written; the threshold
// bypass, the outcome counters and the day navigation are all expressed as
// queries, and a query is either right against a database or not tested.
//
// They use their own database, created on demand, and skip when PostgreSQL is
// not reachable — so `go test ./...` stays usable without infrastructure while
// still exercising the SQL whenever there is somewhere to run it.
const testDatabase = "ziba_store_test"

// testStore returns a store on an empty schema. Each test gets a clean slate:
// these are counting tests, and a leftover row is a wrong answer.
func testStore(t *testing.T) *Store {
	t.Helper()

	adminURL := os.Getenv("ZIBA_DATABASE_URL")
	if adminURL == "" {
		t.Skip("ZIBA_DATABASE_URL is not set; skipping the tests that need a database")
	}
	ctx := context.Background()

	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Skipf("cannot reach PostgreSQL: %v", err)
	}
	var exists bool
	err = conn.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, testDatabase).Scan(&exists)
	if err != nil {
		t.Fatalf("look for the test database: %v", err)
	}
	if !exists {
		// An identifier cannot be a parameter; the name is the constant above.
		if _, err := conn.Exec(ctx, `CREATE DATABASE `+testDatabase); err != nil {
			t.Fatalf("create the test database: %v", err)
		}
	}
	conn.Close(ctx)

	db, err := Open(ctx, databaseURL(t, adminURL))
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	t.Cleanup(db.Close)

	if err := testdb.Verify(db.Pool().Config().ConnConfig, testDatabase); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.pool.Exec(ctx,
		`TRUNCATE digest_articles, digests, articles, raw_items, sources, interests RESTART IDENTITY CASCADE;
		 UPDATE app_settings SET configured=FALSE, threshold=60,
		 linkwarden_enabled=FALSE, linkwarden_url='', linkwarden_auth='credentials',
		 linkwarden_username='', linkwarden_password='', linkwarden_token='',
		 updated_at=now() WHERE singleton`); err != nil {
		t.Fatalf("empty the test database: %v", err)
	}
	return db
}

// seedSource adds one source and returns its id.
func seedSource(t *testing.T, db *Store, name string) int64 {
	t.Helper()
	synced, err := db.SyncSources(context.Background(), []domain.Source{{
		Name: name, Type: domain.SourceTypeRSS,
		URL:     "https://example.com/" + name,
		Enabled: true,
	}})
	if err != nil {
		t.Fatalf("sync sources: %v", err)
	}
	return synced[0].ID
}

// seedArticle stores one analyzed article and returns its id.
func seedArticle(t *testing.T, db *Store, sourceID int64, url string,
	score int, categories []string, when time.Time) int64 {

	t.Helper()
	ctx := context.Background()

	id, _, err := db.SaveArticle(ctx, domain.Article{
		SourceID: sourceID, URL: url, Title: "Title of " + url,
		PublishedAt: when, CollectedAt: when, FullText: "Some words.",
	})
	if err != nil {
		t.Fatalf("save article: %v", err)
	}
	if _, err := db.pool.Exec(ctx, `
		UPDATE articles
		SET relevance = $2, reading_value = $2, categories = $3, processed_at = now(),
		    collected_at = $4, published_at = $4
		WHERE id = $1`, id, int16(score), categories, when); err != nil {
		t.Fatalf("analyze article: %v", err)
	}
	return id
}

func TestEligibilityUsesRelevanceAndOrderingUsesReadingValue(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	now := time.Now().Truncate(time.Microsecond)
	first := seedSource(t, db, "first")
	second := seedSource(t, db, "second")
	low := seedArticle(t, db, first, "https://example.com/low-value", 60, []string{".NET"}, now)
	seedArticle(t, db, first, "https://example.com/irrelevant", 59, []string{".NET"}, now)
	valuable := seedArticle(t, db, second, "https://example.com/valuable", 60, []string{".NET", "Tools"}, now)
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET reading_value=CASE WHEN id=$1 THEN 10 ELSE 90 END WHERE id IN ($1,$2)`, low, valuable); err != nil {
		t.Fatal(err)
	}
	published := now.Add(-time.Hour)
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET published_at=$2, author='Writer',
		entities=ARRAY['Compiler'], tone='tutorial', summary='Build it', content_quality='limited',
		content_quality_reason='Excerpt', score_reason='Useful guide' WHERE id=$1`, valuable, published); err != nil {
		t.Fatal(err)
	}
	got, err := db.ArticlesByInterest(ctx, ".NET", 60, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != valuable || got[1].ID != low {
		t.Fatalf("reading order = %+v", got)
	}
	if got[0].Score != 81 || got[1].Score != 25 {
		t.Errorf("priorities = %d / %d", got[0].Score, got[1].Score)
	}
	count, err := db.GenerateDigest(ctx, now, 60, []string{".NET"})
	if err != nil || count != 1 {
		t.Fatalf("digest count = %d, %v", count, err)
	}
	digest, err := db.LatestDigest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(digest.Articles) != 1 || digest.Articles[0].ID != valuable {
		t.Fatalf("digest order = %+v", digest.Articles)
	}
	if err := db.SetArchived(ctx, valuable, true); err != nil {
		t.Fatal(err)
	}
	reader, err := db.Article(ctx, valuable)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := db.Archive(ctx, 50, 0, []string{"Tools"})
	if err != nil || len(archive) != 1 {
		t.Fatalf("archive = %+v, %v", archive, err)
	}
	// All reading views share the same metadata. Only the reader loads the body,
	// and the archive reflects the read action above.
	checkArticle := func(view string, a domain.Article, body string, archived bool) {
		t.Helper()
		if a.ID != valuable || a.SourceID != second || a.SourceName != "second" ||
			a.URL != "https://example.com/valuable" || a.Title != "Title of https://example.com/valuable" ||
			a.Author != "Writer" || !a.PublishedAt.Equal(published) || !a.CollectedAt.Equal(now) {
			t.Errorf("%s returned incorrect metadata: %+v", view, a)
		}
		if !slices.Equal(a.Categories, []string{".NET", "Tools"}) || !slices.Equal(a.Entities, []string{"Compiler"}) ||
			a.Tone != "tutorial" || a.Summary != "Build it" || a.ContentQuality != domain.ContentLimited ||
			a.ContentQualityReason != "Excerpt" {
			t.Errorf("%s returned incorrect analysis: %+v", view, a)
		}
		if a.Relevance == nil || *a.Relevance != 60 ||
			a.ReadingValue == nil || *a.ReadingValue != 90 || a.Score != 81 || a.ScoreReason != "Useful guide" {
			t.Errorf("%s returned incorrect scores: %+v", view, a)
		}
		if a.Archived() != archived || a.FullText != body {
			t.Errorf("%s returned archived=%v, full text=%q", view, a.Archived(), a.FullText)
		}
	}
	checkArticle("interest", got[0], "", false)
	checkArticle("digest", digest.Articles[0], "", false)
	checkArticle("reader", reader, "Some words.", false)
	checkArticle("archive", archive[0], "", true)
}

func TestDigestUsesTheLastTwentyFourHours(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	end := time.Date(2026, 8, 16, 5, 0, 0, 0, time.UTC)
	source := seedSource(t, db, "feed")

	inside := seedArticle(t, db, source, "https://example.com/inside", 80,
		[]string{".NET"}, end.Add(-23*time.Hour))
	seedArticle(t, db, source, "https://example.com/outside", 90,
		[]string{".NET"}, end.Add(-25*time.Hour))
	seedArticle(t, db, source, "https://example.com/future", 95,
		[]string{".NET"}, end.Add(time.Minute))

	selected, err := db.GenerateDigest(ctx, end, 60, []string{".NET"})
	if err != nil {
		t.Fatalf("GenerateDigest: %v", err)
	}
	if selected != 1 {
		t.Fatalf("selected %d articles, want 1 from the last 24 hours", selected)
	}
	digest, err := db.LatestDigest(ctx)
	if err != nil {
		t.Fatalf("LatestDigest: %v", err)
	}
	if len(digest.Articles) != 1 || digest.Articles[0].ID != inside {
		t.Errorf("digest articles = %+v, want only article %d", digest.Articles, inside)
	}
}

// An article matching none of the reader's interests is never shown, whatever
// it scored and whoever published it.
func TestArticlesOutsideEveryInterestAreNeverShown(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	today := time.Now()

	source := seedSource(t, db, "feed")
	seedArticle(t, db, source, "https://example.com/off-topic", 95, []string{"Gardening"}, today)

	selected, err := db.GenerateDigest(ctx, today, 60, []string{".NET"})
	if err != nil {
		t.Fatalf("GenerateDigest: %v", err)
	}
	if selected != 0 {
		t.Errorf("digest selected %d, want 0: the article matches no interest", selected)
	}

	archive, err := db.Archive(ctx, 50, 0, []string{".NET"})
	if err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if len(archive) != 0 {
		t.Errorf("archive returned %d articles, want 0", len(archive))
	}
}

func containsURL(articles []domain.Article, url string) bool {
	for _, a := range articles {
		if a.URL == url {
			return true
		}
	}
	return false
}

func databaseURL(t *testing.T, adminURL string) string {
	t.Helper()
	target, err := testdb.URL(adminURL, testDatabase)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func TestDatabaseIsolation(t *testing.T) {
	testdb.RunIsolation(t, testDatabase, func(t *testing.T) string {
		db := testStore(t)
		var database string
		if err := db.Pool().QueryRow(t.Context(), "SELECT current_database()").Scan(&database); err != nil {
			t.Fatal(err)
		}
		return database
	})
}
