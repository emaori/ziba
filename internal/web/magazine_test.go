package web

import (
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
)

func postSetting(h http.Handler, path string, fields url.Values) *httptest.ResponseRecorder {
	fields.Set("csrf_token", "test-csrf")
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fields.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(asyncHeader, "1")
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	return out
}

func TestQuickEditsGuardIdentityAndUndo(t *testing.T) {
	db := requestConfigurationFixture()
	db.configuration.Interests.Threshold = 0
	db.configuration.Interests.Topics[0].ID = 12
	h := configurationHandler(t, db)
	topic := db.configuration.Interests.Topics[0]
	priority := "/settings/interest/0/priority"
	fields := url.Values{"version": {itemVersion(topic)}, "priority": {"8"}}
	res := postSetting(h, priority, fields)
	if res.Code != 204 || db.configuration.Interests.Topics[0].Priority != 8 || db.configuration.Interests.Threshold != 0 {
		t.Fatalf("priority change failed %d", res.Code)
	}
	if stale := postSetting(h, priority, fields); stale.Code != 409 {
		t.Fatalf("stale edit %d", stale.Code)
	}
	fields.Set("version", res.Header().Get("X-Ziba-Version"))
	fields.Set("priority", "1")
	if res = postSetting(h, priority, fields); res.Code != 204 || db.configuration.Interests.Topics[0].Priority != 1 {
		t.Fatalf("undo %d", res.Code)
	}
	db.configuration.Interests.Topics[0].ID++ // Recreated at the same position with the same label.
	fields.Set("version", itemVersion(topic))
	if res = postSetting(h, priority, fields); res.Code != 409 {
		t.Fatalf("recreated identity edit %d", res.Code)
	}
	toggle := "/settings/source/1/enabled"
	src := db.configuration.Sources[0]
	state := url.Values{"version": {itemVersion(src)}}
	if res = postSetting(h, toggle, state); res.Code != 204 || db.configuration.Sources[0].Enabled {
		t.Fatalf("disable %d", res.Code)
	}
	state.Set("version", res.Header().Get("X-Ziba-Version"))
	state.Set("enabled", "on")
	if res = postSetting(h, toggle, state); res.Code != 204 || !db.configuration.Sources[0].Enabled || db.configuration.Sources[0].Newsletter.Password != src.Newsletter.Password {
		t.Fatalf("enable %d", res.Code)
	}
}

func TestSetupPresetProtectionAndZeroDraft(t *testing.T) {
	db := requestConfigurationFixture()
	db.configuration.Configured = false
	db.configuration.Interests.Topics = nil
	h := configurationHandler(t, db)
	for range 2 {
		res := postSetting(h, "/setup/interests/preset/ai", url.Values{})
		if res.Code != 303 || len(db.configuration.Interests.Topics) != 1 {
			t.Fatal("duplicate preset added")
		}
	}
	old := db.configuration.Interests.Topics[0]
	db.configuration.Interests.Topics[0].Note = "Customized"
	res := postSetting(h, "/setup/interest/0/remove", url.Values{"version": {itemVersion(old)}})
	if res.Code != 409 || len(db.configuration.Interests.Topics) != 1 {
		t.Fatal("stale preset removed customized interest")
	}
	row := suggestions(db.configuration, false, true)[0]
	if !row.Edited || !row.Selected || row.Name != "AI" {
		t.Fatalf("unprotected customization %+v", row)
	}
	res = postSetting(h, row.Action, url.Values{"version": {row.Version}})
	if res.Code != 303 || len(db.configuration.Interests.Topics) != 0 || db.configuration.Configured {
		t.Fatal("setup failed to return to zero")
	}
	for _, path := range []string{"/setup/sources", "/setup/schedule"} {
		res = postSetting(h, path, url.Values{"collect_now": {"on"}})
		if res.Code != 303 || res.Header().Get("Location") != "/setup/interests" || db.collectNow {
			t.Fatalf("%s accepted empty draft", path)
		}
	}
}

func TestPausedScheduleAndSafeSourceFailure(t *testing.T) {
	db := requestConfigurationFixture()
	h := configurationHandler(t, db)
	fields := url.Values{"schedule_switch": {"1"}, "collect_every_amount": {"90"}, "collect_every_unit": {"minutes"}, "collect_at": {"07:30"}}
	res := postSetting(h, "/settings/schedule", fields)
	got := db.configuration.Schedule
	if res.Code != 303 || got.Every != 0 || preferredInterval(got) != 90*time.Minute || got.At.String() != "07:30" {
		t.Fatalf("paused schedule %+v, status %d", got, res.Code)
	}
	fields.Set("automatic", "on")
	if res = postSetting(h, "/settings/schedule", fields); res.Code != 303 || db.configuration.Schedule.Every != 90*time.Minute {
		t.Fatal("interval not recovered")
	}
	res = postSetting(h, "/settings/source/new", url.Values{"type": {"rss"}, "name": {"Unknown"}, "url": {"https://reader:password123@example.invalid"}})
	if res.Code != 200 || strings.Contains(res.Body.String(), "password123") || !strings.Contains(res.Body.String(), "without credentials") || db.configurationWrites != 0 {
		t.Fatal("unsafe address not rejected safely")
	}
}

