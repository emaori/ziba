package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
	"github.com/emaori/ziba/internal/store"
)

type countingConfigurationStore struct {
	*configurableFakeStore
	loads               int
	configurationErr    error
	configurationWrites int
	linkwardenWrites    int
	stateErr            error
	saveLinkwardenErr   error
	stateReads          int
	interest            string
	threshold           domain.RelevanceScore
	onList              func()
	onConfiguration     func()
}

func (f *countingConfigurationStore) Configuration(ctx context.Context) (store.Configuration, error) {
	f.loads++
	if f.configurationErr != nil {
		return store.Configuration{}, f.configurationErr
	}
	cfg, err := f.configurableFakeStore.Configuration(ctx)
	if f.onConfiguration != nil {
		afterLoad := f.onConfiguration
		f.onConfiguration = nil
		afterLoad()
	}
	return cfg, err
}

func (f *countingConfigurationStore) SaveLinkwarden(ctx context.Context, cfg linkwarden.Configuration) error {
	f.linkwardenWrites++
	if f.saveLinkwardenErr != nil {
		return f.saveLinkwardenErr
	}
	return f.configurableFakeStore.SaveLinkwarden(ctx, cfg)
}

func (f *countingConfigurationStore) SaveConfiguration(ctx context.Context, interests config.Interests, sources []domain.Source) error {
	f.configurationWrites++
	return f.configurableFakeStore.SaveConfiguration(ctx, interests, sources)
}

func (f *countingConfigurationStore) ArticlesByInterest(ctx context.Context, interest string, threshold domain.RelevanceScore, limit, offset int) ([]domain.Article, error) {
	f.interest, f.threshold = interest, threshold
	if f.onList != nil {
		f.onList()
	}
	return f.fakeStore.ArticlesByInterest(ctx, interest, threshold, limit, offset)
}

func (f *countingConfigurationStore) CollectionState(ctx context.Context) (bool, uint64, error) {
	f.stateReads++
	if f.stateErr != nil {
		return false, 0, f.stateErr
	}
	return f.configurableFakeStore.CollectionState(ctx)
}

func requestConfigurationFixture() *countingConfigurationStore {
	return &countingConfigurationStore{configurableFakeStore: &configurableFakeStore{
		fakeStore: &fakeStore{article: sampleArticle(), articles: []domain.Article{sampleArticle()}},
		configuration: store.Configuration{
			Configured: true, Interests: config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "Computer Science", Priority: 1}}},
			Sources: []domain.Source{{ID: 1, Name: "Synthetic mailbox", Type: domain.SourceTypeNewsletter,
				URL: "imaps://mail.example.invalid/INBOX", Enabled: true,
				Newsletter: &domain.NewsletterOptions{Folder: "INBOX", Username: "stored-mail-user", Password: "stored-mail-password"}}},
			Linkwarden: linkwarden.Configuration{URL: "https://links.example.invalid", Auth: linkwarden.AuthCredentials,
				Username: "reader", Password: "stored-link-password", Token: "stored-link-token"},
		},
	}}
}

