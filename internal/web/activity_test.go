package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/store"
)

type activityFixture struct {
	*statisticsFixtureStore
	queries         []store.ActivityQuery
	period, minimum int
	interests       []string
}

func (f *activityFixture) ReadingActivity(ctx context.Context, period, minimum int, interests []string) (store.Activity, error) {
	f.period, f.minimum, f.interests = period, minimum, interests
	a, _ := f.fakeStore.ReadingActivity(ctx, period, minimum, interests)
	a.Days[0].Read = 4
	a.Days[period-1].Published = 32
	a.Days[period-1].High = 12
	a.Published, a.High, a.Read, a.Active = 32, 12, 4, 1
	a.Sources = []store.ReadingCount{
		{ID: 17, Name: "Alpha", Published: 10, High: 9, Read: 1},
		{ID: 19, Name: "Renamed <feed>", Published: 21, High: 2, Read: 1},
		{ID: 23, Name: "Alpha", Published: 1, High: 1},
		{ID: 29, Name: "Older", Read: 2},
		{ID: 33, Name: "Inactive"},
	}
	a.Interests = []store.ReadingCount{
		{ID: 34, Name: "AI", Published: 10, High: 9, Read: 2},
		{ID: 35, Name: "Robotics", Published: 21, High: 2, Read: 4},
	}
	return a, f.fail("reading")
}

func (f *activityFixture) ActivityArticles(_ context.Context, q store.ActivityQuery) ([]domain.Article, error) {
	f.queries = append(f.queries, q)
	total := 21
	if q.ID == 34 {
		total = 10
	}
	if q.ID == 17 {
		total = 10
	}
	if q.Metric == "high" {
		total = 2
	}
	if q.Metric == "read" {
		total = 1
		if q.ID == 29 {
			total = 2
		}
	}
	var articles []domain.Article
	for i := q.Offset; i < min(total, q.Offset+10); i++ {
		article := sampleArticle()
		article.ID = int64(i + 1)
		article.Title = fmt.Sprintf("Article %d <script>", i+1)
		article.Summary = "<img onerror=alert()>"
		article.ContentQuality = domain.ContentMismatched
		article.Categories = nil
		article.FullText = "do not expose retained bodies"
		article.URL = "javascript:alert()"
		article.ReadingValue = nil
		article.ArchivedAt = time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
		if q.Metric == "read" && q.ID == 29 {
			article.PublishedAt = time.Date(2026, 8, 4, 12, 0, 0, 0, time.Local)
			if i == 1 {
				article.PublishedAt = time.Time{}
				article.CollectedAt = article.ArchivedAt.AddDate(0, 0, -12)
			}
		}
		articles = append(articles, article)
	}
	return articles, f.fail("detail")
}

func activityTestServer(t *testing.T) (http.Handler, *activityFixture) {
	t.Helper()
	f := &activityFixture{statisticsFixtureStore: statisticsFixture(11, 6, 2)}
	return newTestServer(t, f), f
}

func activityHTML(t *testing.T, h http.Handler, path string, want ...string) string {
	t.Helper()
	status, body := get(t, h, path)
	if status != http.StatusOK || !strings.Contains(body, "</html>") || strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("incomplete or unsafe template for %s (status %d)", path, status)
	}
	for _, text := range want {
		if !strings.Contains(body, text) {
			t.Errorf("%s missing %q", path, text)
		}
	}
	return body
}

func TestActivityOverview(t *testing.T) {
	h, f := activityTestServer(t)
	body := activityHTML(t, h, "/stats?period=-1&section=invalid", `data-stat-section="overview"`, `value="7" selected`, "On 1 of 7 days", "12 <small>of 32", "Top sources", "Renamed &lt;feed&gt;", "Most read interests", "Administration", "Reading activity")
	if f.period != 7 || f.minimum != 60 || !reflect.DeepEqual(f.interests, []string{"AI", "Robotics"}) {
		t.Fatalf("reading inputs: %+v", f)
	}
	if strings.Contains(body, "Inactive") || strings.Contains(body, "Older") || strings.Index(body, ">Robotics<") > strings.Index(body, ">AI<") || len(f.queries) != 0 {
		t.Fatal("overview included inactive rows, reordered interests or fetched articles")
	}
	activityHTML(t, newTestServer(t, &fakeStore{}), "/stats", "No articles were published or marked read in this period.")
}

