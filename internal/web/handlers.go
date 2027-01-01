package web

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
	"github.com/emaori/ziba/internal/store"
)

// listPageSize bounds how much of an interest or the archive one page shows.
const listPageSize = 50

type readingStore interface {
	DigestPreview(context.Context, []string) ([101]int, error)
	CountArchive(context.Context, []string) (int, error)
	LatestDigest(ctx context.Context) (domain.Digest, error)
	Article(ctx context.Context, id int64) (domain.Article, error)
	SetArchived(ctx context.Context, id int64, archived bool) error
	ArticlesByInterest(ctx context.Context, interest string, threshold domain.RelevanceScore, limit, offset int) ([]domain.Article, error)
	CountArticlesByInterest(ctx context.Context, interest string, threshold domain.RelevanceScore) (int, error)
	ArticlesOnDay(ctx context.Context, interest string, day time.Time, interests []string) ([]domain.Article, error)
	DayNavigation(ctx context.Context, interest string, day time.Time, interests []string) (store.DayNavigation, error)
	Archive(ctx context.Context, limit, offset int, interests []string) ([]domain.Article, error)
}

type statisticsStore interface {
	ReadingActivity(context.Context, int, int, []string) (store.Activity, error)
	ActivityArticles(context.Context, store.ActivityQuery) ([]domain.Article, error)
	TalliesBySource(ctx context.Context) ([]store.Tally, error)
	TalliesByDay(ctx context.Context, limit int) ([]store.DayTally, error)
	Articles(ctx context.Context, interests []string, threshold int) (store.ArticleStats, error)

	Tokens(ctx context.Context) (store.TokenTally, error)
	TokensByInterest(ctx context.Context, interests []string) ([]store.TokenTally, error)
	TokensByDay(ctx context.Context, limit int) ([]store.TokenTally, error)
	Backlogs(ctx context.Context) ([]store.Backlog, error)
}

// Store is the constructor contract for the web application. Handlers use the
// narrower capabilities above; keeping their composition here preserves the
// existing public API while the package is split gradually.
type Store interface {
	reportStore
	readingStore
	statisticsStore
}

type configurationStore interface {
	Configuration(ctx context.Context) (store.Configuration, error)
	SaveSetupInterests(ctx context.Context, interests config.Interests) error
	SaveSetupSources(ctx context.Context, interests config.Interests, sources []domain.Source) error
	DeleteSetupSource(ctx context.Context, id int64) error
	SaveSchedule(ctx context.Context, schedule config.CollectionSchedule) error
	FinishSetup(ctx context.Context, interests config.Interests, sources []domain.Source, collectNow bool) error
	SaveConfiguration(ctx context.Context, interests config.Interests, sources []domain.Source) error
	SaveLinkwarden(ctx context.Context, configuration linkwarden.Configuration) error
}

type collectionStateStore interface {
	CollectionState(ctx context.Context) (running bool, completed uint64, err error)
}

// handleInterest lists one interest's unread articles, most relevant first.
func (s *Server) handleInterest(w http.ResponseWriter, r *http.Request) {
	interests, threshold, err := s.currentValues(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	interest := r.PathValue("name")
	if !knownInterest(interests, interest) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}

	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	offset = max(offset, 0)

	articles, err := s.reading.ArticlesByInterest(r.Context(), interest, threshold, listPageSize, offset)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	total, err := s.reading.CountArticlesByInterest(r.Context(), interest, threshold)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	s.render(w, r, "interest.html", &readingPage{
		layoutData: layoutData{Title: interest, Active: interest}, Interest: interest,
		Articles: articles, Offset: offset, PageSize: listPageSize, Total: total, HasMore: total > offset && total-offset > len(articles),
	})
}