func configurationHandler(t *testing.T, db *countingConfigurationStore) http.Handler {
	t.Helper()
	s, err := newServer(db, testInterests(), "test-csrf")
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func TestReadRequestsLoadConfigurationOnce(t *testing.T) {
	for _, path := range []string{"/interest/Computer%20Science", "/", "/day", "/archive", "/article/1", "/stats", "/settings/interests", "/settings/sources", "/settings/schedule", "/settings/linkwarden", "/settings/interest/0", "/settings/source/1", "/status"} {
		t.Run(path, func(t *testing.T) {
			db := requestConfigurationFixture()
			handler := configurationHandler(t, db)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK || db.loads != 1 {
				t.Fatalf("response = %d, configuration loads = %d; want 200 and 1", rec.Code, db.loads)
			}
			assertNoStoredSecrets(t, rec.Body.String())
		})
	}
	for _, path := range []string{"/static/style.css", "/static/app.js"} {
		t.Run(path, func(t *testing.T) {
			db := requestConfigurationFixture()
			db.configurationErr = errors.New("synthetic unavailable configuration")
			rec := httptest.NewRecorder()
			configurationHandler(t, db).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK || db.loads != 0 || db.stateReads != 0 {
				t.Fatalf("response = %d, configuration/state reads = %d/%d; want 200 and 0/0", rec.Code, db.loads, db.stateReads)
			}
		})
	}
}

func TestRequestConfigurationLifetime(t *testing.T) {
	db := requestConfigurationFixture()
	handler := configurationHandler(t, db)
	// Simulate Settings saving while the first page is fetching its articles.
	// Its tabs and threshold must still describe the original request snapshot.
	db.onList = func() {
		db.onList = nil
		updated := config.Interests{Threshold: 0, Topics: []config.Interest{{Topic: "Fresh topic", Priority: 1}}}
		if err := db.SaveConfiguration(context.Background(), updated, db.configuration.Sources); err != nil {
			t.Fatal(err)
		}
	}
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/interest/Computer%20Science", nil))
	if first.Code != http.StatusOK || db.loads != 1 || db.threshold != 60 || strings.Contains(first.Body.String(), "Fresh topic") {
		t.Fatalf("first response = %d, loads = %d, threshold = %d; snapshot changed during the request", first.Code, db.loads, db.threshold)
	}
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/interest/Fresh%20topic", nil))
	if second.Code != http.StatusOK || db.loads != 2 || db.interest != "Fresh topic" || db.threshold != 0 || !strings.Contains(second.Body.String(), "Fresh topic") || strings.Contains(second.Body.String(), `href="/interest/Computer%20Science"`) {
		t.Fatalf("second response = %d, loads = %d, interest = %q, threshold = %d; saved edits were not reloaded", second.Code, db.loads, db.interest, db.threshold)
	}
	old := httptest.NewRecorder()
	handler.ServeHTTP(old, httptest.NewRequest(http.MethodGet, "/interest/Computer%20Science", nil))
	if old.Code != http.StatusNotFound || db.loads != 3 {
		t.Fatalf("removed interest = %d, loads = %d; want 404 and 3", old.Code, db.loads)
	}
}

func TestRequestConfigurationSetupAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured bool
		path       string
		status     int
		location   string
	}{
		{"needs_setup", false, "/interest/Computer%20Science", http.StatusSeeOther, "/setup"},
		{"already_configured", true, "/setup/sources", http.StatusSeeOther, "/settings/interests"},
		{"setup_interests", false, "/setup/interests", http.StatusOK, ""},
		{"setup_sources", false, "/setup/sources", http.StatusOK, ""},
		{"setup_schedule", false, "/setup/schedule", http.StatusOK, ""},
		{"setup_source_form", false, "/setup/source/1", http.StatusOK, ""},
		{"setup_interest_form", false, "/setup/interest/0", http.StatusOK, ""},
		{"unknown_interest", true, "/interest/Unknown", http.StatusNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := requestConfigurationFixture()
			db.configuration.Configured = tc.configured
			rec := httptest.NewRecorder()
			configurationHandler(t, db).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.status || rec.Header().Get("Location") != tc.location || db.loads != 1 {
				t.Fatalf("response = %d, location = %q, loads = %d", rec.Code, rec.Header().Get("Location"), db.loads)
			}
			if !tc.configured && tc.status == http.StatusOK && (strings.Contains(rec.Body.String(), `class="collection-status"`) || strings.Contains(rec.Body.String(), `href="/archive"`)) {
				t.Fatal("normal navigation or status rendered during setup")
			}
			assertNoStoredSecrets(t, rec.Body.String())
		})
	}
	for _, path := range []string{"/interest/Computer%20Science", "/settings/sources", "/setup/interests", "/status"} {
		t.Run("configuration_failure"+path, func(t *testing.T) {
			db := requestConfigurationFixture()
			db.configurationErr = errors.New("synthetic unavailable configuration")
			rec := httptest.NewRecorder()
			handler := configurationHandler(t, db)
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusInternalServerError || rec.Body.String() != "something went wrong\n" || db.loads != 1 {
				t.Fatalf("failure = %d %q, loads = %d", rec.Code, rec.Body.String(), db.loads)
			}
			// An error must not be cached for a later request.
			db.configurationErr = nil
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/settings/sources", nil))
			if db.loads != 2 {
				t.Fatalf("recovery configuration loads = %d, want 2", db.loads)
			}
		})
	}
}