func TestActivityLegacyBookmarks(t *testing.T) {
	h, f := activityTestServer(t)
	for _, source := range []string{"/stats", "/stats?section=overview&period=30&health_display=charts&usage_display=charts"} {
		body := activityHTML(t, h, source)
		if strings.Contains(body, `class="figures-table"`) || len(f.queries) > 0 {
			t.Fatal("overview should not render administration tables or request article details")
		}
		_, region, ok := strings.Cut(body, `<nav class="stat-jumps history-bookmarks" aria-label="Administration shortcuts">`)
		if !ok {
			t.Fatal("missing shared bookmark navigation")
		}
		region, _, _ = strings.Cut(region, "</nav>")
		for _, tc := range []struct{ id, section, label string }{
			{"queues", "health", "System health · Processing queues"},
			{"sources", "health", "System health · By source"},
			{"collection-days", "health", "System health · Collection history"},
			{"tokens", "usage", "AI usage · Tokens"},
			{"analysis-days", "usage", "AI usage · Analysis history"},
		} {
			id := `id="` + tc.id + `"`
			_, link, found := strings.Cut(region, `<a `+id+` href="`)
			if !found || strings.Count(body, id) != 1 {
				t.Errorf("%s: expected one focusable shortcut for %s", source, tc.id)
				continue
			}
			href, label, _ := strings.Cut(link, `">`)
			dest, err := url.Parse(html.UnescapeString(href))
			if err != nil || dest.Path != "/stats" || dest.Fragment != tc.id || dest.Query().Get("section") != tc.section ||
				dest.Query().Get("display") != "tables" || !strings.HasPrefix(label, tc.label+"</a>") {
				t.Errorf("%s: invalid shortcut %s: %q", source, tc.id, href)
				continue
			}
			if strings.Contains(source, "period=30") && dest.Query().Get("period") != "30" {
				t.Errorf("%s lost reading period", tc.id)
			}
			target := activityHTML(t, h, dest.RequestURI(), id+` tabindex="-1"`, `class="figures-table"`)
			if strings.Count(target, id) != 1 {
				t.Errorf("duplicate destination %s", tc.id)
			}
		}
	}
}

func TestActivityCombinedHistoryReturnsToFirstPage(t *testing.T) {
	h, _ := activityTestServer(t)
	for _, tc := range []struct{ name, query, nav, fragment string }{
		{"collection", "collected_page=2&analyzed_page=1", "Collection day history", "collection-days"},
		{"analysis", "collected_page=1&analyzed_page=2", "Analysis day history", "analysis-days"},
		{"collapse", "sources=2026-12-20", "", "sources-2026-12-20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := activityHTML(t, h, "/stats?period=30&usage_measure=output&"+tc.query, `data-stat-section="history"`)
			var link string
			if tc.nav != "" {
				link = statisticsNavigationLinks(t, body, tc.nav)["Newer"]
			} else {
				_, anchor, ok := strings.Cut(body, `id="sources-2026-12-20" href="`)
				if !ok {
					t.Fatal("missing source toggle")
				}
				href, _, _ := strings.Cut(anchor, `"`)
				link = html.UnescapeString(href)
			}
			dest, err := url.Parse(link)
			if err != nil || dest.Path != "/stats" || dest.Fragment != tc.fragment ||
				dest.Query().Get("period") != "30" || dest.Query().Get("usage_measure") != "output" {
				t.Fatalf("lost history destination or state: %q", link)
			}
			// Only the path and query arrive at the server, with or without scripts.
			result := activityHTML(t, h, dest.RequestURI(), `data-stat-section="history"`, "Days 1–5 of 11", "Days 1–5 of 6", `id="`+tc.fragment+`"`)
			if strings.Contains(result, `class="day-source"`) {
				t.Fatal("unexpected source expansion on return")
			}
		})
	}
}

// The store returns PostgreSQL dates as UTC midnight, even when the server
// displays ordinary timestamps in a different time zone.
type activityCalendarFixture struct{ *fakeStore }