// handleDay shows everything for one day — read, unread, and below threshold.
// This is the view that hides nothing.
func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	interests, _, err := s.currentValues(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	interest := r.URL.Query().Get("interest")
	if interest != "" && !knownInterest(interests, interest) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}

	day := time.Now()
	if raw := r.URL.Query().Get("date"); raw != "" {
		parsed, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
		day = parsed
	}

	articles, err := s.reading.ArticlesOnDay(r.Context(), interest, day, interests)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	nav, err := s.reading.DayNavigation(r.Context(), interest, day, interests)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	// Include a requested empty day in the picker bounds. Otherwise native
	// validation prevents even a change of interest on this page.
	if !nav.First.IsZero() && day.Format(time.DateOnly) < nav.First.Format(time.DateOnly) {
		nav.First = day
	}
	if !nav.Last.IsZero() && day.Format(time.DateOnly) > nav.Last.Format(time.DateOnly) {
		nav.Last = day
	}
	s.render(w, r, "day.html", &readingPage{
		layoutData: layoutData{Title: "By day", Active: interest}, Interest: interest,
		Articles: articles, Nav: nav, Day: day,
	})
}

func (s *Server) handleDigest(w http.ResponseWriter, r *http.Request) {
	digest, err := s.reading.LatestDigest(r.Context())
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "digest.html", &readingPage{layoutData: layoutData{Title: "Last 24 hours"}, Digest: digest})
}

func (s *Server) handleArticle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}

	article, err := s.reading.Article(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}

	cfg, configErr := s.currentConfiguration(r)
	if configErr != nil {
		s.fail(w, r, configErr)
		return
	}
	s.render(w, r, "article.html", &readingPage{layoutData: layoutData{Title: article.Title, LinkwardenEnabled: cfg.Linkwarden.Enabled}, Article: article})
}

// handleArchive marks an article read, or puts it back.
//
// It answers a form post and redirects, rather than rendering. That is the
// post-redirect-get pattern, and it is what stops the browser's back button and
// refresh from silently repeating the action.
//
// Unless the post came from the page's own script, which asks for no reply at
// all: reloading to change one button threw the reader back to the top of the
// page. The redirect remains the answer to a plain form post, so the button
// still works with the script absent.
func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}

	action := r.PathValue("action")
	if action == "" {
		action = path.Base(r.URL.Path)
	}
	if action != "archive" && action != "unarchive" {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if err := parseRequestForm(r); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}

	archived := action == "archive"
	if err := s.reading.SetArchived(r.Context(), id, archived); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
		s.fail(w, r, err)
		return
	}

	if r.Header.Get(asyncHeader) != "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, articleReturnTo(r.PostForm.Get("return_to"), backTo(r), id), http.StatusSeeOther)
}

// asyncHeader marks a post made by app.js rather than by submitting a form.
// Only a same-origin script can set it — a cross-site form post cannot add a
// header — so honouring it does not widen what a hostile page can do here.
const asyncHeader = "X-Ziba-Async"

// parseRequestForm accepts both ordinary browser submissions and FormData
// requests made by progressive JavaScript enhancements. Keeping this decision
// in one place prevents a new async form from silently losing its CSRF field.
func parseRequestForm(r *http.Request) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return err
	}
	if mediaType == "multipart/form-data" {
		return r.ParseMultipartForm(32 << 10)
	}
	return r.ParseForm()
}

// backTo works out where to send the reader after they press a button.
//
// The referer is the page they were on. Only a same-site address is honoured:
// following an arbitrary one would turn this into an open redirect, letting
// another site bounce a visitor onward through us.
func backTo(r *http.Request) string {
	referer, err := url.Parse(r.Referer())
	if err != nil || referer.Path == "" {
		return "/"
	}
	if referer.Host != "" && referer.Host != r.Host {
		return "/"
	}

	back := referer.EscapedPath()
	if referer.RawQuery != "" {
		back += "?" + referer.RawQuery
	}
	return localReturnTo(back, "/")
}

