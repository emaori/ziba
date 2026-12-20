package web

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"

	"github.com/emaori/ziba/internal/store"
)

// Synthetic dates are deliberately sparse and differ between collection and
// analysis. Pagination must operate on each series without inventing zero days.
type statisticsFixtureStore struct {
	*fakeStore
	days    []store.DayTally
	tokens  []store.TokenTally
	failure string
}

func statisticsFixture(collection, analysis, sources int) *statisticsFixtureStore {
	f := &statisticsFixtureStore{fakeStore: &fakeStore{}}
	for i := range collection {
		day := store.DayTally{Tally: store.Tally{Day: date(2026, 12, 20).AddDate(0, 0, -2*i)}}
		for j := range sources {
			source := store.Tally{Source: fmt.Sprintf("Synthetic source %02d with a long descriptive name", j+1), Links: j + 1, Stored: j, Messages: 1, Roundups: 1, Duplicate: 1, Skipped: 2, Pending: 3}
			day.Sources = append(day.Sources, source)
			day.Links += source.Links
			day.Stored += source.Stored
			day.Messages += source.Messages
			day.Roundups += source.Roundups
			day.Duplicate += source.Duplicate
			day.Skipped += source.Skipped
			day.Pending += source.Pending
		}
		f.days = append(f.days, day)
	}
	for i := range analysis {
		f.tokens = append(f.tokens, store.TokenTally{Day: date(2026, 12, 19).AddDate(0, 0, -3*i), Articles: i + 1, Input: int64(1000 + i), Output: int64(100 + i)})
	}
	return f
}
func (f *statisticsFixtureStore) fail(stage string) error {
	if f.failure == stage {
		return fmt.Errorf("synthetic unavailable statistics: %s", stage)
	}
	return nil
}
func (f *statisticsFixtureStore) TalliesByDay(_ context.Context, limit int) ([]store.DayTally, error) {
	return f.days[:min(limit, len(f.days))], f.fail("collection days")
}
func (f *statisticsFixtureStore) TokensByDay(_ context.Context, limit int) ([]store.TokenTally, error) {
	return f.tokens[:min(limit, len(f.tokens))], f.fail("analysis days")
}
func (f *statisticsFixtureStore) TalliesBySource(ctx context.Context) ([]store.Tally, error) {
	if len(f.days) == 0 {
		return nil, f.fail("sources")
	}
	return f.days[0].Sources, f.fail("sources")
}
func (f *statisticsFixtureStore) Tokens(ctx context.Context) (store.TokenTally, error) {
	var total store.TokenTally
	for _, token := range f.tokens {
		total.Input += token.Input
		total.Output += token.Output
		total.Articles += token.Articles
	}
	return total, f.fail("tokens")
}
func (f *statisticsFixtureStore) TokensByInterest(ctx context.Context, interests []string) ([]store.TokenTally, error) {
	if len(f.tokens) == 0 {
		return nil, f.fail("interests")
	}
	values, _ := f.fakeStore.TokensByInterest(ctx, interests)
	return values, f.fail("interests")
}
func (f *statisticsFixtureStore) Articles(ctx context.Context, interests []string, threshold int) (store.ArticleStats, error) {
	if len(f.days) == 0 {
		return store.ArticleStats{}, f.fail("articles")
	}
	values, _ := f.fakeStore.Articles(ctx, interests, threshold)
	return values, f.fail("articles")
}
func (f *statisticsFixtureStore) Backlogs(ctx context.Context) ([]store.Backlog, error) {
	if len(f.days) == 0 {
		return nil, f.fail("queues")
	}
	values, _ := f.fakeStore.Backlogs(ctx)
	return values, f.fail("queues")
}

func TestStatisticsHistoryBoundaries(t *testing.T) {
	for _, count := range []int{0, 1, 5, 6, 30} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := statisticsFixture(count, count, 20)
			h := newTestServer(t, f)
			for page := 1; page <= max(1, (count+4)/5); page++ {
				code, body := get(t, h, fmt.Sprintf("/stats?collected_page=%d&analyzed_page=%d", page, page))
				if code != http.StatusOK {
					t.Fatalf("status=%d", code)
				}
				want := min(5, max(0, count-(page-1)*5))
				if got := strings.Count(body, `class="day-total"`); got != want {
					t.Errorf("page %d: collection rows=%d, want %d", page, got, want)
				}
				analysis := body[strings.Index(body, `id="analysis-days"`):]
				if got := strings.Count(analysis, "<tr>") - 1; got != max(1, want) {
					t.Errorf("page %d: analysis rows=%d, want %d", page, got, max(1, want))
				}
				if strings.Contains(body, `class="day-source"`) {
					t.Error("sources expanded by default")
				}
				if (count > 5) != strings.Contains(body, `aria-label="Collection day history"`) {
					t.Error("unexpected pagination visibility")
				}
				for i := (page - 1) * 5; i < min(page*5, count); i++ {
					if !strings.Contains(body, f.days[i].Day.Format("2006-01-02")) || !strings.Contains(analysis, shortDate(f.tokens[i].Day)) {
						t.Errorf("page %d missing date %d", page, i)
					}
				}
				if count == 0 && (!strings.Contains(body, "Nothing collected yet.") || !strings.Contains(body, "Nothing analyzed by a model yet.")) {
					t.Error("empty state missing")
				}
			}
		})
	}
}