func (f *activityCalendarFixture) ReadingActivity(_ context.Context, period, _ int, _ []string) (store.Activity, error) {
	source := store.ReadingCount{ID: 19, Name: "Calendar", Published: 1, High: 1, Read: 1}
	activity := store.Activity{ReadingCount: source, Active: 1, Sources: []store.ReadingCount{source}}
	for i := range period {
		day := date(2027, 1, 1).AddDate(0, 0, i+1-period)
		activity.Days = append(activity.Days, store.ReadingCount{Date: day})
	}
	activity.Days[period-2].Published = 1
	activity.Days[period-2].High = 1
	activity.Days[period-1].Read = 1
	return activity, nil
}

func (f *activityCalendarFixture) ActivityArticles(context.Context, store.ActivityQuery) ([]domain.Article, error) {
	article := sampleArticle()
	article.PublishedAt = date(2026, 12, 31)
	article.ArchivedAt = date(2027, 1, 1)
	return []domain.Article{article}, nil
}

func checkActivityCalendarDates(t *testing.T) {
	t.Helper()
	h := newTestServer(t, &activityCalendarFixture{&fakeStore{}})
	activityHTML(t, h, "/stats?section=reading", "1 Jan 2027, 1 marked read, 0 high priority", "31 Dec 2026, 0 marked read, 1 high priority",
		`<th scope="row">1 Jan 2027</th>`, `<th scope="row">31 Dec 2026</th>`)
	activityHTML(t, h, "/stats?section=sources&id=19&metric=read", "Marked read 1 Jan 2027", "Published 31 Dec 2026")
	for _, metric := range []string{"published", "high"} {
		activityHTML(t, h, "/stats?section=sources&id=19&metric="+metric, "31 Dec 2026</span>")
	}
}

func TestActivityReadingCalendar(t *testing.T) {
	h, f := activityTestServer(t)
	body := activityHTML(t, h, "/stats?section=reading", "14 Dec 2026", "20 Dec 2026", "4 marked read", "12 high priority")
	if strings.Count(body, "data-reading-date=") != 7 || strings.Contains(body, "data-day-group=") {
		t.Fatal("weekly calendar must retain all seven dates")
	}
	for _, tc := range []struct {
		days, selected, first, last string
		count, disabled             int
	}{
		{"", "2026-12-16", "20 Dec 2026", "16 Dec 2026", 5, 1},
		{"bad", "2026-12-16", "20 Dec 2026", "16 Dec 2026", 5, 1},
		{"2026-12-01", "2026-12-01", "5 Dec 2026", "1 Dec 2026", 5, 0},
		{"2026-11-21", "2026-11-21", "25 Nov 2026", "21 Nov 2026", 5, 1},
		{"all", "all", "20 Dec 2026", "21 Nov 2026", 30, 2},
	} {
		t.Run(tc.selected, func(t *testing.T) {
			body := activityHTML(t, h, "/stats?section=reading&period=30&days="+tc.days,
				`value="`+tc.selected+`" selected`, `aria-label="Dates in table"`, `name="period" value="30"`, `4 marked read, 0 high priority`, `0 marked read, 12 high priority`)
			_, table, found := strings.Cut(body, `id="reading-days"`)
			visible := regexp.MustCompile(`<tr data-reading-date="[^"]+">\s*<th scope="row">([^<]+)</th>`).FindAllStringSubmatch(table, -1)
			if !found || f.period != 30 || strings.Count(body, "data-day-group=") != 6 ||
				strings.Count(table, "data-reading-date=") != 30 || len(visible) != tc.count ||
				strings.Count(body, `aria-disabled="true" disabled`) != tc.disabled ||
				visible[0][1] != tc.first || visible[len(visible)-1][1] != tc.last {
				t.Fatal("daily table, groups and pager disagree")
			}
			selected := 1
			if tc.selected == "all" {
				selected = 0
			}
			if len(regexp.MustCompile(`data-day-group="[^"]+" aria-controls="reading-days" aria-pressed="true"`).FindAllString(body, -1)) != selected {
				t.Fatal("chart selection disagrees with date picker")
			}
		})
	}
}