func (s *Server) handleArchiveAll(w http.ResponseWriter, r *http.Request) {
	interests, _, err := s.currentValues(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	offset = max(offset, 0)

	articles, err := s.reading.Archive(r.Context(), listPageSize, offset, interests)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	total, err := s.reading.CountArchive(r.Context(), interests)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "list.html", &readingPage{Total: total, HasMore: total > offset && total-offset > len(articles),
		layoutData: layoutData{Title: "Archive"}, Articles: articles, Offset: offset, PageSize: listPageSize,
	})
}

// Keep the existing history of the latest 30 active dates in each series.
const statsDays = 30
const statsPageSize = 5

// prepareStatistics shares the two independent histories across views.
func (s *Server) prepareStatistics(w http.ResponseWriter, r *http.Request, render func(*statisticsPage)) {
	interests, threshold, err := s.currentValues(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	bySource, err := s.statistics.TalliesBySource(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	byDay, err := s.statistics.TalliesByDay(r.Context(), statsDays)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	library, err := s.statistics.Articles(r.Context(), interests, int(threshold))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tokens, err := s.statistics.Tokens(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tokensByInterest, err := s.statistics.TokensByInterest(r.Context(), interests)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tokensByDay, err := s.statistics.TokensByDay(r.Context(), statsDays)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	backlogs, err := s.statistics.Backlogs(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}

	// Rows that finished before outcomes were recorded. Worth naming rather
	// than folding into another column, so the totals stay honest.
	unknown := 0
	for _, tally := range bySource {
		unknown += tally.Unknown
	}

	collectionPage := statisticsPageIndex(r.URL.Query().Get("collected_page"), len(byDay))
	analysisPage := statisticsPageIndex(r.URL.Query().Get("analyzed_page"), len(tokensByDay))
	collectionDays := statisticsBounds(collectionPage, len(byDay))
	analysisDays := statisticsBounds(analysisPage, len(tokensByDay))
	collectionDays.Label = "Collection day history"
	analysisDays.Label = "Analysis day history"
	selected := ""
	for _, day := range byDay[collectionDays.Start:collectionDays.End] {
		if day.Day.Format("2006-01-02") == r.URL.Query().Get("sources") {
			selected = day.Day.Format("2006-01-02")
		}
	}
	link := func(collection, analysis int, source, fragment string) string {
		query := url.Values{}
		if collection > 0 {
			query.Set("collected_page", strconv.Itoa(collection+1))
		}
		if analysis > 0 {
			query.Set("analyzed_page", strconv.Itoa(analysis+1))
		}
		if source != "" {
			query.Set("sources", source)
		}
		return (&url.URL{Path: "/stats", RawQuery: query.Encode(), Fragment: fragment}).String()
	}
	if collectionPage > 0 {
		collectionDays.Newer = link(collectionPage-1, analysisPage, "", "collection-days")
	}
	if collectionDays.End < len(byDay) {
		collectionDays.Older = link(collectionPage+1, analysisPage, "", "collection-days")
	}
	if analysisPage > 0 {
		analysisDays.Newer = link(collectionPage, analysisPage-1, selected, "analysis-days")
	}
	if analysisDays.End < len(tokensByDay) {
		analysisDays.Older = link(collectionPage, analysisPage+1, selected, "analysis-days")
	}
	var days []statisticsDay
	for _, day := range byDay[collectionDays.Start:collectionDays.End] {
		date := day.Day.Format("2006-01-02")
		expanded := date == selected
		source := date
		if expanded {
			source = ""
		}
		days = append(days, statisticsDay{DayTally: day, Expanded: expanded,
			ToggleURL: link(collectionPage, analysisPage, source, "sources-"+date)})
	}
	// Bounds are zero-based for slicing; display a human-readable first day.
	if collectionDays.Total > 0 {
		collectionDays.Start++
	}
	if analysisDays.Total > 0 {
		analysisDays.Start++
	}
	render(&statisticsPage{
		layoutData: layoutData{Title: "Statistics"}, BySource: bySource, ByDay: days,
		Library: library, Unknown: unknown,
		Tokens: tokens, TokensByInterest: tokensByInterest, TokensByDay: tokensByDay[analysisPage*statsPageSize : analysisDays.End],
		Backlogs: backlogs, CollectionDays: collectionDays, AnalysisDays: analysisDays,
	})
}

// Invalid pages start at the newest dates; stale positive pages use the last
// available page so a bookmarked URL never hides existing history.
func statisticsPageIndex(value string, total int) int {
	page, err := strconv.Atoi(value)
	if err != nil || page < 1 || total == 0 {
		return 0
	}
	return min(page-1, (total-1)/statsPageSize)
}

func statisticsBounds(page, total int) statisticsPagination {
	start := page * statsPageSize
	return statisticsPagination{Start: start, End: min(start+statsPageSize, total), Total: total}
}

func knownInterest(interests []string, name string) bool {
	for _, i := range interests {
		if i == name {
			return true
		}
	}
	return false
}

// Carry a confirmed write across its redirect without changing the saved
// return URL. Bind the short-lived notice to the exact page and consume it
// once. No submitted article text or connection settings enter the cookie.
func articleSuccess(w http.ResponseWriter, r *http.Request, target string, id int64, action string) {
	savedRedirect(w, r, target, "article_success", fmt.Sprintf("%d:%s", id, action))
}

func savedRedirect(w http.ResponseWriter, r *http.Request, target, key, value string) {
	page, _, _ := strings.Cut(target, "#")
	signature := itemVersion([3]string{key, page, value})
	http.SetCookie(w, &http.Cookie{Name: key, Value: value + "." + signature, Path: "/", MaxAge: 60, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func savedAction(w http.ResponseWriter, r *http.Request, key string) string {
	c, err := r.Cookie(key)
	if err != nil || r.Method != http.MethodGet {
		return ""
	}
	value, signature, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(itemVersion([3]string{key, r.URL.RequestURI(), value}))) {
		return ""
	}
	http.SetCookie(w, &http.Cookie{Name: key, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	return value
}

func (layout *layoutData) readArticleNotice(w http.ResponseWriter, r *http.Request) {
	value := savedAction(w, r, "article_success")
	rawID, action, _ := strings.Cut(value, ":")
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return
	}
	layout.NoticeID = id
	switch action {
	case "report":
		layout.Notice = "Report submitted."
	case "linkwarden", "linkwarden-bottom":
		layout.Notice = "Saved to Linkwarden."
		layout.NoticeBottom = action == "linkwarden-bottom"
	}
}

// render writes the page. The tab bar is the same on every screen, so it is
// filled in here rather than in each handler.
func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data templateData) {
	interests, threshold, err := s.currentValues(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	layout := data.layout()
	layout.readArticleNotice(w, r)
	layout.Interests = interests
	layout.Style, layout.Theme = appearance(r)
	layout.Threshold = threshold
	layout.Browse = name == "digest.html" || name == "interest.html" || name == "list.html" || name == "day.html"
	layout.Directory = slices.Clone(interests)
	slices.SortFunc(layout.Directory, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	_, settings := data.(*settingsPage)
	layout.SettingsArea = settings
	if reading, ok := data.(*readingPage); ok {
		layout.HasStories = layout.Browse && (len(reading.Articles) > 0 || len(reading.Digest.Articles) > 0)
	}
	if p, ok := data.(*settingsPage); ok {
		p.Saved = p.savedNotice(savedAction(w, r, "settings_success"))
		if err := s.preparePreferences(r, p, name); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if !layout.SetupMode {
		cfg, cfgErr := s.currentConfiguration(r)
		if cfgErr != nil {
			s.fail(w, r, cfgErr)
			return
		}
		layout.schedule(cfg)
		layout.AllDisabled = len(cfg.Sources) > 0
		for _, src := range cfg.Sources {
			if src.Enabled {
				layout.AllDisabled = false
				break
			}
		}
		layout.LinkwardenEnabled = cfg.Linkwarden.Enabled
		if layout.ReturnTo == "" {
			layout.ReturnTo = r.URL.RequestURI()
		}
		if s.collectionState != nil {
			layout.CollectionRunning, layout.CollectionCompleted, cfgErr = s.collectionState.CollectionState(r.Context())
			if cfgErr != nil {
				s.fail(w, r, cfgErr)
				return
			}
		}
	}

	set, ok := s.pages[name]
	if !ok {
		s.fail(w, r, errors.New("no such template: "+name))
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// "layout" is the frame; each page supplies the "content" it wraps.
	if err := set.ExecuteTemplate(w, "layout", data); err != nil {
		// Too late for a status code: the response is already partly written.
		slog.Error("render failed", "template", name, "error", err)
	}
}

func (s *Server) handleCollectionStatus(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	running, completed := false, uint64(0)
	if s.collectionState != nil {
		running, completed, err = s.collectionState.CollectionState(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	var next time.Time
	if cfg.Schedule.Every > 0 {
		next = cfg.Schedule.At.NextEvery(time.Now(), cfg.Schedule.Every)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Running   bool      `json:"running"`
		Completed uint64    `json:"completed"`
		Disabled  bool      `json:"disabled"`
		Next      time.Time `json:"next"`
		NextLabel string    `json:"next_label"`
	}{running, completed, cfg.Schedule.Every <= 0, next, nextCollectionLabel(next)})
}

func nextCollectionLabel(next time.Time) string {
	if next.IsZero() {
		return ""
	}
	now := time.Now()
	day := "on " + next.Format("2 Jan")
	if next.YearDay() == now.YearDay() && next.Year() == now.Year() {
		day = "today"
	} else if tomorrow := now.AddDate(0, 0, 1); next.YearDay() == tomorrow.YearDay() && next.Year() == tomorrow.Year() {
		day = "tomorrow"
	}
	return fmt.Sprintf("Next collection %s at %s", day, next.Format("15:04"))
}

func (s *Server) currentValues(r *http.Request) ([]string, domain.RelevanceScore, error) {
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		return nil, 0, err
	}
	names := make([]string, 0, len(cfg.Interests.Topics))
	for _, interest := range cfg.Interests.Topics {
		names = append(names, interest.Topic)
	}
	return names, domain.RelevanceScore(cfg.Interests.Threshold), nil
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("request failed", "path", r.URL.Path, "error", err)
	s.pageError(w, r, http.StatusInternalServerError, "something went wrong")
}

func (layout *layoutData) schedule(cfg store.Configuration) {
	layout.ScheduleDisabled = cfg.Schedule.Every <= 0
	if !layout.ScheduleDisabled {
		layout.NextCollection = cfg.Schedule.At.NextEvery(time.Now(), cfg.Schedule.Every)
	}
}

// Error rendering must also work when configuration or collection status
// is unavailable. Keep plain text for scripted requests and API clients.
func (s *Server) pageError(w http.ResponseWriter, r *http.Request, code int, message string) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") || r.URL.Path == "/status" {
		http.Error(w, message, code)
		return
	}
	data := &layoutData{Title: http.StatusText(code), SetupMode: strings.HasPrefix(r.URL.Path, "/setup")}
	data.Style, data.Theme = appearance(r)
	// Keep the clock when the setup gate already has the schedule. Never
	// retry a failed configuration or status lookup while rendering errors.
	if cfg, ok := r.Context().Value(requestConfigurationKey{}).(store.Configuration); ok && !data.SetupMode {
		data.schedule(cfg)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if err := s.pages["error.html"].ExecuteTemplate(w, "layout", struct {
		*layoutData
		Message string
	}{data, message}); err != nil {
		slog.Error("error page render failed", "error", err)
	}
}
