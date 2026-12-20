package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

func TestDigestUsesTotalScoreThreshold(t *testing.T) {
	for _, sourceType := range []domain.SourceType{domain.SourceTypeRSS, domain.SourceTypeNewsletter} {
		for _, threshold := range []int{0, 60, 90, 100} {
			t.Run(fmt.Sprintf("%s/threshold_%d", sourceType, threshold), func(t *testing.T) {
				db := testStore(t)
				ctx := t.Context()
				source := seedSource(t, db, "feed")
				if _, err := db.pool.Exec(ctx, `UPDATE sources SET type=$2 WHERE id=$1`, source, string(sourceType)); err != nil {
					t.Fatal(err)
				}
				end := time.Now()
				var want []int64
				// These expected totals are independent of the SQL-generated score.
				for i, row := range []struct {
					relevance, value, total int
					unknown                 bool
				}{
					{100, 100, 100, false},
					{59, 100, 88, false},
					{61, 61, 61, false},
					{49, 64, 60, false}, // 59.5 rounds up; relevance is below 60.
					{80, 50, 59, false},
					{60, 10, 25, false},
					{0, 0, 0, false},
					{100, 0, 0, true},
				} {
					id := seedArticle(t, db, source, fmt.Sprintf("https://example.com/score/%d", i), row.relevance, []string{"AI"}, end)
					var value any = row.value
					if row.unknown {
						value = nil
					}
					if _, err := db.pool.Exec(ctx, `UPDATE articles SET reading_value=$2 WHERE id=$1`, id, value); err != nil {
						t.Fatal(err)
					}
					if !row.unknown && row.total >= threshold {
						want = append(want, id)
					}
				}
				count, err := db.GenerateDigest(ctx, end, domain.RelevanceScore(threshold), []string{"AI"})
				if err != nil || count != len(want) {
					t.Fatalf("digest count = %d, %v; want %d", count, err, len(want))
				}
				digest, err := db.LatestDigest(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var got []int64
				for _, article := range digest.Articles {
					got = append(got, article.ID)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("digest IDs = %v; want %v", got, want)
				}
			})
		}
	}
}

func TestLatestDigestRechecksStoredScoreThreshold(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "feed")
	end := time.Now()
	var ids []int64
	for i, score := range []int{59, 61, 60, 80, 88, 88, 88, 0} {
		ids = append(ids, seedArticle(t, db, source, fmt.Sprintf("https://example.com/saved/%d", i), score, []string{"AI"}, end))
	}
	for _, update := range []struct {
		sql string
		id  int64
	}{
		{`UPDATE articles SET reading_value=NULL WHERE id=$1`, ids[3]},
		{`UPDATE articles SET archived_at=now() WHERE id=$1`, ids[4]},
		{`UPDATE articles SET processed_at=NULL WHERE id=$1`, ids[5]},
		{`UPDATE articles SET relevance=59,reading_value=100 WHERE id=$1`, ids[6]},
	} {
		if _, err := db.pool.Exec(ctx, update.sql, update.id); err != nil {
			t.Fatal(err)
		}
	}
	// Retain the old membership and ordinals, as an existing digest can contain
	// low or unknown totals from the former relevance-based selection.
	var digestID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO digests(date,threshold) VALUES($1,60) RETURNING id`, end).Scan(&digestID); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		if _, err := db.pool.Exec(ctx, `INSERT INTO digest_articles(digest_id,article_id,ordinal) VALUES($1,$2,$3)`, digestID, id, i+1); err != nil {
			t.Fatal(err)
		}
	}
	assertDigest := func(want ...int64) {
		t.Helper()
		digest, err := db.LatestDigest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, article := range digest.Articles {
			got = append(got, article.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("saved digest IDs = %v; want %v", got, want)
		}
	}
	assertDigest(ids[1], ids[2], ids[6])
	if _, err := db.pool.Exec(ctx, `UPDATE app_settings SET threshold=90 WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	assertDigest(ids[1], ids[2], ids[6]) // Settings apply at the next generation.
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET reading_value=0 WHERE id=$1`, ids[1]); err != nil {
		t.Fatal(err)
	}
	assertDigest(ids[2], ids[6])
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET relevance=NULL,reading_value=NULL,processed_at=NULL WHERE id=$1`, ids[6]); err != nil {
		t.Fatal(err)
	}
	assertDigest(ids[2])
	if err := db.SetArchived(ctx, ids[2], true); err != nil {
		t.Fatal(err)
	}
	assertDigest()
	var links int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM digest_articles WHERE digest_id=$1`, digestID).Scan(&links); err != nil || links != len(ids) {
		t.Fatalf("retained membership = %d, %v; want %d", links, err, len(ids))
	}
	if _, err := db.pool.Exec(ctx, `UPDATE digests SET threshold=0 WHERE id=$1`, digestID); err != nil {
		t.Fatal(err)
	}
	assertDigest(ids[0], ids[1], ids[7]) // Numeric zero qualifies; NULL still does not.
	count, err := db.GenerateDigest(ctx, end, 90, []string{"AI"})
	if err != nil || count != 0 {
		t.Fatalf("regenerated count = %d, %v; want 0", count, err)
	}
	assertDigest()
}