func TestReaderSafetyAndErrorAppearance(t *testing.T) {
	db := requestConfigurationFixture()
	a := sampleArticle()
	a.URL = "imap://example.invalid/essay"
	a.FullText = "Only stored newsletter prose"
	bad := a
	bad.ID++
	bad.ContentQuality = domain.ContentMismatched
	bad.FullText = "NEVER DISCLOSE"
	db.articles = []domain.Article{a, bad}
	h := configurationHandler(t, db)
	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{{"/archive", 200, "Only stored newsletter prose"}, {"/interest/Missing", 404, "404 page not found"}, {"/", 500, "500 · Internal server error"}} {
		if tc.status == 500 {
			db.configurationErr = errors.New("NEVER DISCLOSE")
		}
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept", "text/html")
		req.AddCookie(&http.Cookie{Name: "style", Value: "Pixel M0"})
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		body := out.Body.String()
		if out.Code != tc.status || !strings.Contains(body, tc.want) || !strings.Contains(body, `data-style="Pixel M0"`) || strings.Contains(body, "imap://") || strings.Contains(body, "NEVER DISCLOSE") {
			t.Fatalf("unsafe or incomplete %s response: %d", tc.path, out.Code)
		}
	}
}

func TestMailboxRevisionRejectsStaleWrites(t *testing.T) {
	for _, path := range []string{"/setup/source/1/remove", "/setup/source/1", "/settings/source/1", "/settings/source/1/enabled"} {
		for _, field := range []string{"username", "password"} {
			t.Run(strings.TrimPrefix(path, "/")+"/"+field, func(t *testing.T) {
				db := requestConfigurationFixture()
				db.configuration.Configured = strings.HasPrefix(path, "/settings")
				h := configurationHandler(t, db)
				source := db.configuration.Sources[0]
				previous := itemVersion(source)
				if field == "password" {
					source.Newsletter.Password = "new-mail-password"
				} else {
					source.Newsletter.Username = "new-mail-user"
				}
				current := itemVersion(&source)
				res := postSetting(h, path, url.Values{"version": {previous}})
				if res.Code != http.StatusConflict || len(db.configuration.Sources) != 1 || current != itemVersion(db.configuration.Sources[0]) || current == previous {
					t.Fatalf("stale write returned %d, rows=%d, revision changed=%t", res.Code, len(db.configuration.Sources), current != previous)
				}
				for _, location := range []string{"/settings/source/1", "/setup/source/1/remove"} {
					if strings.HasPrefix(location, "/settings") != db.configuration.Configured {
						continue
					}
					_, body := get(t, h, location)
					if strings.Contains(body, source.Newsletter.Username) || strings.Contains(body, source.Newsletter.Password) || !strings.Contains(body, current) {
						t.Fatal("expected only an opaque revision in the form")
					}
				}
			})
		}
	}
}