func TestActivityComparison(t *testing.T) {
	h, f := activityTestServer(t)
	for _, tc := range []struct{ section, sort, first string }{
		{"sources", "", "17"}, {"sources", "share", "23"}, {"sources", "read", "29"}, {"sources", "least", "23"}, {"sources", "total", "19"}, {"sources", "label", "17"}, {"interests", "", "35"},
	} {
		body := activityHTML(t, h, "/stats?section="+tc.section+"&sort="+tc.sort)
		_, rows, _ := strings.Cut(body, `class="comparison-list"`)
		_, first, ok := strings.Cut(rows, `id="compare-`)
		if !ok || !strings.HasPrefix(first, tc.first+`"`) {
			t.Errorf("%s/%s wrong first row", tc.section, tc.sort)
		}
	}
	body := activityHTML(t, h, "/stats?section=sources&q=alpha", "2 of 4 sources", `id="compare-17"`, `id="compare-23"`, `9 <span class="out-of">of 10`, "90%", `0 <span class="out-of">of 0`, "—", `q=alpha`)
	if strings.Contains(body, "Inactive") || strings.Contains(body, "NaN") {
		t.Fatal("invalid empty groups")
	}
	activityHTML(t, h, "/stats?section=sources&id=33&metric=high", "Inactive", "No articles in this selection.", `value="high" aria-pressed="true"`)
	body = activityHTML(t, h, "/stats?section=sources&id=-1&q="+url.QueryEscape("<script>"+strings.Repeat("ø", 140)), "No matching sources.", "&lt;script&gt;")
	if strings.Contains(body, strings.Repeat("ø", 121)) || len(f.queries) > 0 {
		t.Fatal("unbounded search or unrequested detail query")
	}
}

func TestActivityArticlePages(t *testing.T) {
	h, f := activityTestServer(t)
	for _, tc := range []struct {
		params, metric string
		offset, rows   int
		more           bool
	}{
		{"id=17", "published", 0, 10, false},
		{"id=19&metric=invalid&page=bad", "published", 0, 10, true},
		{"id=19&metric=published&page=2", "published", 10, 10, true},
		{"id=19&page=999", "published", 20, 1, false},
		{"id=19&page=99999999999999999999999", "published", 0, 10, true},
		{"id=19&metric=read", "read", 0, 1, false},
		{"id=19&metric=high", "high", 0, 2, false},
	} {
		t.Run(tc.params, func(t *testing.T) {
			f.queries = nil
			body := activityHTML(t, h, "/stats?section=sources&period=30&q=feed&sort=total&"+tc.params, "data-comparison-back", "Limited overview", "Unscored", "&lt;img onerror=alert()&gt;", "View article in Ziba", `name="q" value="feed"`)
			if len(f.queries) != 1 {
				t.Fatalf("expected one detail call, got %d", len(f.queries))
			}
			q := f.queries[0]
			if q.Period != 30 || q.Minimum != 60 || q.Group != "sources" || q.Metric != tc.metric || q.Offset != tc.offset || len(q.Interests) != 2 {
				t.Fatalf("unexpected detail query %+v", q)
			}
			if strings.Count(body, "class=\"compare-title\"") != tc.rows || strings.Contains(body, `id="next-articles"`) != tc.more || strings.Contains(body, "Previous 10") != (tc.offset > 0) {
				t.Error("wrong page size or direction")
			}
			if strings.Contains(body, "do not expose") || strings.Contains(body, "javascript:") || strings.Contains(body, "<img onerror") || strings.Contains(body, "Mark read</button>") || strings.Contains(body, "/article/1/report") || strings.Contains(body, "/article/1/linkwarden") {
				t.Error("unsafe or mutating detail")
			}
			if tc.metric == "read" && !strings.Contains(body, "Marked read 18 Dec 2026") {
				t.Error("wrong date for marked read")
			}
		})
	}
}

func TestActivityReadPublicationDates(t *testing.T) {
	h, _ := activityTestServer(t)
	body := activityHTML(t, h, "/stats?section=sources&id=29&metric=read")
	known, unknown, ok := strings.Cut(body, `id="activity-article-2"`)
	if !ok || !strings.Contains(known, "Marked read 18 Dec 2026") || !strings.Contains(known, "Published 4 Aug 2026") {
		t.Error("a known publication date must remain distinct from the read date")
	}
	if !strings.Contains(unknown, "Marked read 18 Dec 2026") || !strings.Contains(unknown, "Publication date unknown") ||
		strings.Contains(unknown, "Published ") || strings.Contains(unknown, "6 Dec 2026") {
		t.Error("a missing publication date must not fall back to the read or collection date")
	}
}

