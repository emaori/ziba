package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReadingActivity(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	topics := []string{"AI", "Go"}
	interests := config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "AI", Priority: 1}, {Topic: "Go", Priority: 2}}}
	if err := db.SaveSetupInterests(ctx, interests); err != nil {
		t.Fatal(err)
	}
	source := seedSource(t, db, "activity")
	var today time.Time
	if err := db.pool.QueryRow(ctx, `SELECT current_date::timestamptz`).Scan(&today); err != nil {
		t.Fatal(err)
	}
	stats := func(t *testing.T, period int) Activity {
		t.Helper()
		got, err := db.ReadingActivity(ctx, period, 60, topics)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	t.Run("inactive", func(t *testing.T) {
		a := stats(t, 30)
		if len(a.Days) != 30 || a.Active != 0 || a.Share() != "—" || a.Read != 0 || len(a.Sources) != 1 || a.Sources[0].Published != 0 {
			t.Fatalf("empty period = %+v", a)
		}
	})
	old := seedArticle(t, db, source, "https://example.invalid/old", 92, topics, today.AddDate(0, 0, -40))
	if err := db.SetArchived(ctx, old, true); err != nil {
		t.Fatal(err)
	}
	t.Run("mark_dates", func(t *testing.T) {
		before, err := db.Article(ctx, old)
		if err != nil || !before.Archived() {
			t.Fatalf("read marker = %v, %v", before.ArchivedAt, err)
		}
		if err := db.SetArchived(ctx, old, true); err != nil {
			t.Fatal(err)
		}
		after, err := db.Article(ctx, old)
		if err != nil || !after.ArchivedAt.Equal(before.ArchivedAt) {
			t.Fatalf("retry moved mark: %v %v", after.ArchivedAt, err)
		}
		a := stats(t, 7)
		if a.Active != 1 || a.Read != 1 || a.Published != 0 || a.Sources[0].Share() != "—" || a.Days[6].Read != 1 {
			t.Fatalf("older article = %+v", a)
		}
		if _, err := db.pool.Exec(ctx, "UPDATE articles SET published_at=NULL WHERE id=$1", old); err != nil {
			t.Fatal(err)
		}
		page, err := db.ActivityArticles(ctx, ActivityQuery{Period: 7, Minimum: 60, Interests: topics, Group: "sources", Metric: "read", ID: source})
		if err != nil || len(page) != 1 || !page[0].PublishedAt.IsZero() || !page[0].Archived() {
			t.Fatalf("undated article must retain only its mark date: %+v, %v", page, err)
		}
		if err := db.SetArchived(ctx, old, false); err != nil {
			t.Fatal(err)
		}
		if a := stats(t, 7); a.Read != 0 || a.Active != 0 {
			t.Fatal("unread event persisted")
		}
	})
	t.Run("calendar_boundaries", func(t *testing.T) {
		// A timestamp two minutes past local midnight still belongs to the
		// previous UTC date. The detail must follow the DB's grouping day.
		cfg := db.pool.Config()
		cfg.ConnConfig.RuntimeParams["timezone"] = "Asia/Tokyo"
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		local := &Store{pool: pool}
		if _, err := pool.Exec(ctx, `UPDATE articles SET published_at=current_date-interval '2 minutes', archived_at=current_date+interval '2 minutes' WHERE id=$1`, old); err != nil {
			t.Fatal(err)
		}
		a, err := local.ReadingActivity(ctx, 7, 60, topics)
		if err != nil {
			t.Fatal(err)
		}
		page, err := local.ActivityArticles(ctx, ActivityQuery{Period: 7, Minimum: 60, Interests: topics, Group: "sources", Metric: "read", ID: source})
		if err != nil || len(page) != 1 || a.Days[6].Read != 1 || a.Days[5].Published != 1 || !page[0].PublishedAt.Equal(a.Days[5].Date) || !page[0].ArchivedAt.Equal(a.Days[6].Date) {
			t.Fatalf("detail dates differ from aggregate days: %v %v", page, err)
		}
		// The larger ID is older on each day. Projecting dates must not
		// accidentally drop time-of-day from either sort.
		earlier := seedArticle(t, db, source, "https://example.invalid/earlier-mark", 92, topics, today)
		if _, err := pool.Exec(ctx, `UPDATE articles SET published_at=current_date-interval '3 minutes',archived_at=current_date+interval '1 minute' WHERE id=$1`, earlier); err != nil {
			t.Fatal(err)
		}
		for _, metric := range []string{"read", "published", "high"} {
			rows, err := local.ActivityArticles(ctx, ActivityQuery{Period: 7, Minimum: 60, Interests: topics, Group: "sources", Metric: metric, ID: source})
			if err != nil || len(rows) != 2 || rows[0].ID != old || rows[1].ID != earlier {
				t.Fatalf("%s ordering lost timestamps: %v", metric, err)
			}
		}
		if _, err := pool.Exec(ctx, `DELETE FROM articles WHERE id=$1`, earlier); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE articles SET published_at=NULL,archived_at=NULL WHERE id=$1`, old); err != nil {
			t.Fatal(err)
		}
	})
	for i := range 12 {
		categories := []string{"AI", "Go", "AI"}
		if i == 0 {
			categories = []string{"Other"}
		}
		seedArticle(t, db, source, fmt.Sprintf("https://example.invalid/%d", i), 59+i, categories, today)
	}
	seedArticle(t, db, source, "https://example.invalid/earlier", 90, topics, today.AddDate(0, 0, -7))

	t.Run("overlap_and_visibility", func(t *testing.T) {
		a := stats(t, 7)
		if a.Published != 12 || a.High != 11 || len(a.Interests) != 2 || a.Interests[0].Published != 11 || a.Interests[1].High != 11 || len(a.Days) != 7 {
			t.Fatalf("period = %+v", a)
		}
		if month := stats(t, 30); month.Published != 13 || month.High != 12 || month.Days[22].High != 1 {
			t.Fatalf("30 days = %+v", month)
		}
		if n, err := db.CountArchive(ctx, topics); err != nil || n != 13 {
			t.Fatalf("ordinary archive included unmatched: %d %v", n, err)
		}
		if _, err := db.pool.Exec(ctx, `UPDATE sources SET name='Renamed' WHERE id=$1`, source); err != nil {
			t.Fatal(err)
		}
		if got := stats(t, 7).Sources[0]; got.ID != source || got.Name != "Renamed" {
			t.Fatalf("renamed source = %+v", got)
		}
		q := ActivityQuery{Period: 7, Minimum: 60, Interests: topics, Group: "sources", Metric: "published", ID: source}
		for i, n := range []int{10, 2, 0} {
			q.Offset = i * 10
			rows, err := db.ActivityArticles(ctx, q)
			if err != nil || len(rows) != n {
				t.Fatalf("page %d = %d, %v", i, len(rows), err)
			}
			if i == 1 && (rows[1].Categories[0] != "Other" || rows[1].FullText != "") {
				t.Fatalf("wrong drill-down material: %+v", rows[1])
			}
		}
		q.Group = "interests"
		q.ID = a.Interests[0].ID
		q.Offset = 0
		q.Metric = "high"
		if rows, err := db.ActivityArticles(ctx, q); err != nil || len(rows) != 10 || rows[0].Score != 70 {
			t.Fatalf("priority page = %+v, %v", rows, err)
		}
	})
}

func TestDraftAndDigestState(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	cfg := config.Interests{Threshold: 0, Topics: []config.Interest{{Topic: "AI", Priority: 1}}}
	load := func(t *testing.T) Configuration {
		t.Helper()
		v, err := db.Configuration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	t.Run("draft_identity", func(t *testing.T) {
		if err := db.SaveSetupInterests(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveSetupInterests(ctx, config.Interests{}); err != nil {
			t.Fatal(err)
		}
		if len(load(t).Interests.Topics) != 0 {
			t.Fatal("last interest retained")
		}
		if err := db.FinishSetup(ctx, config.Interests{}, draftSources(), true); err == nil {
			t.Fatal("empty draft completed")
		}
		if err := db.FinishSetup(ctx, cfg, nil, true); err == nil {
			t.Fatal("missing source completed")
		}
		if err := db.SaveSetupSources(ctx, cfg, draftSources()); err != nil {
			t.Fatal(err)
		}
		before := load(t)
		before.Interests.Topics[0].Priority = 8
		before.Sources[0].URL = "https://example.invalid/edited"
		if err := db.SaveSetupSources(ctx, before.Interests, before.Sources); err != nil {
			t.Fatal(err)
		}
		after := load(t)
		if len(after.Sources) != 1 || after.Sources[0].ID != before.Sources[0].ID || after.Sources[0].URL != before.Sources[0].URL || after.Interests.Topics[0].ID != before.Interests.Topics[0].ID || after.Interests.Threshold != 0 {
			t.Fatalf("draft identity changed: %+v", after)
		}
		if err := db.DeleteSetupSource(ctx, after.Sources[0].ID); err != nil {
			t.Fatal(err)
		}
		if len(load(t).Sources) > 0 {
			t.Fatal("draft source remained")
		}
	})

	t.Run("browser_source_conversion", func(t *testing.T) {
		sources := append(draftSources(), domain.Source{Name: "Second", Type: domain.SourceTypeRSS, URL: "https://example.invalid/second", Enabled: true})
		sources[0].BrowserFetch = true
		sources[0].Roundup = true
		if err := db.SaveSetupSources(ctx, cfg, sources); err != nil {
			t.Fatal(err)
		}
		before := load(t)
		first, second := before.Sources[0], before.Sources[1]
		edited, err := ValidateSourceInput(SourceInput{ID: first.ID, Name: first.Name, Type: "newsletter", URL: "imaps://mail.example.invalid", Username: "synthetic", Password: "synthetic", BrowserFetch: true, Roundup: true, Enabled: true}, &first)
		if err != nil {
			t.Fatal(err)
		}
		before.Sources[0] = edited
		if err := db.SaveSetupSources(ctx, before.Interests, before.Sources); err != nil {
			t.Fatal(err)
		}
		after := load(t)
		if len(after.Sources) != 2 || after.Sources[0].ID != first.ID || !after.Sources[0].CreatedAt.Equal(first.CreatedAt) || after.Sources[1].ID != second.ID || after.Sources[0].BrowserFetch || after.Sources[0].Roundup || after.Sources[0].Type != domain.SourceTypeNewsletter || after.Sources[0].Newsletter == nil {
			t.Fatal("conversion changed order or retained RSS options")
		}
		// Once there is history, replacing a draft must leave the original ID attached to the article.
		article := seedArticle(t, db, second.ID, "https://example.invalid/previous", 80, []string{"AI"}, time.Now().AddDate(0, 0, -10))
		after.Sources[1].URL = "https://example.invalid/replacement"
		if err := db.SaveSetupSources(ctx, after.Interests, after.Sources); err != nil {
			t.Fatal(err)
		}
		saved, err := db.Article(ctx, article)
		if err != nil || saved.SourceID != second.ID || len(load(t).Sources) != 3 {
			t.Fatalf("history lost during replacement: %v", err)
		}
	})
	t.Run("paused_and_completed", func(t *testing.T) {
		schedule := config.CollectionSchedule{At: config.TimeOfDay{Hour: 7, Minute: 30}, PausedEvery: 90 * time.Minute}
		if err := db.SaveSchedule(ctx, schedule); err != nil {
			t.Fatal(err)
		}
		if got := load(t).Schedule; got != schedule {
			t.Fatalf("paused schedule = %+v", got)
		}
		if err := db.FinishSetup(ctx, cfg, draftSources(), true); err != nil {
			t.Fatal(err)
		}
		// The same change of address in configured Settings is a replacement,
		// even when that feed has not collected anything yet.
		configured := load(t)
		replaced := false
		for i, src := range configured.Sources {
			if src.URL != draftSources()[0].URL {
				continue
			}
			configured.Sources[i].URL = "https://example.invalid/configured-replacement"
			if err := db.SaveConfiguration(ctx, configured.Interests, configured.Sources); err != nil {
				t.Fatal(err)
			}
			updated := load(t)
			replaced = true
			if len(updated.Sources) != len(configured.Sources)+1 || updated.Sources[i].ID != src.ID || updated.Sources[i].URL != src.URL || updated.Sources[i].Enabled {
				t.Fatal("configured source was edited in place")
			}
		}
		if !replaced {
			t.Fatal("configured replacement fixture missing")
		}
		if claimed, err := db.ClaimCollectionRequest(ctx); !claimed || err != nil {
			t.Fatalf("first run %v, %v", claimed, err)
		}
		if err := db.FinishSetup(ctx, cfg, draftSources(), true); err == nil {
			t.Fatal("second completion accepted")
		}
		if claimed, err := db.ClaimCollectionRequest(ctx); claimed || err != nil {
			t.Fatalf("requeued collection %v, %v", claimed, err)
		}
		if err := db.SaveSetupInterests(ctx, config.Interests{}); err == nil {
			t.Fatal("completed configuration was cleared")
		}
	})
	t.Run("snapshot_progress", func(t *testing.T) {
		source := seedSource(t, db, "progress")
		end := time.Now().Truncate(time.Microsecond)
		topics := []string{"AI"}
		var id int64
		for i := range 3 {
			id = seedArticle(t, db, source, fmt.Sprintf("https://example.invalid/progress/%d", i), 60+i, topics, end)
		}
		if n, err := db.GenerateDigest(ctx, end, 60, topics); n != 3 || err != nil {
			t.Fatalf("initial %d %v", n, err)
		}
		if err := db.SetArchived(ctx, id, true); err != nil {
			t.Fatal(err)
		}
		if got, err := db.LatestDigest(ctx); err != nil || got.Read != 1 || len(got.Articles) != 2 {
			t.Fatalf("snapshot = %+v, %v", got, err)
		}
		counts, err := db.DigestPreview(ctx, topics)
		if err != nil || counts[0] != 2 || counts[60] != 2 || counts[61] != 1 || counts[100] != 0 {
			t.Fatalf("preview = %v, %v", counts, err)
		}
		if n, err := db.GenerateDigest(ctx, end, domain.RelevanceScore(60), topics); n != 2 || err != nil {
			t.Fatalf("regenerated %d %v", n, err)
		}
		if got, err := db.LatestDigest(ctx); err != nil || got.Read != 0 || len(got.Articles) != 2 {
			t.Fatalf("regenerated snapshot = %+v, %v", got, err)
		}
	})
}
