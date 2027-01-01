package web

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/store"
)

type activityPage struct {
	*statisticsPage
	query                        url.Values
	Section, Heading             string
	Period                       int
	Activity                     store.Activity
	Groups                       []activityGroup
	Selected, SelectedEnd        string
	Older, Newer                 string
	Daily                        []store.ReadingCount
	Peak                         int
	TopSources, TopInterests     []store.ReadingCount
	Sort, Search                 string
	Rows                         []store.ReadingCount
	Detail                       *store.ReadingCount
	Metric                       string
	Articles                     []domain.Article
	Previous, Next               string
	First, Last, Total, NextSize int
	Pending, Failed              int
	Display, Group, Measure      string
	Measures                     []activityOption
	Chart                        []reportRow
}

type activityOption struct{ Key, Label string }

type activityGroup struct {
	Start, End, Label, Range, FullRange string
	Read, High                          int
}

var activitySections = map[string]string{
	"overview": "Overview", "reading": "Reading", "sources": "Sources", "interests": "Interests",
	"health": "System health", "usage": "AI usage",
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	s.prepareStatistics(w, r, func(history *statisticsPage) {
		interests, threshold, err := s.currentValues(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		q := r.URL.Query()
		p := &activityPage{statisticsPage: history, Section: q.Get("section"), Period: 7, query: url.Values{}}
		if q.Get("period") == "30" {
			p.Period = 30
			p.query.Set("period", "30")
		}
		if _, ok := activitySections[p.Section]; !ok {
			p.Section = "overview"
			// Old bookmarks can point at *both* independent histories.
			if hasHistorySelection(q) {
				p.Section = "history"
			}
		}
		p.Heading = activitySections[p.Section]
		if p.Section == "history" {
			p.Heading = "Administration"
		} else {
			p.query.Set("section", p.Section)
		}
		p.Activity, err = s.statistics.ReadingActivity(r.Context(), p.Period, int(threshold), interests)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		p.restoreSelections(q)
		p.prepareReports(q)
		switch p.Section {
		case "overview", "reading":
			p.prepareDays(q.Get("days"))
			if p.Section == "overview" {
				p.TopSources = topActivity(p.Activity.Sources, "high")
				p.TopInterests = topActivity(p.Activity.Interests, "read")
			}
		case "sources", "interests":
			if err := s.prepareComparison(r, p, q, interests, int(threshold)); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		p.Title = p.Heading + " · Statistics"
		p.ReturnTo = p.Link()
		s.render(w, r, "activity.html", p)
	})
}

// Build GET forms and links from validated selections only. An omitted field
// is supplied by the form itself, or resets when its parent selection changes.
func (p *activityPage) Fields(exclude ...string) url.Values {
	fields := url.Values{}
	for k, v := range p.query {
		if !slices.Contains(exclude, k) {
			fields.Set(k, v[0])
		}
	}
	return fields
}

func (p *activityPage) Link(changes ...string) string {
	q := p.Fields()
	for i := 0; i < len(changes); i += 2 {
		if changes[i+1] == "" {
			q.Del(changes[i])
		} else {
			q.Set(changes[i], changes[i+1])
		}
	}
	return (&url.URL{Path: "/stats", RawQuery: q.Encode()}).String()
}

func (p *activityPage) SectionLink(section string) string {
	return "/stats?" + p.sectionQuery(section).Encode()
}

// Old fragment-only bookmarks refer to headings in the table view.
func (p *activityPage) TableLink(section string) string {
	q := p.sectionQuery(section)
	q.Set("display", "tables")
	return "/stats?" + q.Encode()
}

func (p *activityPage) sectionQuery(section string) url.Values {
	q := p.Fields("section", "id", "page", "metric")
	q.Set("section", section)
	if p.Section != section {
		for _, field := range []string{"display", "group", "measure", "q", "sort", "days"} {
			if q.Has(field) {
				q.Set(p.Section+"_"+field, q.Get(field))
			}
			q.Del(field)
			if q.Has(section + "_" + field) {
				q.Set(field, q.Get(section+"_"+field))
				q.Del(section + "_" + field)
			}
		}
	}
	return q
}

// Independently scoped filters survive an explicit return via Overview.
func (p *activityPage) restoreSelections(q url.Values) {
	for _, section := range []string{"sources", "interests"} {
		if section == p.Section {
			continue
		}
		if order := checkedOption(q.Get(section+"_sort"), p.Orders(), ""); order != "" {
			p.query.Set(section+"_sort", order)
		}
		if search := activitySearch(q.Get(section + "_q")); search != "" {
			p.query.Set(section+"_q", search)
		}
	}
	if days := q.Get("reading_days"); p.Period == 30 && p.Section != "reading" && days != "" {
		if _, err := time.Parse(time.DateOnly, days); err == nil || days == "all" {
			p.query.Set("reading_days", days)
		}
	}
}

func activitySearch(search string) string {
	search = strings.TrimSpace(search)
	if utf8.RuneCountInString(search) > 120 {
		return string([]rune(search)[:120])
	}
	return search
}

func (p *activityPage) prepareDays(selected string) {
	size := 1
	if p.Period == 30 {
		size = 5
	}
	days := p.Activity.Days
	p.Peak = 1
	for start := 0; start < len(days); start += size {
		group := days[start:min(start+size, len(days))]
		first, last := group[0].Date, group[len(group)-1].Date
		g := activityGroup{
			Start: first.Format(time.DateOnly), End: last.Format(time.DateOnly),
			Label: first.Format("Mon"), FullRange: calendarDate(first),
		}
		if size > 1 {
			g.Label = strings.TrimSuffix(calendarDate(first), first.Format(" 2006"))
			from := g.Label
			if first.Month() == last.Month() {
				from = first.Format("2")
			}
			g.Range = from + "–" + strings.TrimSuffix(calendarDate(last), last.Format(" 2006"))
			g.FullRange += " to " + calendarDate(last)
		}
		for _, day := range group {
			g.Read += day.Read
			g.High += day.High
		}
		p.Peak = max(p.Peak, g.Read, g.High)
		p.Groups = append(p.Groups, g)
	}
	if p.Section != "reading" {
		return
	}
	p.Daily = slices.Clone(days)
	if size == 5 && len(p.Groups) > 0 {
		p.Selected = selected
		if selected != "all" {
			index := slices.IndexFunc(p.Groups, func(g activityGroup) bool { return g.Start == selected })
			if index < 0 {
				index = len(p.Groups) - 1
			}
			p.Selected = p.Groups[index].Start
			p.SelectedEnd = p.Groups[index].End
			if index > 0 {
				p.Older = p.Groups[index-1].Start
			}
			if index+1 < len(p.Groups) {
				p.Newer = p.Groups[index+1].Start
			}
		}
		p.query.Set("days", p.Selected)
	}
	slices.Reverse(p.Daily)
}

// The chart and the range selector share one 30-day calendar. Render the
// selected range even without JavaScript and keep the other dates hidden.
func (p *activityPage) Visible(day time.Time) bool {
	date := day.Format(time.DateOnly)
	return p.SelectedEnd == "" || date >= p.Selected && date <= p.SelectedEnd
}

func (p *activityPage) Number(value int) string {
	return thousands(int64(value))
}

func (p *activityPage) CountSize() float64 {
	digits := 0
	for _, row := range p.Rows {
		digits = max(digits, utf8.RuneCountInString(p.Number(row.High))+utf8.RuneCountInString(p.Number(row.Published)))
	}
	return float64(digits) + 2.8
}

func (p *activityPage) Remaining() int {
	return p.Total - p.Last
}

func (p *activityPage) DateChoices() []activityGroup {
	groups := slices.Clone(p.Groups)
	slices.Reverse(groups)
	return groups
}

func (p *activityPage) Percentage(value, total int) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(value) / float64(total)
}

func (p *activityPage) Orders() []activityOption {
	return []activityOption{
		{"high", "High priority (count)"}, {"share", "High priority (%)"}, {"read", "Most read"},
		{"least", "Fewest read"}, {"total", "Most published"}, {"label", "Name A–Z"},
	}
}

func share(row store.ReadingCount) float64 {
	if row.Published == 0 {
		return -1
	}
	return float64(row.High) / float64(row.Published)
}

func sortActivity(rows []store.ReadingCount, order string) {
	slices.SortFunc(rows, func(a, b store.ReadingCount) int {
		var primary int
		switch order {
		case "high":
			primary = cmp.Compare(b.High, a.High)
		case "share":
			primary = cmp.Compare(share(b), share(a))
		case "read":
			primary = cmp.Compare(b.Read, a.Read)
		case "least":
			primary = cmp.Compare(a.Read, b.Read)
		case "label":
			primary = cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}
		return cmp.Or(primary, cmp.Compare(b.Published, a.Published), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}

func topActivity(rows []store.ReadingCount, order string) []store.ReadingCount {
	selected := slices.DeleteFunc(slices.Clone(rows), func(row store.ReadingCount) bool {
		if order == "read" {
			return row.Read == 0
		}
		return row.Published == 0
	})
	sortActivity(selected, order)
	return selected[:min(3, len(selected))]
}

func (p *activityPage) DetailLink(row store.ReadingCount) string {
	metric := "published"
	switch {
	case (p.Sort == "least" || p.Sort == "read") && row.Read > 0, row.Published == 0:
		metric = "read"
	case p.Sort != "total" && p.Sort != "least" && p.Sort != "read" && row.High > 0:
		metric = "high"
	}
	return p.Link("id", strconv.FormatInt(row.ID, 10), "metric", metric)
}

func (p *activityPage) Matches(name string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(p.Search))
}

func (p *activityPage) MatchCount() int {
	count := 0
	for _, row := range p.Rows {
		if p.Matches(row.Name) {
			count++
		}
	}
	return count
}

const activityPageSize = 10

func (s *Server) prepareComparison(r *http.Request, p *activityPage, q url.Values, interests []string, minimum int) error {
	rows := p.Activity.Sources
	p.Sort = "high"
	if p.Section == "interests" {
		rows = p.Activity.Interests
		p.Sort = "read"
	}
	p.Sort = checkedOption(q.Get("sort"), p.Orders(), p.Sort)
	p.query.Set("sort", p.Sort)
	p.Search = activitySearch(q.Get("q"))
	if p.Search != "" {
		p.query.Set("q", p.Search)
	}
	id, err := strconv.ParseInt(q.Get("id"), 10, 64)
	for i, row := range rows {
		if err == nil && id > 0 && row.ID == id {
			p.Detail = &rows[i]
		}
		if row.Published > 0 || row.Read > 0 {
			p.Rows = append(p.Rows, row)
		}
	}
	if p.Detail == nil {
		sortActivity(p.Rows, p.Sort)
		return nil
	}
	p.Heading = p.Detail.Name
	p.query.Set("id", strconv.FormatInt(id, 10))
	p.Metric = q.Get("metric")
	switch p.Metric {
	case "read":
		p.Total = p.Detail.Read
	case "high":
		p.Total = p.Detail.High
	default:
		p.Metric = "published"
		p.Total = p.Detail.Published
	}
	p.query.Set("metric", p.Metric)
	if p.Total == 0 {
		return nil
	}
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	page = min(page, 1+(p.Total-1)/activityPageSize)
	offset := (page - 1) * activityPageSize
	if page > 1 {
		p.query.Set("page", strconv.Itoa(page))
		p.Previous = p.Link("page", strconv.Itoa(page-1))
	}
	p.Articles, err = s.statistics.ActivityArticles(r.Context(), store.ActivityQuery{
		Period: p.Period, Minimum: minimum, Interests: interests, Group: p.Section, ID: id, Metric: p.Metric, Offset: offset,
	})
	if err != nil {
		return err
	}
	p.First = offset + 1
	p.Last = offset + len(p.Articles)
	if p.Last < p.Total && len(p.Articles) == activityPageSize {
		p.NextSize = min(activityPageSize, p.Total-p.Last)
		p.Next = p.Link("page", strconv.Itoa(page+1))
	}
	return nil
}

func checkedOption(value string, options []activityOption, fallback string) string {
	for _, option := range options {
		if option.Key == value {
			return value
		}
	}
	return fallback
}

var collectionMeasures = []activityOption{
	{"stored", "Stored"}, {"collected", "Collected"}, {"links", "Links"}, {"duplicate", "Duplicates"},
	{"skipped", "Skipped"}, {"messages", "Messages / issues"}, {"pending", "Pending"},
}
var tokenMeasures = []activityOption{
	{"total", "Total tokens"}, {"average", "Tokens per article"}, {"input", "Input tokens"},
	{"output", "Output tokens"}, {"articles", "Articles"},
}

func (p *activityPage) prepareReports(q url.Values) {
	for _, queue := range p.Backlogs {
		p.Pending += queue.Pending
		p.Failed += queue.Failed
	}
	// Preserve each report's independent selections across sidebar navigation.
	for _, section := range []string{"health", "usage"} {
		prefix := section + "_"
		if section == p.Section {
			prefix = ""
		}
		measures, display := collectionMeasures, "tables"
		if section == "usage" {
			measures, display = tokenMeasures, "charts"
		}
		if v := q.Get(prefix + "display"); v == "charts" || v == "tables" {
			display = v
			p.query.Set(prefix+"display", v)
		}
		group := "all"
		if q.Get(prefix+"group") == "days" {
			group = "days"
			p.query.Set(prefix+"group", group)
		}
		measure := checkedOption(q.Get(prefix+"measure"), measures, measures[0].Key)
		if q.Has(prefix + "measure") {
			p.query.Set(prefix+"measure", measure)
		}
		if section == p.Section {
			p.Display, p.Group, p.Measure, p.Measures = display, group, measure, measures
		}
	}
	for key, bounds := range map[string]statisticsPagination{"collected_page": p.CollectionDays, "analyzed_page": p.AnalysisDays} {
		if bounds.Start > 1 {
			p.query.Set(key, strconv.Itoa(1+(bounds.Start-1)/statsPageSize))
		}
	}
	for _, day := range p.ByDay {
		if day.Expanded {
			p.query.Set("sources", day.Day.Format(time.DateOnly))
		}
	}
	// The existing history builder owns clamping, disclosure and date anchors.
	// Carry the current report choices into its validated destinations.
	for _, pager := range []*statisticsPagination{&p.CollectionDays, &p.AnalysisDays} {
		pager.Newer = p.historyLink(pager.Newer)
		pager.Older = p.historyLink(pager.Older)
	}
	for i := range p.ByDay {
		p.ByDay[i].ToggleURL = p.historyLink(p.ByDay[i].ToggleURL)
	}
	if p.Display == "charts" {
		p.prepareChart()
	}
}

func hasHistorySelection(q url.Values) bool {
	return q.Has("collected_page") || q.Has("analyzed_page") || q.Has("sources")
}

func (p *activityPage) historyLink(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	for k, v := range p.Fields("collected_page", "analyzed_page", "sources") {
		q.Set(k, v[0])
	}
	// Keep the combined view when the last page or disclosure parameter
	// disappears. Period and report preferences alone open the Overview.
	if p.Section == "history" && !hasHistorySelection(q) {
		q.Set("collected_page", "1")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type reportValue struct {
	Label  string
	Amount int64
}

type reportRow struct {
	Label, Target, Toggle, Date, FullDate, Metric, ID string
	Amount                                            int64
	Key, Group                                        string
	Nested                                            bool
	InputWidth                                        float64
	Width                                             float64
	Values                                            []reportValue
	Expanded                                          bool
	Sources                                           []reportRow
}

func (p *activityPage) reportRow(label string, values ...int64) reportRow {
	row := reportRow{Label: label, Group: "source"}
	for i, m := range p.Measures {
		if m.Key == p.Measure {
			row.Amount = values[i]
			row.Metric = m.Label
			row.Key = strings.ToUpper(m.Key[:1]) + m.Key[1:]
			if m.Key == "average" {
				row.Key = "PerArticle"
			}
		}
		row.Values = append(row.Values, reportValue{m.Label, values[i]})
	}
	return row
}

func (p *activityPage) collectionRow(label string, t store.Tally) reportRow {
	return p.reportRow(label, int64(t.Stored), int64(t.Collected()), int64(t.Links), int64(t.Duplicate), int64(t.Skipped), int64(t.Messages+t.Roundups), int64(t.Pending))
}

func (p *activityPage) prepareChart() {
	dated := p.Group == "days"
	switch {
	case p.Section == "usage":
		rows := p.TokensByInterest
		if dated {
			rows = p.TokensByDay
		}
		for i, t := range rows {
			label, target := t.Label, "/interest/"+url.PathEscape(t.Label)
			if dated {
				label, target = calendarDate(t.Day), ""
			}
			row := p.reportRow(label, t.Total(), p.PerArticle(t), t.Input, t.Output, int64(t.Articles))
			if t.Total() != 0 {
				row.InputWidth = 100 * float64(t.Input) / float64(t.Total())
			}
			row.Group = "interest"
			row.ID = fmt.Sprintf("interest-%d", i)
			if dated {
				row.Group = "day"
				row.ID = "analysis-" + t.Day.Format(time.DateOnly)
			}
			row.Target = target
			p.Chart = append(p.Chart, row)
		}
	case dated:
		for _, day := range p.ByDay {
			row := p.collectionRow(calendarDate(day.Day), day.Tally)
			row.Group = "day"
			row.Date = day.Day.Format(time.DateOnly)
			row.FullDate = day.Day.Format("2 January 2006")
			row.ID = "collection-" + row.Date
			row.Target = dayLink(day.Day, "")
			if len(day.Sources) > 0 {
				row.Toggle = day.ToggleURL
			}
			row.Expanded = day.Expanded
			if row.Expanded {
				for i, src := range day.Sources {
					item := p.collectionRow(src.Source, src)
					item.Nested = true
					item.ID = fmt.Sprintf("source-%s-%d", row.Date, i)
					row.Sources = append(row.Sources, item)
				}
				scaleReport(row.Sources, true)
			}
			p.Chart = append(p.Chart, row)
		}
	default:
		for i, src := range p.BySource {
			item := p.collectionRow(src.Source, src)
			item.ID = fmt.Sprintf("source-%d", i)
			p.Chart = append(p.Chart, item)
		}
	}
	scaleReport(p.Chart, !dated)
}

func scaleReport(rows []reportRow, rank bool) {
	if rank {
		slices.SortStableFunc(rows, func(a, b reportRow) int { return cmp.Compare(b.Amount, a.Amount) })
	}
	var peak int64 = 1
	for _, row := range rows {
		peak = max(peak, row.Amount)
	}
	for i, row := range rows {
		rows[i].Width = 100 * float64(row.Amount) / float64(peak)
	}
}

// Present the nearest whole token without losing precision on large totals.
// The underlying tally keeps its integer quotient for non-display callers.
func (p *activityPage) PerArticle(t store.TokenTally) int64 {
	count := int64(t.Articles)
	average := t.PerArticle()
	if count > 0 {
		remainder := t.Total() % count
		if remainder >= count-remainder {
			average++
		}
	}
	return average
}

// The charts display whole percentages, with half a point rounded up.
func (p *activityPage) PriorityShare(row store.ReadingCount) string {
	if row.Published == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", math.Round(share(row)*100))
}

func (p *activityPage) TokenShare(value int64) string {
	if p.Tokens.Total() == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f%%", math.Round(100*float64(value)/float64(p.Tokens.Total())))
}

func (p *activityPage) ActiveInterests() int {
	active := 0
	for _, row := range p.Activity.Interests {
		if row.Published > 0 || row.Read > 0 {
			active++
		}
	}
	return active
}

func (p *activityPage) SourcePeak() int {
	peak := 0
	for _, row := range p.TopSources {
		peak = max(peak, row.Published)
	}
	return peak
}

func (p *activityPage) InputWidth() float64 {
	if p.Tokens.Total() == 0 {
		return 0
	}
	return 100 * float64(p.Tokens.Input) / float64(p.Tokens.Total())
}