func TestActivityInterestAndPeriodChange(t *testing.T) {
	h, f := activityTestServer(t)
	body := activityHTML(t, h, "/stats?section=interests&id=34&metric=published&sort=read&period=30&page=2", "View article in Ziba", "#compare-34")
	if !strings.Contains(body, `class="visually-hidden" role="status" data-article-count>Articles 1–10 of 10`) || strings.Contains(body, "data-compare-more") {
		t.Error("single-page detail should keep its range in the live region without paging controls")
	}
	if len(f.queries) != 1 || f.queries[0].Group != "interests" || f.queries[0].ID != 34 {
		t.Fatalf("interest selection: %+v", f.queries)
	}
	_, period, _ := strings.Cut(body, `class="stat-select"`)
	period, _, _ = strings.Cut(period, "</form>")
	if !strings.Contains(period, `name="id" value="34"`) || !strings.Contains(period, `name="metric" value="published"`) || strings.Contains(period, `name="page"`) {
		t.Error("period changes must retain group and metric and return to the first page")
	}
	activityHTML(t, h, "/stats?section=sources&id=19&page=2", "Show 1 more · 1 remaining", "Articles 11–20 of 21")
}

func TestActivityAdministration(t *testing.T) {
	h, _ := activityTestServer(t)
	activityHTML(t, h, "/stats?section=health", `value="tables" aria-pressed="true"`, "Processing queues", "Oldest pending", "Days 1–5 of 11")
	activityHTML(t, h, "/stats?section=usage", `value="charts" aria-pressed="true"`, "Input tokens", "Output tokens", "Tokens per article", "Total tokens", "Computer Science")
	body := activityHTML(t, h, "/stats?section=health&period=30&display=charts&group=days&measure=messages&collected_page=2&analyzed_page=2&sources=2026-12-10",
		"Days 6–10 of 11", "Hide sources for 10 December 2026, Messages / issues 14", "Synthetic source 02 on 2026-12-10", "Articles published on 10 December 2026", "Failed jobs")
	links := statisticsNavigationLinks(t, body, "Collection day history")
	if links["Older"] != "/stats?analyzed_page=2&collected_page=3&display=charts&group=days&measure=messages&period=30&section=health#collection-days" {
		t.Errorf("chart lost history state: %v", links)
	}
	body = activityHTML(t, h, "/stats?section=usage&group=days&measure=output&analyzed_page=2&collected_page=2&sources=2026-12-10", "Days 6–6 of 6", "4 Dec 2026", "Output tokens</dt><dd>105")
	links = statisticsNavigationLinks(t, body, "Analysis day history")
	if !strings.Contains(links["Newer"], "collected_page=2&group=days&measure=output&section=usage&sources=2026-12-10") {
		t.Errorf("analysis paging dropped collection selection: %v", links)
	}
	activityHTML(t, h, "/stats?section=usage&display=tables", "Tokens by interest", "By day analyzed", "Latest 30 active analysis dates")
}

func TestActivityStorageErrors(t *testing.T) {
	h, f := activityTestServer(t)
	for _, stage := range []string{"reading", "detail"} {
		f.failure = stage
		code, body := get(t, h, "/stats?section=sources&id=17")
		if code != http.StatusInternalServerError || strings.Contains(body, "synthetic unavailable") {
			t.Fatalf("%s error returned %d %q", stage, code, body)
		}
	}
}

func TestActivityComparisonLayout(t *testing.T) {
	h, _ := activityTestServer(t)
	for _, section := range []string{"sources", "interests"} {
		id := "17"
		if section == "interests" {
			id = "34"
		}
		for _, suffix := range []string{"", "&id=" + id} {
			path := "/stats?section=" + section + suffix
			body := activityHTML(t, h, path, `class="settings-shell stat-shell"`,
				`class="settings-side summary-side"`, `class="settings-panel"`,
				`class="settings-page stat-page" data-stat-section="`+section+`"`, `data-stat-period`)
			// A bare "interests" class applies the article metadata layout to
			// the entire settings panel, collapsing its width to zero.
			if strings.Contains(body, `class="statistics `+section+`"`) {
				t.Errorf("%s reused a section name as a layout class", path)
			}
			if suffix == "" {
				for _, control := range []string{`class="entry-search"`, `class="list-select"`, `class="compare-line compare-key"`, `class="share-track"`, `class="compare-read"`} {
					if !strings.Contains(body, control) {
						t.Errorf("%s missing comparison control %s", path, control)
					}
				}
			} else if !strings.Contains(body, `class="compare-metrics"`) || !strings.Contains(body, `class="compare-copy"`) {
				t.Errorf("%s missing comparison detail", path)
			}
		}
	}
}