func TestStatisticsHistoryNavigationAndSources(t *testing.T) {
	f := statisticsFixture(30, 6, 20)
	h := newTestServer(t, f)
	_, body := get(t, h, "/stats?collected_page=2&analyzed_page=2&sources=2026-12-10")
	for _, want := range []string{`Days 6–10 of 30`, `Days 6–6 of 6`, `class="day-source"`, `Hide sources`, `aria-expanded="true"`, `href="/stats?analyzed_page=2&amp;collected_page=3#collection-days"`, `href="/stats?collected_page=2&amp;sources=2026-12-10#analysis-days"`, `href="/stats?analyzed_page=2&amp;collected_page=2#sources-2026-12-10"`, `href="/day?date=2026-12-10"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(body, `class="day-source"`) != 20 {
		t.Error("must show exactly one day's sources")
	}
	for _, source := range f.days[5].Sources {
		if !strings.Contains(body, source.Source) {
			t.Errorf("missing source %s", source.Source)
		}
	}
	_, collapsed := get(t, h, "/stats?collected_page=2&analyzed_page=2")
	if strings.Contains(collapsed, `class="day-source"`) {
		t.Error("source details did not close")
	}
	// Global figures, queues, sources and interest tokens never change with a day page.
	prefix := func(body string) string { return body[:strings.Index(body, `id="collection-days"`)] }
	_, first := get(t, h, "/stats")
	if prefix(body) != prefix(first) {
		t.Error("day paging changed global figures")
	}
	for _, param := range []string{"", "0", "-1", "bad", "9999999999999999999999999"} {
		_, got := get(t, h, "/stats?collected_page="+param+"&analyzed_page="+param+"&sources=bad")
		if got != first {
			t.Errorf("invalid page %q changed newest page", param)
		}
	}
	_, stale := get(t, h, "/stats?collected_page=999&analyzed_page=999&sources=2026-12-20")
	for _, want := range []string{"Days 26–30 of 30", "Days 6–6 of 6"} {
		if !strings.Contains(stale, want) {
			t.Errorf("stale page missing %s", want)
		}
	}
	if strings.Contains(stale, `class="day-source"`) {
		t.Error("source outside visible page was expanded")
	}
	// A short analysis series must not constrain collection paging (or vice versa).
	_, last := get(t, h, "/stats?collected_page=6")
	if !strings.Contains(last, "Days 26–30 of 30") || !strings.Contains(last, "Days 1–5 of 6") {
		t.Error("series are not independent")
	}
}

func TestStatisticsStorageErrors(t *testing.T) {
	for _, stage := range []string{"sources", "collection days", "articles", "tokens", "interests", "analysis days", "queues"} {
		t.Run(stage, func(t *testing.T) {
			f := statisticsFixture(6, 6, 1)
			f.failure = stage
			code, body := get(t, newTestServer(t, f), "/stats?collected_page=2")
			if code != http.StatusInternalServerError || !strings.Contains(body, "something went wrong") {
				t.Fatalf("status=%d body=%s", code, body)
			}
		})
	}
}

// Compare actual cell values, not just row counts: a compact page must retain
// every figure, including the final source and the final day of both histories.
func TestStatisticsHistoryRetainsEveryFigure(t *testing.T) {
	h := newTestServer(t, statisticsFixture(30, 30, 20))
	for index := range 30 {
		day := date(2026, 12, 20).AddDate(0, 0, -2*index)
		path := fmt.Sprintf("/stats?collected_page=%d&analyzed_page=%d&sources=%s", index/5+1, index/5+1, day.Format("2006-01-02"))
		_, body := get(t, h, path)
		totals := statisticsRows(t, body, "By day collected, and by source within it", "day-total")
		if got := totals[index%5][1:]; !reflect.DeepEqual(got, []string{"250", "210", "190", "20", "40", "40", "60"}) {
			t.Errorf("day %d total cells=%v", index, got)
		}
		sources := statisticsRows(t, body, "By day collected, and by source within it", "day-source")
		for source := range 20 {
			want := []string{fmt.Sprintf("Synthetic source %02d with a long descriptive name", source+1), strconv.Itoa(source + 3), strconv.Itoa(source + 1), strconv.Itoa(source), "1", "2", "2", "3"}
			if !reflect.DeepEqual(sources[source], want) {
				t.Errorf("day %d source %d=%v, want %v", index, source, sources[source], want)
			}
		}
		tokens := statisticsRows(t, body, "By day analyzed", "")
		want := []string{shortDate(date(2026, 12, 19).AddDate(0, 0, -3*index)), strconv.Itoa(index + 1), thousands(int64(1000 + index)), strconv.Itoa(100 + index), thousands(int64(1100 + 2*index)), thousands(int64((1100 + 2*index) / (index + 1)))}
		if !reflect.DeepEqual(tokens[index%5], want) {
			t.Errorf("analysis day %d=%v, want %v", index, tokens[index%5], want)
		}
	}
}

func statisticsRows(t *testing.T, body, label, class string) [][]string {
	t.Helper()
	doc, err := nethtml.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	var text func(*nethtml.Node) string
	text = func(n *nethtml.Node) string {
		if n.Type == nethtml.TextNode {
			return n.Data
		}
		var value string
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			value += text(child)
		}
		return value
	}
	var walk func(*nethtml.Node, bool)
	walk = func(n *nethtml.Node, inTable bool) {
		if n.Data == "table" {
			for _, attr := range n.Attr {
				if attr.Key == "aria-label" && attr.Val == label {
					inTable = true
				}
			}
		}
		if inTable && n.Data == "tr" && (class == "" || hasClass(n, class)) {
			var cells []string
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				if child.Data == "td" {
					cells = append(cells, strings.TrimSpace(text(child)))
				}
			}
			if len(cells) > 0 {
				rows = append(rows, cells)
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, inTable)
		}
	}
	walk(doc, false)
	return rows
}
