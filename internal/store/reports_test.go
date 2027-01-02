package store

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

func TestReportHistoryGroupingRecoveryAndRestart(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "Feed")
	p := domain.ProcessingProblem{SourceID: source, Stage: "collection", Reason: "HTTP 503 from https://example.com/secret-token?subscriber=private", Fallback: "Next collection"}
	id, err := db.RecordProblem(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	first, err := db.Report(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if first.Occurrences != 1 || first.ArticleID != 0 || len(first.Events) != 1 {
		t.Fatalf("first failure: %+v", first)
	}
	if strings.Contains(first.Events[0].Reason, "secret-token") || strings.Contains(first.Events[0].Reason, "subscriber") {
		t.Fatal("subscriber address leaked")
	}
	p.Reason = "HTTP 502"
	again, err := db.RecordProblem(ctx, p)
	if err != nil || again != id {
		t.Fatalf("group: %d %v", again, err)
	}
	if err = db.CloseReport(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err = db.RecoverProblem(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err = db.RecoverProblem(ctx, p); err != nil {
		t.Fatal(err)
	}
	// A new connection models a restart; the lifecycle cannot live in memory.
	reopened, err := Open(ctx, databaseURL(t, os.Getenv("ZIBA_DATABASE_URL")))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Report(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Occurrences != 2 || len(got.Events) != 3 || got.RecoveredAt == nil || got.ClosedAt == nil || !got.FirstSeen.Equal(first.FirstSeen) || got.LastSeen.Before(first.LastSeen) {
		t.Fatalf("history after restart: %+v", got)
	}
	if got.Events[0].Reason == got.Events[1].Reason || got.Events[2].Kind != "recovery" {
		t.Fatalf("reasons lost: %+v", got.Events)
	}
	// Recurrence clears the current recovery marker, preserving the prior event
	// and the independent review decision.
	if _, err = db.RecordProblem(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err = db.Report(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.RecoveredAt != nil || got.ClosedAt == nil || got.Occurrences != 3 || len(got.Events) != 4 {
		t.Fatalf("recurrence: %+v", got)
	}
	for _, f := range []domain.ReportFilter{{Status: "open"}, {Origin: "user"}, {SourceID: source + 99}} {
		rows, err := db.Reports(ctx, f)
		if err != nil || len(rows) != 0 {
			t.Fatalf("filter %+v: %v %v", f, rows, err)
		}
	}
	rows, err := db.Reports(ctx, domain.ReportFilter{Status: "closed", Origin: "automatic", SourceID: source})
	if err != nil || len(rows) != 1 {
		t.Fatalf("closed filter: %v %v", rows, err)
	}
}

func TestConcurrentReportOccurrencesStayAtomic(t *testing.T) {
	db := testStore(t)
	source := seedSource(t, db, "Feed")
	p := domain.ProcessingProblem{SourceID: source, Stage: "collection", Reason: "timeout"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := db.RecordProblem(t.Context(), p); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	rows, err := db.Reports(t.Context(), domain.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Occurrences != 8 {
		t.Fatalf("concurrent reports: %+v", rows)
	}
	detail, err := db.Report(t.Context(), rows[0].ID)
	if err != nil || len(detail.Events) != 8 {
		t.Fatalf("events: %d %v", len(detail.Events), err)
	}
}

func TestNewsletterReportRetainsFailedInputAndLaterArticleOrigins(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "Mail")
	msg := domain.NewsletterMessage{SourceID: source, Key: "id:message", Title: "Newsletter", Text: "Original readable body", CollectedAt: time.Now(), ParseError: "malformed MIME"}
	if _, err := db.SaveNewsletterMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if done, err := db.NewsletterMessageExtracted(ctx, source, msg.Key); err != nil || done {
		t.Fatalf("failed input completed: %t %v", done, err)
	}
	p := domain.ProcessingProblem{SourceID: source, MessageKey: msg.Key, Stage: "newsletter_parsing", Reason: msg.ParseError}
	id, err := db.RecordProblem(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.Report(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.MessageID == 0 || len(before.Materials) != 1 || before.Materials[0].Text != msg.Text {
		t.Fatalf("retained message: %+v", before)
	}
	msg.ParseError = ""
	msg.Text = "Successfully extracted text"
	msg.Items = []domain.RawItem{{SourceID: source, Title: "Candidate", URL: "https://example.com/article", CollectedAt: time.Now()}}
	if _, err := db.SaveNewsletterMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if err = db.RecoverProblem(ctx, p); err != nil {
		t.Fatal(err)
	}
	inputs, err := db.UnprocessedRawItems(ctx, 10)
	if err != nil || len(inputs) != 1 {
		t.Fatalf("candidates: %v %v", inputs, err)
	}
	article := domain.Article{SourceID: source, Title: "Article", URL: inputs[0].URL, FullText: "Fetched article body", CollectedAt: time.Now()}
	if _, err := db.SaveRetrievedArticle(ctx, inputs[0].ID, article); err != nil {
		t.Fatal(err)
	}
	after, err := db.Report(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.RecoveredAt == nil || len(after.Materials) != 3 || after.Events[0].Materials[0].Text != "Original readable body" {
		t.Fatalf("provenance and snapshots: %+v", after)
	}
}

func TestUserReportsSnapshotArticleWithoutChangingIt(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	source := seedSource(t, db, "Feed")
	id := seedArticle(t, db, source, "https://example.com/article", 88, []string{"AI"}, time.Now())
	before, err := db.Article(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	reportID, err := db.ReportArticle(ctx, id, "summary", "Wrong conclusion")
	if err != nil {
		t.Fatal(err)
	}
	// Each user submission is an independent report, even for the same type.
	another, err := db.ReportArticle(ctx, id, "summary", "")
	if err != nil || another == reportID {
		t.Fatalf("user report grouped: %d %v", another, err)
	}
	if err = db.CloseReport(ctx, reportID); err != nil {
		t.Fatal(err)
	}
	after, err := db.Article(ctx, id)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("report changed article: %v", err)
	}
	if _, err := db.ReportArticle(ctx, id, "wrong", ""); err == nil {
		t.Fatal("invalid type accepted")
	}
	if _, err := db.pool.Exec(ctx, `UPDATE articles SET summary='Changed later' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	report, err := db.Report(ctx, reportID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Explanation != "Wrong conclusion" || report.Events[0].Materials[0].Summary != before.Summary || report.Materials[0].Summary != "Changed later" {
		t.Fatalf("snapshot lost: %+v", report)
	}
	// Source, message, raw input, article and stage identify distinct problems.
	p := domain.ProcessingProblem{SourceID: source, ArticleID: id, Stage: "assessment", Reason: "error"}
	if err = db.RecoverProblem(ctx, p); err != nil {
		t.Fatal(err)
	}
	rows, _ := db.Reports(ctx, domain.ReportFilter{Origin: "automatic"})
	if len(rows) != 0 {
		t.Fatal("success created report")
	}
	for i := range 2 {
		p.Stage = fmt.Sprintf("stage-%d", i)
		if _, err = db.RecordProblem(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	rows, err = db.Reports(ctx, domain.ReportFilter{Origin: "automatic"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("stages grouped: %v %v", rows, err)
	}
}

func TestSourceCollectionFailures(t *testing.T) {
	ctx := t.Context()
	db := testStore(t)
	feed := seedSource(t, db, "feed")
	other := seedSource(t, db, "other")
	newer := domain.ProcessingProblem{Stage: "collection", SourceID: feed, InputKey: "newer"}
	older := domain.ProcessingProblem{Stage: "collection", SourceID: feed, InputKey: "older"}
	problem := func(p domain.ProcessingProblem) int64 {
		t.Helper()
		id, err := db.RecordProblem(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := problem(newer)
	fallback := problem(older)
	unrelated := problem(domain.ProcessingProblem{Stage: "collection", SourceID: other})
	problem(domain.ProcessingProblem{Stage: "full_text", SourceID: feed})
	check := func(t *testing.T, ids []int64, want map[int64]int64) {
		t.Helper()
		got, err := db.SourceCollectionFailures(ctx, ids)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("source reports %v, %v; want %v", got, err, want)
		}
	}
	t.Run("selection", func(t *testing.T) {
		if _, err := db.pool.Exec(ctx, `UPDATE reports SET last_seen='2027-01-01' WHERE source_id=$1`, feed); err != nil {
			t.Fatal(err)
		}
		check(t, []int64{feed}, map[int64]int64{feed: fallback})
		check(t, nil, map[int64]int64{})
		if _, err := db.pool.Exec(ctx, `UPDATE reports SET last_seen='2027-01-02' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		check(t, []int64{feed, other}, map[int64]int64{feed: id, other: unrelated})
	})
	t.Run("lifecycle", func(t *testing.T) {
		if _, err := db.pool.Exec(ctx, `UPDATE reports SET last_seen=now()+interval '1 hour' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, `UPDATE sources SET enabled=false,name='renamed' WHERE id=$1`, feed); err != nil {
			t.Fatal(err)
		}
		replacement := seedSource(t, db, "feed-replacement")
		check(t, []int64{feed, replacement}, map[int64]int64{feed: id})
		if err := db.CloseReport(ctx, id); err != nil {
			t.Fatal(err)
		}
		check(t, []int64{feed}, map[int64]int64{feed: fallback})
		if err := db.RecoverProblem(ctx, older); err != nil {
			t.Fatal(err)
		}
		check(t, []int64{feed}, map[int64]int64{})
		detail, err := db.Report(ctx, fallback)
		if err != nil || len(detail.Events) != 2 || detail.RecoveredAt == nil || detail.ClosedAt != nil {
			t.Fatalf("history changed: %+v %v", detail, err)
		}
	})
}
