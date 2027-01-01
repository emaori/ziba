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
	ID, Label, Action, Name, Version string
	Selected, Edited                 bool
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
			for _, src := range cfg.Sources {
				if src.URL != expected.URL || src.Type != expected.Type {
					continue
				}
				choice.Selected = true
				choice.Name = src.Name
				choice.Version = itemVersion(src)
				expected.ID = src.ID
				choice.Edited = sourceInput(src) != sourceInput(expected)
				choice.Action = fmt.Sprintf("/setup/source/%d/remove", src.ID)
				break
			}
			if setup || !choice.Selected {
				rows = append(rows, choice)
			}
		}
		return rows
	}
	for _, p := range interestPresets {
		choice := suggestion{ID: p.ID, Label: p.Label, Action: prefix + "/interests/preset/" + p.ID}
		for i, topic := range cfg.Interests.Topics {
			if !strings.EqualFold(topic.Topic, p.Value.Topic) {
				continue
			}
			choice.Selected = true
			choice.Name = topic.Topic
			choice.Version = itemVersion(topic)
			choice.Edited = topic.Topic != p.Value.Topic || topic.Note != p.Value.Note || topic.Priority != p.Value.Priority || !slices.Equal(topic.Subtopics, p.Value.Subtopics)
			choice.Action = fmt.Sprintf("/setup/interest/%d/remove", i)
			break
		}
		if setup || !choice.Selected {
			rows = append(rows, choice)
		}
	}
	return rows
}

func sourceDetail(src domain.Source) string {
	if src.Newsletter != nil {
		return "Newsletter · " + src.Newsletter.Folder
	}
	if u, err := url.Parse(src.URL); err == nil {
		return "RSS · " + u.Hostname()
	}
	return "RSS"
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

func schedulePreview(s config.CollectionSchedule, now time.Time) string {
	if s.Every == 0 {
		return "Automatic collection is off. Only manual runs will collect articles."
	}
	var labels []string
	for range 3 {
		next := s.At.NextEvery(now, s.Every)
		labels = append(labels, next.Format("Mon 15:04 MST"))
		now = next
	}
	return "Upcoming runs · " + strings.Join(labels, " · ")
}

func (s *Server) handleSchedulePreview(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	schedule, err := parseScheduleForm(r)
	if err != nil {
		http.Error(w, "Check the repeat interval and daily start.", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, schedulePreview(schedule, time.Now()))
}

func (s *Server) preparePreferences(r *http.Request, p *settingsPage, name string) error {
	if p.Error != "" {
		p.InvalidField = p.errorField()
	}
	p.Saved = r.URL.Query().Get("saved") == "1" && p.Error == ""
	p.ServerTime = time.Now().Format("Mon 2 Jan 15:04 MST")
	p.Preview = schedulePreview(p.Settings.Schedule, time.Now())
	for _, src := range p.Settings.Sources {
		if src.Enabled {
			p.Enabled++
		}
	}
	p.SetupList = name == "setup_interests.html" || name == "setup_sources.html"
	p.Suggestions = suggestions(p.Settings, name == "source.html" || name == "setup_sources.html", p.SetupMode)
	if name == "source.html" || name == "interest_form.html" {
		// Add pages only offer unconfigured presets. A selected preset
		// belongs on the setup list, where it can be safely toggled.
		p.Suggestions = slices.DeleteFunc(p.Suggestions, func(v suggestion) bool { return v.Selected })
	}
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
