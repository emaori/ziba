// Package web serves the reading interface: the latest digest, browsing by
// category, the archive, and the article reader.
//
// Pages are rendered on the server with html/template. There is no build step
// and no JavaScript toolchain: one binary serves the whole interface, which is
// the point of a Go monolith you can run on a small machine.
package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
)

//go:embed templates/*.html static/*
var assets embed.FS

// templateFuncs are the helpers available inside every template.
var templateFuncs = template.FuncMap{
	"lower": strings.ToLower,
	"icons": func() []string {
		return []string{"tick", "down", "up", "close", "check", "restore", "search", "filter", "chevron"}
	},
	"collectionTime": func(next time.Time) string {
		return strings.TrimPrefix(strings.TrimPrefix(nextCollectionLabel(next), "Next collection "), "today ")
	},
	"version":  itemVersion,
	"statuses": func() []string { return []string{"All", "Enabled", "Disabled"} },
	"removal": func(kind string, id any, name string, v any) suggestion {
		return suggestion{Action: fmt.Sprintf("/setup/%s/%v/remove", kind, id), Name: name, Version: itemVersion(v)}
	},
	"nextTheme": func(theme string) string {
		return map[string]string{"System": "Light", "Light": "Dark", "Dark": "System"}[theme]
	},
	"themeIcon": func(theme string) string {
		return map[string]string{"System": "◐", "Light": "☀", "Dark": "☾"}[theme]
	},
	"sourceDetail":       sourceDetail,
	"sourceSearchOrigin": sourceSearchOrigin,
	"priorities":         priorities,
	"styles":             func() []string { return []string{"Ziba", "Studio", "Classic", "Pixel M0"} },
	"themes":             func() []string { return []string{"System", "Light", "Dark"} },
	"formatInterval": func(s config.CollectionSchedule) string {
		n, u := scheduleParts(preferredInterval(s))
		return fmt.Sprintf("%d %s", n, u)
	},
	"paragraphs":  paragraphs,
	"reportLabel": reportLabel,
	"dateTime":    func(t time.Time) string { return t.Local().Format("2 Jan 2006 15:04:05 MST") },
	"shortDate":   shortDate,
	"dateParts": func(date string) [2]string {
		if i := strings.LastIndexByte(date, ' '); i >= 0 {
			return [2]string{date[:i], date[i:]}
		}
		return [2]string{date, ""}
	},
	"calendarDate":      calendarDate,
	"join":              strings.Join,
	"add":               func(a, b int) int { return a + b },
	"card":              articleCard,
	"analysisTextLimit": analysisTextLimit,

	// Token counts run to seven figures, and an unbroken run of digits cannot
	// be read at a glance — the difference between 1904322 and 190432 is the
	// whole point of the table.
	"thousands":           thousands,
	"isoDate":             func(t time.Time) string { return t.Format(time.DateOnly) },
	"age":                 age,
	"nextCollectionLabel": nextCollectionLabel,

	// pathEscape, not the built-in urlquery, for anything that lands in a URL
	// *path*. urlquery writes a space as "+", which a query string decodes back
	// to a space but a path does not — so "Computer Science" became the literal
	// "Computer+Science" and matched no interest. Paths need "%20".
	"pathEscape": url.PathEscape,

	// dayLink builds an address for the day view, carrying the interest filter
	// along. Written here rather than assembled in the template so that the two
	// halves are escaped the way each needs — and so a link cannot be built
	// with only one of them remembered.
	"dayLink": dayLink,
}

type textLimitNotice struct {
	Total int64
	Limit int64
}

func analysisTextLimit(text string) *textLimitNotice {
	count := utf8.RuneCountInString(text)
	if count <= domain.AnalysisTextLimit {
		return nil
	}
	return &textLimitNotice{Total: int64(count), Limit: domain.AnalysisTextLimit}
}

type cardView struct {
	Featured bool
	domain.Article
	LinkwardenEnabled bool
	ReturnTo          string
	StayOnPage        bool
	PublicationDate   string
	Notice            string
}

func articleCard(article domain.Article, page *readingPage, position ...int) cardView {
	card := cardView{Article: article, LinkwardenEnabled: page.LinkwardenEnabled, ReturnTo: page.ReturnTo, PublicationDate: shortDate(article.PublishedAt)}
	if len(position) > 0 {
		card.Featured = position[0] < 2
	}
	if !page.Day.IsZero() {
		card.PublicationDate = calendarDate(page.Day)
	}
	if page.NoticeID == article.ID {
		card.Notice = page.Notice
	}
	// Only these two lists keep a story in place when its read state changes.
	path, _, _ := strings.Cut(card.ReturnTo, "?")
	if path == "/archive" || path == "/day" {
		card.StayOnPage = true
		card.ReturnTo += fmt.Sprintf("#article-%d", article.ID)
	}
	return card
}

