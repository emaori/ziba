package web

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
	"github.com/emaori/ziba/internal/store"
)

func (s *Server) configStore() (configurationStore, bool) {
	return s.configuration, s.configuration != nil
}

type requestConfigurationKey struct{}

func (s *Server) currentConfiguration(r *http.Request) (store.Configuration, error) {
	if cfg, ok := r.Context().Value(requestConfigurationKey{}).(store.Configuration); ok {
		return cfg, nil
	}
	if cs, ok := s.configStore(); ok {
		return cs.Configuration(r.Context())
	}
	return store.Configuration{Configured: true, Interests: config.Interests{Threshold: int(s.threshold), Topics: interestsFromNames(s.interests)}}, nil
}
func interestsFromNames(names []string) []config.Interest {
	out := make([]config.Interest, len(names))
	for i, n := range names {
		out[i] = config.Interest{Topic: n, Priority: 1}
	}
	return out
}

func (s *Server) setupGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodPost && (strings.HasPrefix(r.URL.Path, "/setup/") || strings.HasPrefix(r.URL.Path, "/settings/")) {
			s.settingsWrite.Lock()
			defer s.settingsWrite.Unlock()
		}
		cfg, err := s.currentConfiguration(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		// Read handlers share this request's configuration without loading it
		// again for navigation and rendering. Writes keep their existing fresh
		// reads; no snapshot survives into a later request.
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			r = r.WithContext(context.WithValue(r.Context(), requestConfigurationKey{}, cfg))
		}
		setup := strings.HasPrefix(r.URL.Path, "/setup")
		if !cfg.Configured && !setup && r.URL.Path != "/appearance" {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		if cfg.Configured && setup {
			http.Redirect(w, r, "/settings/interests", http.StatusSeeOther)
			return
		}
		if setup && len(cfg.Interests.Topics) == 0 && strings.HasPrefix(r.URL.Path, "/setup/source") {
			http.Redirect(w, r, "/setup/interests", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.currentConfiguration(r)
	s.render(w, r, "setup.html", &settingsPage{layoutData: layoutData{Title: "How Ziba works", SetupMode: true}, Settings: cfg})
}

func (s *Server) handleSetupInterests(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "setup_interests.html", &settingsPage{layoutData: layoutData{Title: "Welcome", SetupMode: true}, SettingsSection: "interests", Settings: cfg, InterestPresets: interestPresets})
}
func (s *Server) handleSetupSources(w http.ResponseWriter, r *http.Request) {
	_, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(cfg.Interests.Topics) == 0 {
		http.Redirect(w, r, "/setup/interests", http.StatusSeeOther)
		return
	}
	if r.Method == http.MethodPost {
		if !s.validCSRF(r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if len(cfg.Sources) == 0 {
			s.render(w, r, "setup_sources.html", &settingsPage{layoutData: layoutData{Title: "Sources", SetupMode: true}, SettingsSection: "sources", Settings: cfg, SourcePresets: sourcePresets, Error: "add at least one source"})
			return
		}
		http.Redirect(w, r, "/setup/schedule", http.StatusSeeOther)
		return
	}
	s.render(w, r, "setup_sources.html", &settingsPage{layoutData: layoutData{Title: "Sources", SetupMode: true}, SettingsSection: "sources", Settings: cfg, SourcePresets: sourcePresets})
}

func (s *Server) handleSetupSchedule(w http.ResponseWriter, r *http.Request) {
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(cfg.Interests.Topics) == 0 {
		http.Redirect(w, r, "/setup/interests", http.StatusSeeOther)
		return
	}
	if len(cfg.Sources) == 0 {
		http.Redirect(w, r, "/setup/sources", http.StatusSeeOther)
		return
	}
	amount, unit := scheduleParts(preferredInterval(cfg.Schedule))
	data := &settingsPage{layoutData: layoutData{Title: "Schedule", SetupMode: true}, SettingsSection: "schedule", Settings: cfg, CollectNow: true, Automatic: cfg.Schedule.Every > 0, ScheduleAmount: amount, ScheduleUnit: unit, ScheduleAt: cfg.Schedule.At.String()}
	if c, err := r.Cookie("setup_first"); err == nil {
		data.CollectNow = c.Value == "yes"
	}
	if r.Method == http.MethodPost {
		if !s.validCSRF(r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		data.CollectNow = r.Form.Get("collect_now") == "on"
		data.Automatic = r.Form.Get("automatic") == "on"
		data.ScheduleAt, data.ScheduleUnit = r.Form.Get("collect_at"), r.Form.Get("collect_every_unit")
		data.ScheduleAmount, _ = strconv.Atoi(r.Form.Get("collect_every_amount"))
		schedule, saveErr := parseScheduleForm(r)
		if saveErr == nil {
			if saveErr = cs.SaveSchedule(r.Context(), schedule); saveErr != nil {
				saveErr = fmt.Errorf("Could not save your schedule. Please try again.")
			}
		}
		if saveErr == nil && r.PostForm.Get("back") == "sources" {
			value := "no"
			if data.CollectNow {
				value = "yes"
			}
			http.SetCookie(w, &http.Cookie{Name: "setup_first", Value: value, Path: "/setup", HttpOnly: true, SameSite: http.SameSiteLaxMode})
			http.Redirect(w, r, "/setup/sources", http.StatusSeeOther)
			return
		}
		if saveErr == nil {
			if saveErr = cs.FinishSetup(r.Context(), cfg.Interests, cfg.Sources, r.Form.Get("collect_now") == "on"); saveErr != nil {
				saveErr = fmt.Errorf("Could not finish setup. Check your interests and sources, then try again.")
			}
		}
		if saveErr == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		data.Error = saveErr.Error()
	}
	s.render(w, r, "setup_schedule.html", data)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {

	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	section := strings.TrimPrefix(r.URL.Path, "/settings/")
	if section == "/settings" {
		section = "interests"
	}
	if section == "integrations" {
		section = "linkwarden"
	}
	tmpl := "settings_interests.html"
	if section == "digest" || section == "appearance" {
		tmpl = "settings_" + section + ".html"
	}
	if section == "sources" {
		tmpl = "settings_sources.html"
	} else if section == "schedule" {
		tmpl = "settings_schedule.html"
	} else if section == "linkwarden" {
		tmpl = "settings_linkwarden.html"
	}
	amount, unit := scheduleParts(preferredInterval(cfg.Schedule))
	form := cfg.Linkwarden
	form.Password, form.Token = "", ""
	s.render(w, r, tmpl, &settingsPage{layoutData: layoutData{Title: "Settings"}, Settings: cfg, SettingsSection: section, Root: r.URL.Path == "/settings", Automatic: cfg.Schedule.Every > 0, LinkwardenForm: form, InterestPresets: interestPresets, SourcePresets: sourcePresets, ScheduleAmount: amount, ScheduleUnit: unit, ScheduleAt: cfg.Schedule.At.String()})
}

func (s *Server) handleSettingsLinkwarden(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	stored, err := cs.Configuration(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	in := linkwarden.Configuration{
		Enabled: r.Form.Get("enabled") == "on", URL: r.Form.Get("url"),
		Auth: linkwarden.AuthMethod(r.Form.Get("auth")), Username: r.Form.Get("username"),
		Password: r.Form.Get("password"), Token: r.Form.Get("token"),
	}
	if in.Password == "" {
		in.Password = stored.Linkwarden.Password
	}
	if in.Token == "" {
		in.Token = stored.Linkwarden.Token
	}
	err = in.Validate()
	if address, parseErr := url.Parse(strings.TrimSpace(in.URL)); parseErr != nil || address.User != nil || address.RawQuery != "" || address.Fragment != "" {
		in.URL = ""
		err = fmt.Errorf("Linkwarden address cannot contain credentials, a query, or a fragment")
	}
	if err == nil && in.Enabled {
		s.linkwarden.Configure(in)
		err = s.linkwarden.Test(r.Context())
		if err != nil {
			err = fmt.Errorf("could not verify the Linkwarden connection; check the address and credentials")
		}
	}
	if err == nil {
		err = cs.SaveLinkwarden(r.Context(), in)
		if err != nil {
			err = fmt.Errorf("could not save Linkwarden settings; try again")
		}
	}
	if err != nil {
		in.Password, in.Token = "", ""
		s.render(w, r, "settings_linkwarden.html", &settingsPage{layoutData: layoutData{Title: "Settings"}, Settings: stored, SettingsSection: "linkwarden", LinkwardenForm: in, Error: err.Error()})
		return
	}
	action := "disconnect"
	if in.Enabled {
		action = "connect"
	}
	target := "/settings/linkwarden"
	if r.Form.Get("return_section") == "integrations" {
		target = "/settings/integrations"
	}
	savedRedirect(w, r, target, "settings_success", action)
}

func (s *Server) handleSettingsSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := cs.Configuration(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	schedule, err := parseScheduleForm(r)
	if err == nil {
		if err = cs.SaveSchedule(r.Context(), schedule); err != nil {
			err = fmt.Errorf("Could not save your schedule. Please try again.")
		}
	}
	if err != nil {
		amount, _ := strconv.Atoi(r.Form.Get("collect_every_amount"))
		s.render(w, r, "settings_schedule.html", &settingsPage{layoutData: layoutData{Title: "Settings"}, Settings: cfg, SettingsSection: "schedule", Automatic: r.Form.Get("automatic") == "on", ScheduleAmount: amount, ScheduleUnit: r.Form.Get("collect_every_unit"), ScheduleAt: r.Form.Get("collect_at"), Error: err.Error()})
		return
	}
	action := "schedule"
	if schedule.Every == 0 {
		action = "pause"
	}
	savedRedirect(w, r, "/settings/schedule", "settings_success", action)
}

func (s *Server) handleInterestForm(w http.ResponseWriter, r *http.Request) {
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	setup := strings.HasPrefix(r.URL.Path, "/setup/")
	id := -1
	if raw := r.PathValue("id"); raw != "" {
		id, err = strconv.Atoi(raw)
		if err != nil || id < 0 || id >= len(cfg.Interests.Topics) {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
	}
	interest := config.Interest{Priority: 1}
	if id >= 0 {
		interest = cfg.Interests.Topics[id]
	}
	data := &settingsPage{layoutData: layoutData{Title: "Interest", SetupMode: setup}, Settings: cfg, SettingsSection: "interests", Version: itemVersion(interest), InterestForm: interest, InterestIndex: id, EditingInterest: id >= 0, CancelURL: modeURL(setup, "/setup/interests", "/settings/interests")}
	if r.Method == http.MethodPost {
		if !s.validCSRF(r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if id >= 0 && !unchanged(w, r, interest) {
			return
		}
		interest, err = parseInterest(r)
		if id >= 0 {
			interest.ID = cfg.Interests.Topics[id].ID
		}
		for i, other := range cfg.Interests.Topics {
			if i != id && strings.EqualFold(other.Topic, interest.Topic) {
				err = fmt.Errorf("this interest already exists")
			}
		}
		data.InterestForm = interest
		candidate := append([]config.Interest(nil), cfg.Interests.Topics...)
		if id >= 0 {
			candidate[id] = interest
		} else {
			candidate = append(candidate, interest)
		}
		updated := cfg.Interests
		updated.Topics = candidate
		if err == nil {
			err = config.ValidateInterests(updated)
		}
		if err == nil {
			if setup {
				err = cs.SaveSetupInterests(r.Context(), updated)
			} else {
				err = cs.SaveConfiguration(r.Context(), updated, cfg.Sources)
			}
			if err != nil {
				err = fmt.Errorf("Could not save your interest. Please try again.")
			}
		}
		if err == nil {
			target := data.CancelURL
			if r.PostForm.Has("return_item") {
				target += fmt.Sprintf("#interest-%d", max(id, 0))
				if id < 0 {
					target = fmt.Sprintf("%s#interest-%d", data.CancelURL, len(updated.Topics)-1)
				}
			}
			savedEntry(w, r, target, id < 0)
			return
		}
		data.Error = err.Error()
	}
	if id >= 0 {
		data.CancelURL += fmt.Sprintf("#interest-%d", id)
	}
	s.render(w, r, "interest_form.html", data)
}

// A native setup submission returns to the same suggestion button, even
// when the list now has no entries. Dedicated editors return to their row.
func suggestionTarget(r *http.Request, target string) string {
	if id := r.PostForm.Get("return_suggestion"); id != "" && strings.HasPrefix(target, "/setup/") {
		return target + "#suggestion-" + url.PathEscape(id)
	}
	return target
}

func (s *Server) handleInterestPreset(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := cs.Configuration(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var found *config.Interest
	for _, p := range interestPresets {
		if p.ID == r.PathValue("id") {
			v := p.Value
			found = &v
		}
	}
	if found == nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	for _, v := range cfg.Interests.Topics {
		if strings.EqualFold(v.Topic, found.Topic) {
			target := modeURL(strings.HasPrefix(r.URL.Path, "/setup/"), "/setup/interests", "/settings/interests")
			http.Redirect(w, r, suggestionTarget(r, target), http.StatusSeeOther)
			return
		}
	}
	cfg.Interests.Topics = append(cfg.Interests.Topics, *found)
	setup := strings.HasPrefix(r.URL.Path, "/setup/")
	if setup {
		err = cs.SaveSetupInterests(r.Context(), cfg.Interests)
	} else {
		err = cs.SaveConfiguration(r.Context(), cfg.Interests, cfg.Sources)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	target := modeURL(setup, "/setup/interests", "/settings/interests")
	if r.PostForm.Has("return_item") {
		target += fmt.Sprintf("#interest-%d", len(cfg.Interests.Topics)-1)
	}
	savedEntry(w, r, suggestionTarget(r, target), true)
}

func (s *Server) handleSetupInterestRemove(w http.ResponseWriter, r *http.Request) {
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	id, parseErr := strconv.Atoi(r.PathValue("id"))
	if err != nil || parseErr != nil || id < 0 || id >= len(cfg.Interests.Topics) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if r.Method != http.MethodPost {
		s.render(w, r, "remove_setup.html", &settingsPage{layoutData: layoutData{Title: "Remove interest", SetupMode: true}, Settings: cfg, SettingsSection: "interests", Version: itemVersion(cfg.Interests.Topics[id]), RemoveName: cfg.Interests.Topics[id].Topic, RemoveKind: "interest", RemoveAction: r.URL.Path, CancelURL: "/setup/interests"})
		return
	}
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	if !unchanged(w, r, cfg.Interests.Topics[id]) {
		return
	}
	cfg.Interests.Topics = append(cfg.Interests.Topics[:id:id], cfg.Interests.Topics[id+1:]...)
	if err := cs.SaveSetupInterests(r.Context(), cfg.Interests); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, suggestionTarget(r, "/setup/interests"), http.StatusSeeOther)
}

func (s *Server) handleSetupSourceRemove(w http.ResponseWriter, r *http.Request) {
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var name string
	var selected domain.Source
	for _, source := range cfg.Sources {
		if source.ID == id {
			name = source.Name
			selected = source
		}
	}
	if name == "" {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if r.Method != http.MethodPost {
		s.render(w, r, "remove_setup.html", &settingsPage{layoutData: layoutData{Title: "Remove source", SetupMode: true}, Settings: cfg, SettingsSection: "sources", Version: itemVersion(selected), RemoveName: name, RemoveKind: "source", RemoveAction: r.URL.Path, CancelURL: "/setup/sources"})
		return
	}
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	if !unchanged(w, r, selected) {
		return
	}
	if err := cs.DeleteSetupSource(r.Context(), id); err != nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	http.Redirect(w, r, suggestionTarget(r, "/setup/sources"), http.StatusSeeOther)
}

func (s *Server) handleThreshold(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := cs.Configuration(r.Context())
	if err == nil {
		cfg.Interests.Threshold, err = strconv.Atoi(r.Form.Get("threshold"))
	}
	if err == nil {
		err = config.ValidateInterests(cfg.Interests)
	}
	if err == nil {
		err = cs.SaveConfiguration(r.Context(), cfg.Interests, cfg.Sources)
	}
	if err != nil {
		stored, _ := s.currentConfiguration(r)
		s.render(w, r, "settings_digest.html", &settingsPage{layoutData: layoutData{Title: "Digest"}, Settings: stored, SettingsSection: "digest", ThresholdInput: r.Form.Get("threshold"), Error: "Enter a minimum score from 0 to 100. If the problem persists, try again."})
		return
	}
	savedRedirect(w, r, "/settings/digest", "settings_success", "threshold")
}

func (s *Server) handleSource(w http.ResponseWriter, r *http.Request) {
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := s.currentConfiguration(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	setup := strings.HasPrefix(r.URL.Path, "/setup/")
	var id int64
	if raw := r.PathValue("id"); raw != "" {
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			s.pageError(w, r, http.StatusNotFound, "404 page not found")
			return
		}
	}
	var existing *domain.Source
	input := store.SourceInput{ID: id, Type: "rss", Enabled: true, Days: 1}
	for i := range cfg.Sources {
		if cfg.Sources[i].ID == id {
			existing = &cfg.Sources[i]
			input = sourceInput(cfg.Sources[i])
			break
		}
	}
	if id != 0 && existing == nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cancel := modeURL(setup, "/setup/sources", "/settings/sources")
	data := &settingsPage{layoutData: layoutData{Title: "Source", SetupMode: setup}, Settings: cfg, SettingsSection: "sources", Source: input, Version: itemVersion(existing), EditingSource: existing != nil, CancelURL: cancel}
	if r.Method == http.MethodPost {
		if !s.validCSRF(r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if existing != nil && !unchanged(w, r, existing) {
			return
		}
		input = parseSourceInput(r, id)
		data.Source = input
		data.Source.Username, data.Source.Password = "", ""
		if parsed, err := url.Parse(input.URL); err != nil || parsed.User != nil {
			data.Source.URL = ""
			data.Error = "Enter an address without credentials. Use the separate username and password fields."
			s.render(w, r, "source.html", data)
			return
		}
		src, saveErr := store.ValidateSourceInput(input, existing)
		for _, other := range cfg.Sources {
			if other.ID != id && other.Type == src.Type && other.URL == src.URL {
				saveErr = fmt.Errorf("this source address already exists")
			}
		}
		if saveErr == nil {
			if existing == nil {
				cfg.Sources = append(cfg.Sources, src)
			} else {
				for i := range cfg.Sources {
					if cfg.Sources[i].ID == id {
						cfg.Sources[i] = src
					}
				}
			}
			if setup {
				saveErr = cs.SaveSetupSources(r.Context(), cfg.Interests, cfg.Sources)
			} else {
				saveErr = cs.SaveConfiguration(r.Context(), cfg.Interests, cfg.Sources)
			}
			if saveErr != nil {
				saveErr = fmt.Errorf("Could not save your source. Please try again.")
			}
		}
		if saveErr == nil {
			if r.PostForm.Has("return_item") {
				cancel = sourceReturnURL(r, cs, src, cancel)
			}
			savedEntry(w, r, cancel, existing == nil)
			return
		}
		data.Error = saveErr.Error()
	}
	if existing != nil {
		data.CancelURL += fmt.Sprintf("#source-%d", existing.ID)
	}
	s.render(w, r, "source.html", data)
}

func (s *Server) handleSourcePreset(w http.ResponseWriter, r *http.Request) {
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	cs, ok := s.configStore()
	if !ok {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	cfg, err := cs.Configuration(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var input *store.SourceInput
	for _, p := range sourcePresets {
		if p.ID == r.PathValue("id") {
			v := p.Value
			input = &v
		}
	}
	if input == nil {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	setup := strings.HasPrefix(r.URL.Path, "/setup/")
	redirect := modeURL(setup, "/setup/sources", "/settings/sources")
	for _, v := range cfg.Sources {
		if v.URL == input.URL {
			http.Redirect(w, r, suggestionTarget(r, redirect), http.StatusSeeOther)
			return
		}
	}
	src, err := store.ValidateSourceInput(*input, nil)
	if err == nil {
		cfg.Sources = append(cfg.Sources, src)
		if setup {
			err = cs.SaveSetupSources(r.Context(), cfg.Interests, cfg.Sources)
		} else {
			err = cs.SaveConfiguration(r.Context(), cfg.Interests, cfg.Sources)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.PostForm.Has("return_item") {
		redirect = sourceReturnURL(r, cs, src, redirect)
	}
	savedEntry(w, r, suggestionTarget(r, redirect), true)
}

func sourceReturnURL(r *http.Request, cs configurationStore, src domain.Source, target string) string {
	fresh, err := cs.Configuration(r.Context())
	if err == nil {
		for _, saved := range fresh.Sources {
			if saved.Type == src.Type && saved.URL == src.URL {
				return fmt.Sprintf("%s#source-%d", target, saved.ID)
			}
		}
	}
	return target
}

func modeURL(setup bool, a, b string) string {
	if setup {
		return a
	}
	return b
}

func scheduleParts(every time.Duration) (int, string) {
	if every%time.Hour == 0 {
		return int(every / time.Hour), "hours"
	}
	return int(every / time.Minute), "minutes"
}

func parseScheduleForm(r *http.Request) (config.CollectionSchedule, error) {
	amount, err := strconv.Atoi(r.Form.Get("collect_every_amount"))
	if err != nil || amount < 0 {
		return config.CollectionSchedule{}, fmt.Errorf("run every must be zero or a positive whole number")
	}
	unit := r.Form.Get("collect_every_unit")
	if r.Form.Has("schedule_switch") && amount < 1 {
		return config.CollectionSchedule{}, fmt.Errorf("run every must be a positive whole number")
	}
	var suffix string
	switch unit {
	case "minutes":
		suffix = "m"
	case "hours":
		suffix = "h"
	default:
		return config.CollectionSchedule{}, fmt.Errorf("choose minutes or hours for run every")
	}
	if r.Form.Get("collect_at") == "" {
		return config.CollectionSchedule{}, fmt.Errorf("enter a daily start time")
	}
	schedule, err := config.ParseCollectionSchedule(strconv.Itoa(amount)+suffix, r.Form.Get("collect_at"))
	if r.Form.Has("schedule_switch") && r.Form.Get("automatic") != "on" {
		schedule.PausedEvery = schedule.Every
		schedule.Every = 0
	}
	return schedule, err
}
func parseInterest(r *http.Request) (config.Interest, error) {
	_ = r.ParseForm()
	p, err := strconv.Atoi(r.Form.Get("priority"))
	topic := config.Interest{Topic: strings.TrimSpace(r.Form.Get("topic")), Priority: p, Subtopics: splitComma(r.Form.Get("subtopics")), Note: strings.TrimSpace(r.Form.Get("note"))}
	if err != nil || p > 2147483647 {
		return topic, fmt.Errorf("priority must be a number from 1 to 2147483647")
	}
	return topic, nil
}
func parseSourceInput(r *http.Request, id int64) store.SourceInput {
	_ = r.ParseForm()
	number := func(key string) int {
		raw := r.Form.Get(key)
		if raw == "" {
			return 0
		}
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return -1
		}
		return int(n)
	}
	days, maxMessages := number("days"), number("max_messages")
	return store.SourceInput{ID: id, Name: r.Form.Get("name"), Type: r.Form.Get("type"), URL: r.Form.Get("url"), Enabled: r.Form.Get("enabled") == "on", Roundup: r.Form.Get("roundup") == "on", BrowserFetch: r.Form.Get("browser_fetch") == "on", CollectFrom: r.Form.Get("collect_from"), Folder: r.Form.Get("folder"), Username: r.Form.Get("username"), Password: r.Form.Get("password"), Days: days, MaxMessages: maxMessages}
}
func sourceInput(src domain.Source) store.SourceInput {
	in := store.SourceInput{ID: src.ID, Name: src.Name, Type: string(src.Type), URL: src.URL, Enabled: src.Enabled, Roundup: src.Roundup, BrowserFetch: src.BrowserFetch, CollectFrom: formatCollectFrom(src.CollectFrom)}
	if src.Newsletter != nil {
		in.Folder, in.Days, in.MaxMessages = src.Newsletter.Folder, src.Newsletter.LookBackDays, src.Newsletter.MaxMessages
		suffix := "/" + url.PathEscape(src.Newsletter.Folder)
		in.URL = strings.TrimSuffix(src.URL, suffix)
	}
	return in
}
func formatCollectFrom(v domain.CollectFrom) string {
	if v.All {
		return "all"
	}
	if !v.Date.IsZero() {
		return v.Date.Format("2006-01-02")
	}
	if v.Grace > 0 {
		return v.Grace.String()
	}
	return ""
}
func splitComma(raw string) []string {
	var out []string
	for _, v := range strings.Split(raw, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
func (s *Server) validCSRF(r *http.Request) bool {
	if err := parseRequestForm(r); err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(r.Form.Get("csrf_token")), []byte(s.csrfToken)) == 1
}
