package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

func TestInterestTotalIgnoresPagination(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "count-feed")
	now := time.Now()
	var want []int64
	for i := range 101 {
		want = append(want, seedArticle(t, db, source, fmt.Sprintf("https://example.invalid/eligible/%d", i), 60, []string{"AI", "AI", "Robotics"}, now))
	}
	slices.Reverse(want) // Equal priorities/dates retain the descending-ID tie break.
	for _, kind := range []string{"read", "unprocessed", "below", "unknown-relevance", "other", "none"} {
		id := seedArticle(t, db, source, "https://example.invalid/"+kind, 80, []string{"AI"}, now)
		var statement string
		switch kind {
		case "read":
			statement = `UPDATE articles SET archived_at=now() WHERE id=$1`
		case "unprocessed":
			statement = `UPDATE articles SET processed_at=NULL WHERE id=$1`
		case "below":
			statement = `UPDATE articles SET relevance=59 WHERE id=$1`
		case "unknown-relevance":
			statement = `UPDATE articles SET relevance=NULL WHERE id=$1`
		case "other":
			statement = `UPDATE articles SET categories=ARRAY['Other'] WHERE id=$1`
		case "none":
			statement = `UPDATE articles SET categories='{}' WHERE id=$1`
		}
		if _, err := db.pool.Exec(ctx, statement, id); err != nil {
			t.Fatal(err)
		}
	}
	// Low and unknown reading value affect order, never interest eligibility.
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET reading_value=CASE WHEN id=$1 THEN 0 ELSE NULL END WHERE id IN ($1,$2)`, want[99], want[100]); err != nil {
		t.Fatal(err)
	}
	for _, threshold := range []domain.RelevanceScore{60, 61} {
		for _, offset := range []int{0, 50, 100, 150} {
			for _, limit := range []int{1, 50} {
				page, err := db.ArticlesByInterest(ctx, "AI", threshold, limit, offset)
				if err != nil {
					t.Fatal(err)
				}
				total, err := db.CountArticlesByInterest(ctx, "AI", threshold)
				if err != nil {
					t.Fatal(err)
				}
				expected := want
				if threshold == 61 {
					expected = nil
				}
				if total != len(expected) {
					t.Fatalf("total=%d; want %d", total, len(expected))
				}
				start := min(offset, len(expected))
				end := min(start+limit, len(expected))
				var got []int64
				for _, article := range page {
					got = append(got, article.ID)
					if article.ID == want[99] && (article.ReadingValue == nil || *article.ReadingValue != 0 || article.Score != 18) {
						t.Errorf("numeric zero reading value lost: %+v", article)
					}
					if article.ID == want[100] && (article.ReadingValue != nil || article.Score != 0) {
						t.Errorf("unknown reading value lost: %+v", article)
					}
				}
				if !slices.Equal(got, expected[start:end]) {
					t.Fatalf("limit=%d offset=%d: IDs=%v; want %v", limit, offset, got, expected[start:end])
				}
			}
		}
	}
	if total, err := db.CountArticlesByInterest(ctx, "missing", 0); err != nil || total != 0 {
		t.Fatalf("empty total=%d: %v", total, err)
	}
	if err := db.SetArchived(ctx, want[0], true); err != nil {
		t.Fatal(err)
	}
	if total, err := db.CountArticlesByInterest(ctx, "AI", 60); err != nil || total != 100 {
		t.Fatalf("after marking read total=%d: %v", total, err)
	}
	if err := db.SetArchived(ctx, want[0], false); err != nil {
		t.Fatal(err)
	}
	if total, err := db.CountArticlesByInterest(ctx, "AI", 60); err != nil || total != 101 {
		t.Fatalf("after undo total=%d: %v", total, err)
	}
}

func TestDigestMembershipHasNoPageLimit(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "large-digest")
	now := time.Now()
	var want []int64
	for i := range 101 {
		want = append(want, seedArticle(t, db, source, fmt.Sprintf("https://example.invalid/digest/%d", i), 80, []string{"AI"}, now))
	}
	slices.Reverse(want)
	count, err := db.GenerateDigest(ctx, now, 60, []string{"AI"})
	if err != nil || count != 101 {
		t.Fatalf("generated=%d: %v", count, err)
	}
	check := func(expected []int64) {
		t.Helper()
		digest, err := db.LatestDigest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, article := range digest.Articles {
			got = append(got, article.ID)
		}
		if !slices.Equal(got, expected) {
			t.Fatalf("visible digest IDs=%v; want %v", got, expected)
		}
	}
	check(want)
	if err := db.SetArchived(ctx, want[0], true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET reading_value=CASE WHEN id=$1 THEN 0 ELSE NULL END WHERE id IN ($1,$2)`, want[1], want[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET processed_at=NULL WHERE id=$1`, want[3]); err != nil {
		t.Fatal(err)
	}
	check(want[4:]) // Persisted membership remains 101; current visible membership is 97.
}