func TestRequestConfigurationKeepsCollectionStateLive(t *testing.T) {
	db := requestConfigurationFixture()
	handler := configurationHandler(t, db)
	for i, running := range []bool{false, true, false} {
		db.running, db.completed = running, uint64(i)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/status", nil))
		var status struct {
			Running   bool
			Completed uint64
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || status.Running != running || status.Completed != uint64(i) || db.loads != i+1 || db.stateReads != i+1 {
			t.Fatalf("status = %+v, configuration/state reads = %d/%d", status, db.loads, db.stateReads)
		}
		assertNoStoredSecrets(t, rec.Body.String())
	}
	db.stateErr = errors.New("synthetic unavailable collection state")
	for _, path := range []string{"/status", "/interest/Computer%20Science"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusInternalServerError || rec.Body.String() != "something went wrong\n" {
			t.Fatalf("state failure = %d %q", rec.Code, rec.Body.String())
		}
	}
}

func TestRequestConfigurationWritesStayFresh(t *testing.T) {
	db := requestConfigurationFixture()
	handler := configurationHandler(t, db)
	for _, threshold := range []string{"0", "37"} {
		form := url.Values{"csrf_token": {"test-csrf"}, "threshold": {threshold}}
		req := httptest.NewRequest(http.MethodPost, "/settings/interests/threshold", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		before := db.loads
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || db.loads-before != 2 {
			t.Fatalf("write response = %d, loads = %d; want 303 and two fresh reads", rec.Code, db.loads-before)
		}
		reloaded := httptest.NewRecorder()
		handler.ServeHTTP(reloaded, httptest.NewRequest(http.MethodGet, rec.Header().Get("Location"), nil))
		if reloaded.Code != http.StatusOK || !strings.Contains(reloaded.Body.String(), `value="`+threshold+`"`) || db.loads-before != 3 {
			t.Fatalf("redirect/reload did not show saved threshold %s", threshold)
		}
	}
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/settings/source/1", url.Values{"name": {""}, "type": {"newsletter"}}},
		{"/settings/linkwarden", url.Values{"enabled": {"on"}, "url": {"invalid"}, "auth": {"credentials"}}},
		{"/settings/interests/threshold", url.Values{"threshold": {"140"}}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			db := requestConfigurationFixture()
			handler := configurationHandler(t, db)
			before := requestConfigurationFixture().configuration
			tc.form.Set("csrf_token", "test-csrf")
			tc.form.Set("version", itemVersion(before.Sources[0]))
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `class="form-error"`) {
				t.Fatalf("validation response = %d, want rendered error", rec.Code)
			}
			assertNoStoredSecrets(t, rec.Body.String())
			if db.configurationWrites != 0 || db.linkwardenWrites != 0 {
				t.Errorf("invalid submission invoked configuration writes: configuration=%d, linkwarden=%d", db.configurationWrites, db.linkwardenWrites)
			}
			if !reflect.DeepEqual(db.configuration, before) {
				t.Fatal("invalid write mutated the independently seeded configuration")
			}
		})
	}
	if db.configuration.Linkwarden.Password != "stored-link-password" || db.configuration.Linkwarden.Token != "stored-link-token" {
		t.Fatal("threshold save dropped stored integration secrets")
	}
	if db.configuration.Interests.Threshold != 37 || db.configuration.Sources[0].Newsletter.Username != "stored-mail-user" || db.configuration.Sources[0].Newsletter.Password != "stored-mail-password" {
		t.Fatal("invalid writes mutated the saved configuration")
	}
}

func assertNoStoredSecrets(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{"stored-mail-user", "stored-mail-password", "stored-link-password", "stored-link-token", "stored-session-token"} {
		if strings.Contains(body, secret) {
			t.Errorf("response contains a stored secret")
		}
	}
}