func TestStableArticleReturn(t *testing.T) {
	db := requestConfigurationFixture()
	db.configuration.Linkwarden.Enabled = true
	server, err := newServer(db, db.configuration.Interests, testCSRFToken)
	if err != nil {
		t.Fatal(err)
	}
	server.linkwarden = &fakeLinkwardenClient{collections: []linkwarden.Collection{{ID: 1, Name: "Synthetic"}}}
	handler := server.Handler()
	for _, list := range []string{"/archive?offset=50", "/day?date=2026-12-20&interest=Computer+Science"} {
		target := list + "#article-42"
		_, body := get(t, handler, list)
		for _, want := range []string{`id="article-42" data-article="42" tabindex="-1"`, `name="return_to" value="` + target + `"`, "/report?return_to=" + url.QueryEscape(target), "/linkwarden?return_to=" + url.QueryEscape(target)} {
			if !strings.Contains(html.UnescapeString(body), want) {
				t.Errorf("%s missing %s", list, want)
			}
		}
		for _, action := range []string{"archive", "unarchive", "report", "linkwarden"} {
			path := "/article/42/" + action
			if action == "report" || action == "linkwarden" {
				code, body := get(t, handler, path+"?return_to="+url.QueryEscape(target))
				if code != http.StatusOK || !strings.Contains(html.UnescapeString(body), `href="`+target+`"`) {
					t.Errorf("%s cancel missing %s", action, target)
				}
			}
			form := url.Values{"csrf_token": {testCSRFToken}, "return_to": {target}, "name": {"Synthetic"}, "collection": {"1"}, "problem_type": {"summary"}}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != http.StatusSeeOther || out.Header().Get("Location") != target {
				t.Errorf("%s returned %d %q, want %s", path, out.Code, out.Header().Get("Location"), target)
			}
			if action == "report" || action == "linkwarden" {
				cookies := out.Result().Cookies()
				if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].MaxAge != 60 {
					t.Fatal("missing short-lived confirmation")
				}
				fetch := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
					req := httptest.NewRequest(http.MethodGet, path, nil)
					req.AddCookie(cookie)
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					return rec
				}
				altered := *cookies[0]
				altered.Value += "0"
				if strings.Contains(fetch(list+"&offset=1", cookies[0]).Body.String(), "article-notice") || strings.Contains(fetch(list, &altered).Body.String(), "article-notice") {
					t.Fatal("wrong location or altered notice produced a confirmation")
				}
				rec := fetch(list, cookies[0])
				want := map[string]string{"report": "Report submitted.", "linkwarden": "Saved to Linkwarden."}[action]
				deleted := rec.Result().Cookies()
				if !strings.Contains(rec.Body.String(), `role="status" aria-live="polite">`+want) || len(deleted) != 1 || deleted[0].MaxAge >= 0 {
					t.Fatalf("missing one-use status for %s", action)
				}
			}
		}
	}
	for _, raw := range []string{"https://example.invalid", "//example.invalid", "/%2fexample.invalid", "/%5cexample.invalid", "javascript:void(0)", `/archive\example.invalid`} {
		if got := articleReturnTo(raw, "/", 42); got != "/" {
			t.Errorf("unsafe return %q accepted as %q", raw, got)
		}
	}
	for _, raw := range []string{"/day#article-41", "/day#other", "/interest/AI#article-42"} {
		if got := articleReturnTo(raw, "/", 42); strings.Contains(got, "#") {
			t.Errorf("unrelated fragment accepted: %s", got)
		}
	}
}

func checkDayPickerCalendarDates(t *testing.T) {
	t.Helper()
	h := newTestServer(t, &fakeStore{articles: []domain.Article{sampleArticle()}})
	for _, tc := range []struct{ day, limit, label string }{{"2026-12-20", "max", "20 Dec 2026"}, {"2026-01-01", "min", "1 Jan 2026"}} {
		_, body := get(t, h, "/day?date="+tc.day+"&interest=Robotics")
		for _, want := range []string{tc.limit + `="` + tc.day + `"`, `value="` + tc.day + `"`, "1 article · Published " + tc.label} {
			if !strings.Contains(body, want) {
				t.Errorf("date %s missing %q", tc.day, want)
			}
		}
	}
}

func TestSetupMailboxConversionValidation(t *testing.T) {
	db := requestConfigurationFixture()
	db.configuration.Configured = false
	original := domain.Source{ID: 2, Name: "Feed", URL: "https://example.invalid/feed", Enabled: true, Type: domain.SourceTypeRSS, Roundup: true, BrowserFetch: true}
	db.configuration.Sources = append(db.configuration.Sources, original)
	h := configurationHandler(t, db)
	fields := url.Values{"version": {itemVersion(original)}, "name": {original.Name}, "type": {"newsletter"}, "url": {"imaps://mail.example.invalid"}, "browser_fetch": {"on"}, "roundup": {"on"}}
	for _, want := range []string{"newsletter username and password are required", "this source address already exists"} {
		res := postSetting(h, "/setup/source/2", fields)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) || db.configuration.Sources[1] != original {
			t.Fatalf("invalid conversion returned %d, want preserved draft and %q", res.Code, want)
		}
		fields.Set("username", "synthetic")
		fields.Set("password", "synthetic")
	}
	fields.Set("url", "imaps://second.example.invalid")
	res := postSetting(h, "/setup/source/2", fields)
	updated := db.configuration.Sources[1]
	if res.Code != http.StatusSeeOther || len(db.configuration.Sources) != 2 || updated.ID != original.ID || updated.Type != domain.SourceTypeNewsletter || updated.Newsletter == nil || updated.BrowserFetch || updated.Roundup {
		t.Errorf("valid conversion failed, status=%d", res.Code)
	}
}

