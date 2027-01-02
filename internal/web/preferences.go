package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/store"
)

func preferredInterval(s config.CollectionSchedule) time.Duration {
	if s.Every > 0 {
		return s.Every
	}
	if s.PausedEvery > 0 {
		return s.PausedEvery
	}
	return config.DefaultCollectEvery
}

// A private process key keeps write-only credentials in the revision without
// exposing a password verifier. Forms open across a restart must be reloaded.
var revisionKey = []byte(rand.Text())

func itemVersion(value any) string {
	switch v := value.(type) {
	case *domain.Source:
		if v != nil {
			return itemVersion(*v)
		}
	case domain.Source:
		in := sourceInput(v)
		if v.Newsletter != nil {
			in.Username, in.Password = v.Newsletter.Username, v.Newsletter.Password
		}
		value = in
	case config.Interest:
		value = struct {
			Key int64
			config.Interest
		}{v.ID, v}
	}
	data, _ := json.Marshal(value)
	mac := hmac.New(sha256.New, revisionKey)
	mac.Write(data)
	return fmt.Sprintf("%x", mac.Sum(nil))
}
func unchanged(w http.ResponseWriter, r *http.Request, item any) bool {
	if hmac.Equal([]byte(r.PostForm.Get("version")), []byte(itemVersion(item))) {
		return true
	}
	http.Error(w, "This entry changed. Reload the list and try again.", http.StatusConflict)
	return false
}

type suggestion struct {
	ID, Label, Action, Name, Version, Detail string
	Selected, Edited                         bool
}

func suggestions(cfg store.Configuration, feeds bool, setup bool) []suggestion {
	prefix := "/settings"
	if setup {
		prefix = "/setup"
	}
	var rows []suggestion
	if feeds {
		for _, p := range sourcePresets {
			choice := suggestion{ID: p.ID, Label: p.Label, Action: prefix + "/sources/preset/" + p.ID}
			expected, _ := store.ValidateSourceInput(p.Value, nil)
			choice.Detail = sourceDetail(expected)
			for _, src := range cfg.Sources {
				if src.URL != expected.URL || src.Type != expected.Type {
					continue
				}
				choice.Selected = true
				choice.Name = src.Name
				choice.Detail = sourceDetail(src)
				choice.Version = itemVersion(src)
				expected.ID = src.ID
				choice.Edited = sourceInput(src) != sourceInput(expected)
				choice.Action = fmt.Sprintf("/setup/source/%d/remove", src.ID)
				break
			}
			rows = append(rows, choice)
		}
		return rows
	}
	for _, p := range interestPresets {
		choice := suggestion{ID: p.ID, Label: p.Label, Action: prefix + "/interests/preset/" + p.ID, Detail: strings.Join(p.Value.Subtopics, ", ")}
		for i, topic := range cfg.Interests.Topics {
			if !strings.EqualFold(topic.Topic, p.Value.Topic) {
				continue
			}
			choice.Selected = true
			choice.Name = topic.Topic
			choice.Detail = strings.Join(topic.Subtopics, ", ")
			choice.Version = itemVersion(topic)
			choice.Edited = topic.Topic != p.Value.Topic || topic.Note != p.Value.Note || topic.Priority != p.Value.Priority || !slices.Equal(topic.Subtopics, p.Value.Subtopics)
			choice.Action = fmt.Sprintf("/setup/interest/%d/remove", i)
			break
		}
		rows = append(rows, choice)
	}
	return rows
}

type preferenceLink struct {
	Key, Label, URL, Description, Summary string
}
type preferenceGroup struct {
	Name  string
	Links []preferenceLink
}

