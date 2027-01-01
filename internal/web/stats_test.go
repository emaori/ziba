package web

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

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
			source := store.Tally{Source: fmt.Sprintf("Synthetic source %02d on %s with a long descriptive name", j+1, day.Day.Format("2006-01-02")), Links: j + 10 + 10*i, Stored: j + 2 + 4*i, Messages: i + 1, Roundups: 1, Duplicate: i + 1, Skipped: 2 + 2*i, Pending: 3 + 3*i}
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

// Use the English (GB) abbreviated month independently of the web formatter.
func historyDateLabel(day time.Time) string {
	if day.Month() == time.September {
		return day.Format("2 Sept 2006")
	}
	return day.Format("2 Jan 2006")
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
					if !strings.Contains(body, f.days[i].Day.Format("2006-01-02")) || !strings.Contains(analysis, historyDateLabel(f.tokens[i].Day)) {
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
	// Global figures, queues and sources never change with a day page.
	// Sidebar links carry the selected history pages back into the new views.
	prefix := func(body string) string {
		return body[strings.Index(body, `class="figures"`):strings.Index(body, `id="collection-days"`)]
	}
	_, first := get(t, h, "/stats?collected_page=1")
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
		if len(totals) != 5 {
			t.Fatalf("day %d: total rows=%d, want 5", index, len(totals))
		}
		wantTotals := []string{strconv.Itoa(430 + 220*index), strconv.Itoa(390 + 200*index), strconv.Itoa(230 + 80*index), strconv.Itoa(20 + 20*index), strconv.Itoa(40 + 40*index), strconv.Itoa(40 + 20*index), strconv.Itoa(60 + 60*index)}
		if got := totals[index%5][1:]; !reflect.DeepEqual(got, wantTotals) {
			t.Errorf("day %d total cells=%v", index, got)
		}
		sources := statisticsRows(t, body, "By day collected, and by source within it", "day-source")
		if len(sources) != 20 {
			t.Fatalf("day %d: source rows=%d, want 20", index, len(sources))
		}
		for source := range 20 {
			want := []string{fmt.Sprintf("Synthetic source %02d on %s with a long descriptive name", source+1, day.Format("2006-01-02")), strconv.Itoa(source + 12 + 11*index), strconv.Itoa(source + 10 + 10*index), strconv.Itoa(source + 2 + 4*index), strconv.Itoa(1 + index), strconv.Itoa(2 + 2*index), strconv.Itoa(2 + index), strconv.Itoa(3 + 3*index)}
			if !reflect.DeepEqual(sources[source], want) {
				t.Errorf("day %d source %d=%v, want %v", index, source, sources[source], want)
			}
		}
		tokens := statisticsRows(t, body, "By day analyzed", "")
		if len(tokens) != 5 {
			t.Fatalf("analysis day %d: rows=%d, want 5", index, len(tokens))
		}
		want := []string{historyDateLabel(date(2026, 12, 19).AddDate(0, 0, -3*index)), strconv.Itoa(index + 1), thousands(int64(1000 + index)), strconv.Itoa(100 + index), thousands(int64(1100 + 2*index)), thousands(int64((1100 + 2*index + (index+1)/2) / (index + 1)))}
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

var statisticsCalendarChild = flag.Bool("ziba-stats-calendar-child", false, "run calendar-date assertions in a fresh test process")

const statisticsCalendarCompletionPrefix = "ZIBA_STATS_CALENDAR_COMPLETED "

// time.Local is initialized once per process. Exercise each deployment timezone
// in a fresh test process, and prove that the requested west-of-UTC zone is used.
func TestStatisticsCalendarDates(t *testing.T) {
	if *statisticsCalendarChild {
		zone := time.Local.String()
		_, offset := date(2026, 12, 20).In(time.Local).Zone()
		_, body := get(t, newTestServer(t, statisticsFixture(1, 1, 1)), "/stats?sources=2026-12-20")
		for _, want := range []string{
			`href="/day?date=2026-12-20" aria-label="Articles published on 20 December 2026">20 Dec 2026</a>`,
			`id="sources-2026-12-20"`, `aria-label="Hide sources for 20 December 2026"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("calendar date disagrees with action in %s: missing %s", zone, want)
			}
		}
		rows := statisticsRows(t, body, "By day analyzed", "")
		if len(rows) != 1 || rows[0][0] != "19 Dec 2026" {
			t.Errorf("analysis calendar date in %s=%v, want 19 Dec 2026", zone, rows)
		}
		checkActivityCalendarDates(t)
		checkDayPickerCalendarDates(t)
		// Instant formatting elsewhere must continue to follow the local timezone.
		instantWant := map[string]string{"UTC": "20 Dec 2026", "Europe/Rome": "20 Dec 2026", "America/New_York": "19 Dec 2026"}[zone]
		if got := shortDate(date(2026, 12, 20)); got != instantWant {
			t.Errorf("instant date=%s, want %s", got, instantWant)
		}
		if t.Failed() {
			return
		}
		completion, err := json.Marshal(statisticsCalendarCompletion{
			Test: t.Name(), Zone: zone, Offset: &offset, Status: "PASS",
		})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("%s%s\n", statisticsCalendarCompletionPrefix, completion)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// These requirements are independent of the settings and evidence returned by
	// each child. A successful process exit alone does not prove a test ran.
	for _, expected := range []struct {
		zone   string
		offset int
	}{{"UTC", 0}, {"Europe/Rome", 3600}, {"America/New_York", -18000}} {
		t.Run(expected.zone, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestStatisticsCalendarDates$", "-test.v", "-ziba-stats-calendar-child")
			cmd.Env = append(os.Environ(), "TZ="+expected.zone)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("calendar dates in %s: %v\n%s", expected.zone, err, output)
			}
			if err := validateStatisticsCalendarChild(output, expected.zone, expected.offset); err != nil {
				t.Fatalf("calendar dates in %s: %v\n%s", expected.zone, err, output)
			}
		})
	}
}

type statisticsCalendarCompletion struct {
	Test   string `json:"test"`
	Zone   string `json:"zone"`
	Offset *int   `json:"offset"` // Missing evidence must not stand in for UTC's zero offset.
	Status string `json:"status"`
}

func validateStatisticsCalendarChild(output []byte, zone string, offset int) error {
	var completions []statisticsCalendarCompletion
	passes, otherOutcomes := 0, 0
	for _, line := range strings.Split(string(output), "\n") {
		if record, ok := strings.CutPrefix(line, statisticsCalendarCompletionPrefix); ok {
			var completion statisticsCalendarCompletion
			if err := json.Unmarshal([]byte(record), &completion); err != nil {
				return fmt.Errorf("invalid calendar completion: %w", err)
			}
			completions = append(completions, completion)
		}
		// The named outcome appears after the test and its cleanups finish. It
		// catches a late skip or cleanup failure after a completion was printed.
		if strings.HasPrefix(line, "--- PASS: TestStatisticsCalendarDates (") {
			passes++
		}
		if strings.HasPrefix(line, "--- SKIP: TestStatisticsCalendarDates (") || strings.HasPrefix(line, "--- FAIL: TestStatisticsCalendarDates (") {
			otherOutcomes++
		}
	}
	if len(completions) != 1 || passes != 1 || otherOutcomes != 0 {
		return fmt.Errorf("calendar child must complete and pass exactly once: completions=%d passes=%d other outcomes=%d", len(completions), passes, otherOutcomes)
	}
	got := completions[0]
	if got.Test != "TestStatisticsCalendarDates" || got.Status != "PASS" || got.Zone != zone || got.Offset == nil || *got.Offset != offset {
		observedOffset := "missing"
		if got.Offset != nil {
			observedOffset = strconv.Itoa(*got.Offset)
		}
		return fmt.Errorf("calendar child evidence mismatch: test=%q status=%q zone=%q offset=%s, want TestStatisticsCalendarDates PASS in %s/%d", got.Test, got.Status, got.Zone, observedOffset, zone, offset)
	}
	return nil
}

func TestStatisticsCalendarChildEvidence(t *testing.T) {
	// Independent evidence examples model one successful New York execution.
	record := `ZIBA_STATS_CALENDAR_COMPLETED {"test":"TestStatisticsCalendarDates","zone":"America/New_York","offset":-18000,"status":"PASS"}` + "\n"
	passed := "--- PASS: TestStatisticsCalendarDates (0.00s)\nPASS\n"
	for _, tt := range []struct {
		name, output string
		wantError    bool
	}{
		{"passed", record + passed, false},
		{"omitted completion", passed, true},
		{"no matching test", "testing: warning: no tests to run\nPASS\n", true},
		{"skipped", "--- SKIP: TestStatisticsCalendarDates (0.00s)\nPASS\n", true},
		{"late skip", record + "--- SKIP: TestStatisticsCalendarDates (0.00s)\nPASS\n", true},
		{"cleanup failure", record + "--- FAIL: TestStatisticsCalendarDates (0.00s)\nFAIL\n", true},
		{"not run", record, true},
		{"duplicate completion", record + record + passed, true},
		{"duplicate pass", record + passed + passed, true},
		{"wrong test identity", strings.ReplaceAll(record+passed, "TestStatisticsCalendarDates", "TestOtherCalendarDates"), true},
		{"wrong zone", strings.ReplaceAll(record, "America/New_York", "UTC") + passed, true},
		{"wrong offset", strings.ReplaceAll(record, "-18000", "0") + passed, true},
		{"failed completion", strings.ReplaceAll(record, `"status":"PASS"`, `"status":"FAIL"`) + passed, true},
		{"skipped completion", strings.ReplaceAll(record, `"status":"PASS"`, `"status":"SKIP"`) + passed, true},
		{"unexecuted completion", strings.ReplaceAll(record, `"status":"PASS"`, `"status":"NOT RUN"`) + passed, true},
		{"malformed completion", "ZIBA_STATS_CALENDAR_COMPLETED invalid\n" + passed, true},
		{"restored", record + passed, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateStatisticsCalendarChild([]byte(tt.output), "America/New_York", -18000)
			if (err != nil) != tt.wantError {
				t.Fatalf("validation error=%v, want error=%v", err, tt.wantError)
			}
		})
	}
	for _, tt := range []struct {
		name, offsetField string
		wantError         bool
	}{
		{"UTC explicit zero offset", `,"offset":0`, false},
		{"UTC missing offset", "", true},
		{"UTC null offset", `,"offset":null`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			output := `ZIBA_STATS_CALENDAR_COMPLETED {"test":"TestStatisticsCalendarDates","zone":"UTC","status":"PASS"` + tt.offsetField + "}\n" + passed
			err := validateStatisticsCalendarChild([]byte(output), "UTC", 0)
			if (err != nil) != tt.wantError {
				t.Fatalf("validation error=%v, want error=%v", err, tt.wantError)
			}
		})
	}
}

func TestStatisticsHistoryPagerDirections(t *testing.T) {
	h := newTestServer(t, statisticsFixture(30, 30, 20))
	for collection := 1; collection <= 6; collection++ {
		for analysis := 1; analysis <= 6; analysis++ {
			selected := date(2026, 12, 20).AddDate(0, 0, -2*((collection-1)*5+2)).Format("2006-01-02")
			_, body := get(t, h, fmt.Sprintf("/stats?collected_page=%d&analyzed_page=%d&sources=%s", collection, analysis, selected))
			for _, series := range []string{"Collection", "Analysis"} {
				links := statisticsNavigationLinks(t, body, series+" day history")
				for _, direction := range []struct {
					name  string
					delta int
				}{{"Newer", -1}, {"Older", 1}} {
					c, a, source := collection, analysis, selected
					if series == "Collection" {
						c += direction.delta
						source = ""
					} else {
						a += direction.delta
					}
					got, exists := links[direction.name]
					if c < 1 || c > 6 || a < 1 || a > 6 {
						if exists {
							t.Errorf("%s %d/%d: unexpected %s", series, collection, analysis, direction.name)
						}
						continue
					}
					query := url.Values{}
					if c > 1 {
						query.Set("collected_page", strconv.Itoa(c))
					}
					if a > 1 {
						query.Set("analyzed_page", strconv.Itoa(a))
					}
					if source != "" {
						query.Set("sources", source)
					}
					if len(query) == 0 {
						query.Set("collected_page", "1")
					}
					want := "/stats?" + query.Encode()
					want += "#" + strings.ToLower(series) + "-days"
					if !exists || got != want {
						t.Errorf("%s %d/%d %s href=%q, want %q", series, collection, analysis, direction.name, got, want)
						continue
					}
					destinationURL, err := url.Parse(got)
					if err != nil {
						t.Fatal(err)
					}
					destinationURL.Fragment = ""
					code, destination := get(t, h, destinationURL.String())
					if code != http.StatusOK {
						t.Fatalf("pager destination status=%d", code)
					}
					for _, rangeText := range []string{fmt.Sprintf("Days %d–%d of 30", (c-1)*5+1, c*5), fmt.Sprintf("Days %d–%d of 30", (a-1)*5+1, a*5)} {
						if !strings.Contains(destination, rangeText) {
							t.Errorf("%s destination missing %s", got, rangeText)
						}
					}
					wantSources := 0
					if source != "" {
						wantSources = 20
					}
					if gotRows := len(statisticsRows(t, destination, "By day collected, and by source within it", "day-source")); gotRows != wantSources {
						t.Errorf("%s selected source rows=%d, want %d", got, gotRows, wantSources)
					}
				}
			}
		}
	}
}

func TestStatisticsHistoryPreservesInterestRows(t *testing.T) {
	h := newTestServer(t, statisticsFixture(30, 30, 20))
	grouped := func(value string) string { return strings.ReplaceAll(value, " ", thousandsSeparator) }
	want := [][]string{{"AI", "25", grouped("1 200 000"), grouped("12 000"), grouped("1 212 000"), grouped("48 480")}, {"Computer Science", "15", grouped("704 322"), grouped("8 480"), grouped("712 802"), grouped("47 520")}}
	for collection := 1; collection <= 6; collection++ {
		for analysis := 1; analysis <= 6; analysis++ {
			_, body := get(t, h, fmt.Sprintf("/stats?collected_page=%d&analyzed_page=%d", collection, analysis))
			if got := statisticsRows(t, body, "Tokens by interest", ""); !reflect.DeepEqual(got, want) {
				t.Errorf("collection %d analysis %d interest rows=%v, want %v", collection, analysis, got, want)
			}
		}
	}
}

func statisticsNavigationLinks(t *testing.T, body, label string) map[string]string {
	t.Helper()
	doc, err := nethtml.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	var walk func(*nethtml.Node, bool)
	walk = func(n *nethtml.Node, inNav bool) {
		if n.Data == "nav" {
			for _, attr := range n.Attr {
				if attr.Key == "aria-label" && attr.Val == label {
					inNav = true
				}
			}
		}
		if inNav && n.Data == "a" {
			for _, attr := range n.Attr {
				if attr.Key == "href" && n.FirstChild != nil {
					for _, name := range []string{"Newer", "Older"} {
						if strings.Contains(n.FirstChild.Data, name) {
							links[name] = attr.Val
						}
					}
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, inNav)
		}
	}
	walk(doc, false)
	return links
}