func TestUnconfirmedArticleActionsHaveNoSuccessNotice(t *testing.T) {
	db := requestConfigurationFixture()
	db.configuration.Linkwarden.Enabled = true
	server, err := newServer(db, db.configuration.Interests, "test-csrf")
	if err != nil {
		t.Fatal(err)
	}
	server.linkwarden = &fakeLinkwardenClient{collections: []linkwarden.Collection{{ID: 1, Name: "Synthetic"}}, createErr: errors.New("uncertain write")}
	for _, action := range []string{"report", "linkwarden"} {
		out := postSetting(server.Handler(), "/article/42/"+action, url.Values{"return_to": {"/archive?offset=50#article-42"}, "collection": {"1"}, "name": {"Article"}})
		if len(out.Result().Cookies()) != 0 || out.Header().Get("Location") != "" || strings.Contains(out.Body.String(), "article-notice") {
			t.Fatalf("false confirmation for %s", action)
		}
		want := map[string]string{"report": "Choose a problem type.", "linkwarden": "could not confirm the save to Linkwarden"}[action]
		if !strings.Contains(out.Body.String(), want) {
			t.Fatalf("missing failure guidance for %s (%d)", action, out.Code)
		}
	}
}

func TestSettingsNoticeRequiresMatchingSave(t *testing.T) {
	h := configurationHandler(t, requestConfigurationFixture())
	const endpoint = "/settings/interests/threshold"
	const message = "Minimum score saved for the next digest."
	if failed := postSetting(h, endpoint, url.Values{"threshold": {"123"}}); failed.Code == http.StatusSeeOther || len(failed.Result().Cookies()) != 0 {
		t.Fatal("invalid score issued a successful redirect or receipt")
	}
	saved := postSetting(h, endpoint, url.Values{"threshold": {"0"}})
	cookies := saved.Result().Cookies()
	if saved.Code != http.StatusSeeOther || len(cookies) != 1 || cookies[0].Name != "settings_success" || !cookies[0].HttpOnly || cookies[0].MaxAge != 60 {
		t.Fatal("successful write must set a short-lived HttpOnly receipt")
	}
	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	forged := *cookies[0]
	forged.Value += "0"
	for _, rec := range []*httptest.ResponseRecorder{
		get("/settings/digest?saved=threshold", nil), get("/settings/digest", &forged), get("/settings/schedule", cookies[0]),
	} {
		if strings.Contains(rec.Body.String(), message) {
			t.Fatal("an unrelated request showed a success notice")
		}
	}
	rec := get("/settings/digest", cookies[0])
	if strings.Count(rec.Body.String(), message) != 1 || len(rec.Result().Cookies()) != 1 || rec.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("successful redirect did not consume the receipt and show one notice")
	}
}

func TestRejectedPreferenceDiscard(t *testing.T) {
	db := requestConfigurationFixture()
	h := configurationHandler(t, db)
	const linkwardenPath = "/settings/linkwarden"
	for _, tc := range []struct {
		action string
		path   string
		form   url.Values
	}{
		{"/settings/interests/threshold", "/settings/digest", url.Values{"threshold": {"123"}}},
		{"/settings/schedule", "/settings/schedule", url.Values{"automatic": {"on"}, "collect_every_amount": {"0"}, "collect_every_unit": {"hours"}}},
		{linkwardenPath, "/settings/integrations", url.Values{"return_section": {"integrations"}, "url": {"https://example.invalid/?private=1"}, "password": {"discard-private"}}},
		{linkwardenPath, linkwardenPath, url.Values{"url": {"https://example.invalid/?private=1"}, "token": {"discard-private"}}},
	} {
		t.Run(strings.TrimPrefix(tc.path, "/settings/"), func(t *testing.T) {
			response := postSetting(h, tc.action, tc.form)
			html := response.Body.String()
			if !strings.Contains(html, `id="form-error"`) || strings.Count(html, "Discard changes") != 1 ||
				!strings.Contains(html, `data-discard href="`+tc.path+`">Discard changes</a>`) ||
				strings.Contains(html, `type="reset"`) || strings.Contains(html, "discard-private") {
				t.Fatal("rejected form must link directly to the saved section without sending the attempted fields")
			}
			page := httptest.NewRecorder()
			h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, tc.path, nil))
			body := page.Body.String()
			if page.Code != http.StatusOK || strings.Contains(body, `id="form-error"`) ||
				!strings.Contains(body, `type="reset">Discard changes`) || strings.Contains(body, "data-discard") {
				t.Fatal("fresh GET must restore the ordinary reset button")
			}
		})
	}
	if db.configurationWrites != 0 || db.linkwardenWrites != 0 {
		t.Fatal("discard must not persist any submitted values")
	}
}