func quantity(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

// The phone index describes each section in full. The sidebar keeps the same
// destinations and gives shorter summaries beside the active form.
func (p settingsPage) Navigation() []preferenceGroup {
	topics := p.Settings.Interests.Topics
	n := len(topics)
	subtopics := 0
	for _, item := range topics {
		subtopics += len(item.Subtopics)
	}
	interests := quantity(n, "topic")
	if subtopics > 0 {
		interests += " · " + quantity(subtopics, "subtopic")
	}
	sources, enabled := "No sources yet", "No sources yet"
	if total := len(p.Settings.Sources); total > 0 {
		sources = fmt.Sprintf("%d enabled · %d disabled", p.Enabled, total-p.Enabled)
		enabled = fmt.Sprintf("%d of %d enabled", p.Enabled, total)
	}
	interval, timing := "Off", "Automatic collection off"
	if p.CollectionRunning {
		interval, timing = "Collecting now", "Collecting now"
	} else if !p.ScheduleDisabled {
		amount, unit := scheduleParts(p.Settings.Schedule.Every)
		interval = fmt.Sprintf("Every %d %s", amount, unit)
		if amount == 1 {
			interval = "Every " + strings.TrimSuffix(unit, "s")
		}
		next := strings.TrimPrefix(nextCollectionLabel(p.NextCollection), "Next collection ")
		switch {
		case strings.HasPrefix(next, "today "):
			next = "Next " + strings.TrimPrefix(next, "today ")
		case strings.HasPrefix(next, "tomorrow "):
			next = "Tomorrow " + strings.TrimPrefix(next, "tomorrow ")
		}
		timing = interval + " · " + next
	}
	score := fmt.Sprintf("%d/100", p.Settings.Interests.Threshold)
	style := p.Style + " · " + p.Theme
	connection := "Linkwarden off"
	if p.Settings.Linkwarden.Enabled {
		connection = "Linkwarden connected"
	}
	return []preferenceGroup{
		{"Content", []preferenceLink{
			{"interests", "Interests", "/settings/interests", quantity(n, "interest"), interests},
			{"sources", "Sources", "/settings/sources", sources, enabled},
			{"digest", "Digest", "/settings/digest", "Minimum reading priority " + score, "Minimum score " + score},
		}},
		{"Collection", []preferenceLink{{"schedule", "Schedule", "/settings/schedule", timing, interval}}},
		{"Preferences", []preferenceLink{{"appearance", "Appearance", "/settings/appearance", style, style}}},
		{"Connections", []preferenceLink{{"linkwarden", "Integrations", "/settings/integrations", connection, connection}}},
	}
}

// Even an ordinary feed path can contain a private subscription token.
// Search the origin only, never copy the full URL into the list.
func sourceSearchOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func sourceDetail(src domain.Source) string {
	kind := "RSS"
	if src.Newsletter != nil {
		kind = "Newsletter"
	} else if src.Roundup {
		kind = "RSS roundup"
	}
	parts := []string{kind}
	if u, err := url.Parse(src.URL); err == nil && u.Host != "" {
		parts = append(parts, u.Host)
	}
	if src.Newsletter != nil && src.Newsletter.Folder != "" {
		parts = append(parts, src.Newsletter.Folder)
	}
	return strings.Join(parts, " · ")
}

func priorities(cfg store.Configuration) []int {
	levels := []int{1, 2, 3, 4, 5}
	for _, topic := range cfg.Interests.Topics {
		if topic.Priority > 5 && !slices.Contains(levels, topic.Priority) {
			levels = append(levels, topic.Priority)
		}
	}
	slices.Sort(levels)
	return levels
}

type scheduledRun struct {
	Day  string
	Time string
}

type collectionPreview struct {
	Day  string
	Runs []scheduledRun
}

func schedulePreview(s config.CollectionSchedule, now time.Time) *collectionPreview {
	if s.Every == 0 {
		return nil
	}
	next := now
	view := &collectionPreview{}
	for range 3 {
		next = s.At.NextEvery(next, s.Every)
		day := next.Format("Mon 2 Jan")
		switch calendarDate(next) {
		case calendarDate(now):
			day = "Today"
		case calendarDate(now.AddDate(0, 0, 1)):
			day = "Tomorrow"
		}
		view.Runs = append(view.Runs, scheduledRun{day, next.Format("15:04")})
	}
	if view.Runs[0].Day == view.Runs[2].Day {
		view.Day = view.Runs[0].Day
	}
	return view
}

func (s *Server) handleSchedulePreview(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	schedule, err := parseScheduleForm(r)
	if err != nil {
		http.Error(w, "Check the repeat interval and daily start.", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(schedulePreview(schedule, time.Now()))
}

// Only the kind of write and a stable row reference cross the redirect.
// Display names always come from the returned configuration.
func (p settingsPage) savedNotice(value string) string {
	action, key, _ := strings.Cut(value, ":")
	switch action {
	case "threshold":
		return "Minimum score saved for the next digest."
	case "schedule":
		return "Schedule saved"
	case "pause":
		return "Automatic collection paused"
	case "connect":
		return "Connection successful"
	case "disconnect":
		return "Linkwarden turned off"
	case "added", "saved":
		for i, v := range p.Settings.Interests.Topics {
			if key == fmt.Sprintf("interest-%d", i) {
				return v.Topic + " " + action
			}
		}
		for _, v := range p.Settings.Sources {
			if key == fmt.Sprintf("source-%d", v.ID) {
				return v.Name + " " + action
			}
		}
	}
	return ""
}

func savedEntry(w http.ResponseWriter, r *http.Request, target string, added bool) {
	page, key, ok := strings.Cut(target, "#")
	if !ok || !strings.HasPrefix(page, "/settings/") {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	action := "saved"
	if added {
		action = "added"
	}
	savedRedirect(w, r, target, "settings_success", action+":"+key)
}

func (s *Server) preparePreferences(r *http.Request, p *settingsPage, name string) error {
	if p.Error != "" {
		p.InvalidField = p.errorField()
	}
	p.ServerTime = time.Now().Format("Mon 2 Jan 15:04 MST")
	if name == "settings_sources.html" {
		ids := make([]int64, 0, len(p.Settings.Sources))
		for _, src := range p.Settings.Sources {
			ids = append(ids, src.ID)
		}
		reports, err := s.reports.SourceCollectionFailures(r.Context(), ids)
		if err != nil {
			return err
		}
		p.CollectionReports = reports
	}
	p.LegacyConnection = r.URL.Path == "/settings/linkwarden" && r.PostForm.Get("return_section") != "integrations"
	p.Preview = schedulePreview(p.Settings.Schedule, time.Now())
	for _, src := range p.Settings.Sources {
		if src.Enabled {
			p.Enabled++
		}
	}
	p.SetupList = name == "setup_interests.html" || name == "setup_sources.html"
	p.Suggestions = suggestions(p.Settings, name == "source.html" || name == "setup_sources.html", p.SetupMode)

	if name == "settings_digest.html" {
		if p.Error == "" {
			p.ThresholdInput = strconv.Itoa(p.Settings.Interests.Threshold)
		}
		counts, err := s.reading.DigestPreview(r.Context(), p.Interests)
		if err != nil {
			return err
		}
		p.Counts = counts
	}
	return nil
}

// Quick edits use exactly the same validation, identity check, and
// persistence as full forms. Undo is another guarded change.
func (s *Server) handleQuickEdit(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || s.configuration == nil || !cfg.Configured {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	var version, redirect string
	if strings.HasSuffix(r.URL.Path, "/priority") {
		cfg.Interests.Topics = slices.Clone(cfg.Interests.Topics)
		if id < 0 || id >= int64(len(cfg.Interests.Topics)) {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
		topic := &cfg.Interests.Topics[id]
		if !unchanged(w, r, *topic) {
			return
		}
		priority, err := strconv.Atoi(r.PostForm.Get("priority"))
		if err != nil || priority < 1 || priority > 2147483647 {
			http.Error(w, "Invalid priority.", 400)
			return
		}
		topic.Priority = priority
		version = itemVersion(*topic)
		redirect = fmt.Sprintf("/settings/interests#interest-%d", id)
	} else {
		cfg.Sources = slices.Clone(cfg.Sources)
		for i := range cfg.Sources {
			src := &cfg.Sources[i]
			if src.ID != id {
				continue
			}
			if !unchanged(w, r, *src) {
				return
			}
			src.Enabled = r.PostForm.Get("enabled") == "on"
			version = itemVersion(*src)
			redirect = fmt.Sprintf("/settings/sources#source-%d", id)
		}
		if version == "" {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
	}
	if err := s.configuration.SaveConfiguration(r.Context(), cfg.Interests, cfg.Sources); err != nil {
		s.fail(w, r, err)
		return
	}
	if r.Header.Get(asyncHeader) != "" {
		w.Header().Set("X-Ziba-Version", version)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func appearance(r *http.Request) (string, string) {
	choice := func(name string, options ...string) string {
		c, err := r.Cookie(name)
		if err == nil && slices.Contains(options, c.Value) {
			return c.Value
		}
		return options[0]
	}
	return choice("style", "Ziba", "Studio", "Classic", "Pixel M0"), choice("theme", "System", "Light", "Dark")
}
func (s *Server) handleAppearance(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	for name, options := range map[string][]string{"style": {"Ziba", "Studio", "Classic", "Pixel M0"}, "theme": {"System", "Light", "Dark"}} {
		if value := r.PostForm.Get(name); slices.Contains(options, value) {
			http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: 31536000, SameSite: http.SameSiteLaxMode})
		}
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

// Link validation errors to the field that needs attention in both the
// server-rendered and enhanced forms. A failed write is a form-wide error.
func (p settingsPage) errorField() string {
	if strings.HasPrefix(p.Error, "Could not") || strings.HasPrefix(p.Error, "could not") {
		return ""
	}
	switch p.SettingsSection {
	case "digest":
		return "threshold"
	case "schedule":
		if _, err := time.Parse("15:04", p.ScheduleAt); err != nil {
			return "collect-at"
		}
		return "collect-every-amount"
	case "interests":
		if p.InterestForm.Priority < 1 || p.InterestForm.Priority > 2147483647 {
			return "priority"
		}
		return "topic"
	case "linkwarden":
		switch {
		case strings.Contains(p.Error, "token"):
			return "lw-token"
		case strings.Contains(p.Error, "password"):
			return "lw-password"
		case strings.Contains(p.Error, "authentication"):
			return "linkwarden-auth"
		}
		return "linkwarden-url"
	case "sources":
		switch {
		case strings.TrimSpace(p.Source.Name) == "":
			return "source-name"
		case p.Source.Type != "rss" && p.Source.Type != "newsletter":
			return "source-type"
		case strings.HasPrefix(p.Error, "collect from:"):
			return "collect-from"
		case strings.HasPrefix(p.Error, "newsletter username"):
			return "mail-user"
		case strings.HasPrefix(p.Error, "newsletter days"):
			return "mail-days"
		case strings.HasPrefix(p.Error, "maximum messages"):
			return "mail-limit"
		}
		return "source-address"
	}
	return ""
}