func TestActivityReportValues(t *testing.T) {
	h, _ := activityTestServer(t)
	for _, tc := range []struct {
		path, heading, count string
		figures              int
	}{
		{"/stats?section=health", "How collection is counted", "440 articles analyzed", 6},
		{"/stats?section=usage&display=tables", "How tokens are counted", "21 analyzed articles", 4},
	} {
		body := activityHTML(t, h, tc.path, tc.heading)
		before, notes, ok := strings.Cut(body, tc.heading)
		if !ok || !strings.Contains(notes, tc.count) || strings.Contains(before, tc.count) {
			t.Errorf("%s should retain the analyzed count in its explanation", tc.path)
		}
		_, figures, _ := strings.Cut(before, `<section class="figures`)
		figures, _, _ = strings.Cut(figures, "</section>")
		if strings.Count(figures, "<p><strong>") != tc.figures {
			t.Errorf("%s expected %d figures", tc.path, tc.figures)
		}
	}
	activityHTML(t, h, "/stats?section=usage", `class="split-legend"`, "Usage across 21 analyzed articles.", `data-measure="Total"`, "1,212,000")
	activityHTML(t, h, "/stats?section=usage&measure=output", `data-measure="Output"`, `class="rank-meter"`)
	activityHTML(t, h, "/stats?section=health&display=charts", "440 articles analyzed", `class="queue-stages"`)
	p := &activityPage{statisticsPage: &statisticsPage{Tokens: store.TokenTally{Input: 1, Output: 7}}}
	if p.TokenShare(1) != "13%" || p.PriorityShare(store.ReadingCount{High: 1, Published: 8}) != "13%" {
		t.Error("half-percentage values must round up consistently")
	}
}

func TestActivityDateRangeLabels(t *testing.T) {
	p := &activityPage{Section: "reading", Period: 30, query: url.Values{}}
	for i := range p.Period {
		p.Activity.Days = append(p.Activity.Days, store.ReadingCount{Date: date(2026, 9, 3).AddDate(0, 0, i)})
	}
	p.prepareDays("2026-09-28")
	if g := p.Groups[5]; g.Label != "28 Sept" || g.Range != "28 Sept–2 Oct" || g.FullRange != "28 Sept 2026 to 2 Oct 2026" {
		t.Errorf("month boundary labels = %+v", g)
	}
	if p.Groups[0].Range != "3–7 Sept" || p.Selected != "2026-09-28" || p.SelectedEnd != "2026-10-02" {
		t.Errorf("abbreviating labels changed the date selection or same-month range")
	}
}

func TestActivityTokenAverage(t *testing.T) {
	h, f := activityTestServer(t)
	f.tokens = []store.TokenTally{{Day: date(2026, 9, 15), Input: 27756, Output: 4465, Articles: 19}}
	activityHTML(t, h, "/stats?section=usage&group=days&measure=average",
		"Per article<strong>1,696</strong>", "15 Sept 2026", "Tokens per article</dt><dd>1,696</dd>", `data-measure="PerArticle"`)
	body := activityHTML(t, h, "/stats?section=usage&display=tables",
		"<strong>1,696</strong><span>per article</span>", `data-label="Per article" class="n">1,696</td>`)
	for _, report := range []string{"interest", "analysis"} {
		_, table, found := strings.Cut(body, `data-report="`+report+`"`)
		table, _, _ = strings.Cut(table, "</table>")
		for _, label := range []string{"In", "Out", "Total", "Per article"} {
			if !found || !strings.Contains(table, `data-label="`+label+`"`) {
				t.Errorf("%s table lacks responsive label %q", report, label)
			}
		}
	}
	p := &activityPage{}
	for _, tc := range []struct {
		input    int64
		articles int
		want     int64
	}{{0, 0, 0}, {1, 2, 1}, {4, 3, 1}, {5, 3, 2}, {9007199254740993, 1, 9007199254740993}} {
		if got := p.PerArticle(store.TokenTally{Input: tc.input, Articles: tc.articles}); got != tc.want {
			t.Errorf("%d tokens across %d articles = %d, want %d", tc.input, tc.articles, got, tc.want)
		}
	}
}