func age(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// dayLink addresses one day, keeping the interest filter if there is one.
func dayLink(day time.Time, interest string) string {
	query := url.Values{"date": {day.Format(time.DateOnly)}}
	if interest != "" {
		query.Set("interest", interest)
	}
	return "/day?" + query.Encode()
}

// paragraphs splits stored article text into paragraphs for the reader.
//
// The text is plain: extraction stripped the markup, which is what makes it
// safe to store and re-render. Returning []string rather than HTML keeps it
// that way — the template escapes each paragraph, so a page can never inject
// markup into the reader.
func paragraphs(text string) []string {
	var out []string
	for _, block := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(block); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func shortDate(t time.Time) string { return calendarDate(t.Local()) }

// Calendar days already have a date. Converting them to local time can shift it.
func calendarDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return strings.Replace(t.Format("2 Jan 2006"), " Sep ", " Sept ", 1)
}

// Server holds everything the handlers need.
type Server struct {
	settingsWrite   sync.Mutex // Serialize web configuration read-modify-write cycles.
	reports         reportStore
	reading         readingStore
	statistics      statisticsStore
	configuration   configurationStore
	collectionState collectionStateStore
	csrfToken       string
	linkwarden      linkwardenClient

	// interests drive the tab bar and are the only values the interest routes
	// accept. They come from the reader's configured interests in PostgreSQL,
	// so the tabs reflect the reader's own subjects rather than categories
	// invented by the model.
	interests []string
	threshold domain.RelevanceScore

	// pages holds one fully independent template set per page, keyed by file
	// name. They cannot share a set: every page defines a template called
	// "content", and in a shared set the last one parsed would silently
	// overwrite the rest — every page would then render the same body.
	pages map[string]*template.Template
}

type linkwardenClient interface {
	Configure(linkwarden.Configuration)
	Collections(context.Context) ([]linkwarden.Collection, error)
	Tags(context.Context) ([]linkwarden.Tag, error)
	CreateLink(context.Context, linkwarden.Link) error
	Test(context.Context) error
}

// New parses the templates and wires the routes. Parsing at startup means a
// broken template fails on boot rather than on the first request that hits it.
func New(store Store, interests config.Interests) (*Server, error) {
	token, err := newCSRFToken()
	if err != nil {
		return nil, err
	}
	return newServer(store, interests, token)
}

func newServer(store Store, interests config.Interests, csrfToken string) (*Server, error) {
	files, err := fs.Glob(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}

	pages := make(map[string]*template.Template, len(files))
	for _, file := range files {
		name := path.Base(file)
		if name == layoutFile || strings.HasPrefix(name, "_") {
			continue // the frame, not a page
		}

		funcs := template.FuncMap{}
		for name, fn := range templateFuncs {
			funcs[name] = fn
		}
		funcs["pageName"] = func() string { return strings.TrimSuffix(name, ".html") }
		funcs["csrfToken"] = func() string { return csrfToken }

		set, err := template.New(name).Funcs(funcs).
			ParseFS(assets, "templates/"+layoutFile, "templates/_*.html", file)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		pages[name] = set
	}

	if len(pages) == 0 {
		return nil, fmt.Errorf("no page templates found")
	}

	names := make([]string, 0, len(interests.Topics))
	for _, topic := range interests.Topics {
		names = append(names, topic.Topic)
	}

	configuration, _ := any(store).(configurationStore)
	collectionState, _ := any(store).(collectionStateStore)
	return &Server{
		reading:         store,
		reports:         store,
		statistics:      store,
		configuration:   configuration,
		collectionState: collectionState,
		csrfToken:       csrfToken,
		linkwarden:      linkwarden.NewClient(),
		interests:       names,
		threshold:       domain.RelevanceScore(interests.Threshold),
		pages:           pages,
	}, nil
}

func newCSRFToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate CSRF token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// layoutFile holds the frame every page is rendered into.
const layoutFile = "layout.html"

// Handler returns the routed handler for the whole interface.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /appearance", s.handleAppearance)
	mux.HandleFunc("GET /{$}", s.handleDigest)
	mux.HandleFunc("GET /interest/{name}", s.handleInterest)
	mux.HandleFunc("GET /day", s.handleDay)
	mux.HandleFunc("GET /article/{id}", s.handleArticle)
	mux.HandleFunc("GET /article/{id}/report", s.handleArticleReport)
	mux.HandleFunc("POST /article/{id}/report", s.handleArticleReport)
	mux.HandleFunc("GET /reports", s.handleReports)
	mux.HandleFunc("GET /reports/{id}", s.handleReport)
	mux.HandleFunc("POST /reports/{id}/close", s.handleCloseReport)
	mux.HandleFunc("GET /article/{id}/linkwarden", s.handleLinkwardenArticle)
	mux.HandleFunc("POST /article/{id}/linkwarden", s.handleLinkwardenArticle)
	mux.HandleFunc("GET /archive", s.handleArchiveAll)
	mux.HandleFunc("GET /stats", s.handleActivity)
	mux.HandleFunc("GET /status", s.handleCollectionStatus)
	mux.HandleFunc("GET /setup", s.handleSetup)
	mux.HandleFunc("GET /setup/interests", s.handleSetupInterests)
	mux.HandleFunc("GET /setup/interest/new", s.handleInterestForm)
	mux.HandleFunc("POST /setup/interest/new", s.handleInterestForm)
	mux.HandleFunc("GET /setup/interest/{id}", s.handleInterestForm)
	mux.HandleFunc("POST /setup/interest/{id}", s.handleInterestForm)
	mux.HandleFunc("POST /setup/interests/preset/{id}", s.handleInterestPreset)
	mux.HandleFunc("POST /setup/interest/{id}/remove", s.handleSetupInterestRemove)
	mux.HandleFunc("GET /setup/interest/{id}/remove", s.handleSetupInterestRemove)
	mux.HandleFunc("GET /setup/sources", s.handleSetupSources)
	mux.HandleFunc("POST /setup/sources", s.handleSetupSources)
	mux.HandleFunc("GET /setup/schedule", s.handleSetupSchedule)
	mux.HandleFunc("POST /setup/schedule", s.handleSetupSchedule)
	mux.HandleFunc("GET /setup/source/new", s.handleSource)
	mux.HandleFunc("POST /setup/source/new", s.handleSource)
	mux.HandleFunc("GET /setup/source/{id}", s.handleSource)
	mux.HandleFunc("POST /setup/source/{id}", s.handleSource)
	mux.HandleFunc("POST /setup/sources/preset/{id}", s.handleSourcePreset)
	mux.HandleFunc("POST /setup/source/{id}/remove", s.handleSetupSourceRemove)
	mux.HandleFunc("GET /setup/source/{id}/remove", s.handleSetupSourceRemove)
	mux.HandleFunc("GET /setup/schedule/preview", s.handleSchedulePreview)
	mux.HandleFunc("GET /settings/schedule/preview", s.handleSchedulePreview)
	mux.HandleFunc("GET /settings/appearance", s.handleSettings)
	mux.HandleFunc("GET /settings/digest", s.handleSettings)
	mux.HandleFunc("GET /settings/integrations", s.handleSettings)
	mux.HandleFunc("POST /settings/interest/{id}/priority", s.handleQuickEdit)
	mux.HandleFunc("POST /settings/source/{id}/enabled", s.handleQuickEdit)
	mux.HandleFunc("GET /settings", s.handleSettings)
	mux.HandleFunc("GET /settings/interests", s.handleSettings)
	mux.HandleFunc("GET /settings/sources", s.handleSettings)
	mux.HandleFunc("GET /settings/schedule", s.handleSettings)
	mux.HandleFunc("GET /settings/linkwarden", s.handleSettings)
	mux.HandleFunc("POST /settings/schedule", s.handleSettingsSchedule)
	mux.HandleFunc("POST /settings/linkwarden", s.handleSettingsLinkwarden)
	mux.HandleFunc("GET /settings/interest/new", s.handleInterestForm)
	mux.HandleFunc("POST /settings/interest/new", s.handleInterestForm)
	mux.HandleFunc("GET /settings/interest/{id}", s.handleInterestForm)
	mux.HandleFunc("POST /settings/interest/{id}", s.handleInterestForm)
	mux.HandleFunc("POST /settings/interests/preset/{id}", s.handleInterestPreset)
	mux.HandleFunc("POST /settings/interests/threshold", s.handleThreshold)
	mux.HandleFunc("GET /settings/source/new", s.handleSource)
	mux.HandleFunc("GET /settings/source/{id}", s.handleSource)
	mux.HandleFunc("POST /settings/source/{id}", s.handleSource)
	mux.HandleFunc("POST /settings/source/new", s.handleSource)
	mux.HandleFunc("POST /settings/sources/preset/{id}", s.handleSourcePreset)

	// Marking read changes state, so it is a post and never a link: a crawler
	// or a prefetching browser must not be able to empty the reading list.
	mux.HandleFunc("POST /article/{id}/archive", s.handleArchive)
	mux.HandleFunc("POST /article/{id}/unarchive", s.handleArchive)

	mux.Handle("GET /static/", noCache(http.FileServerFS(assets)))

	return s.setupGate(mux)
}

// Embedded assets have no useful modification time for HTTP revalidation.
// Asking browsers to revalidate prevents an old app.js from surviving an image
// upgrade and silently losing newer progressive enhancements.
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// Use a single English grouping convention in tables and chart labels.
const thousandsSeparator = ","

func thousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}

	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteString(thousandsSeparator)
		}
		b.WriteRune(r)
	}
	return sign + b.String()
}
