package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
)

func TestSetupRemovalRequiresPostAndFreshConfiguration(t *testing.T) {
	for _, kind := range []string{"interest", "source"} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			for _, token := range []string{"missing", "invalid", "valid"} {
				t.Run(kind+"/"+method+"/"+token, func(t *testing.T) {
					db := requestConfigurationFixture()
					db.configuration.Configured = false
					db.configuration.Interests.Topics = append(db.configuration.Interests.Topics, config.Interest{Topic: "Old topic", Priority: 1})
					saved := db.configuration
					saved.Interests = config.Interests{Threshold: 30, Topics: []config.Interest{{Topic: "Computer Science", Priority: 1}, {Topic: "New topic", Priority: 1}}}
					saved.Sources = append([]domain.Source(nil), saved.Sources...)
					saved.Sources = append(saved.Sources, domain.Source{ID: 2, Name: "New source", Type: domain.SourceTypeRSS, URL: "https://example.invalid/new"})
					db.onConfiguration = func() { db.configuration = saved }
					path := "/setup/interest/0/remove"
					if kind == "source" {
						path = "/setup/source/1/remove"
					}
					query := url.Values{}
					if token == "valid" {
						query.Set("csrf_token", "test-csrf")
					} else if token == "invalid" {
						query.Set("csrf_token", "wrong-token")
					}
					version := itemVersion(saved.Interests.Topics[0])
					if kind == "source" {
						version = itemVersion(saved.Sources[0])
					}
					req := httptest.NewRequest(method, path+"?"+query.Encode(), strings.NewReader("version="+version))
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					rec := httptest.NewRecorder()
					configurationHandler(t, db).ServeHTTP(rec, req)
					wantStatus, wantLoads := http.StatusOK, 1
					if method == http.MethodPost {
						wantStatus, wantLoads = http.StatusForbidden, 2
						if token == "valid" {
							wantStatus = http.StatusSeeOther
							if kind == "interest" {
								saved.Interests.Topics = saved.Interests.Topics[1:]
							} else {
								saved.Sources = saved.Sources[1:]
							}
						}
					}
					if rec.Code != wantStatus || db.loads != wantLoads {
						t.Fatalf("response = %d, configuration loads = %d; want %d/%d", rec.Code, db.loads, wantStatus, wantLoads)
					}
					if !reflect.DeepEqual(db.configuration, saved) {
						t.Fatal("request lost a concurrent save or changed configuration without an authorized POST")
					}
					assertNoStoredSecrets(t, rec.Body.String())
				})
			}
		}
	}
}

func TestLinkwardenFailuresKeepRemoteDetailsOutOfResponses(t *testing.T) {
	for _, auth := range []linkwarden.AuthMethod{linkwarden.AuthCredentials, linkwarden.AuthToken} {
		for _, operation := range []string{"settings", "collections", "tags", "save", "collections_post", "tags_post"} {
			for _, format := range []string{"text", "json"} {
				t.Run(string(auth)+"/"+operation+"/"+format, func(t *testing.T) {
					db := requestConfigurationFixture()
					calls, failed := 0, false
					saves := 0
					remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						calls++
						if r.URL.Path == "/api/v1/links" {
							saves++
						}
						secret := r.Header.Get("Authorization")
						if r.URL.Path == "/api/v1/session" {
							var login struct{ Username, Password string }
							if err := json.NewDecoder(r.Body).Decode(&login); err != nil {
								t.Error(err)
							}
							if auth != linkwarden.AuthCredentials || login.Username != "reader" || login.Password != "stored-link-password" {
								t.Error("login did not use the stored credentials")
							}
							secret = login.Password
							if operation != "settings" {
								_, _ = fmt.Fprint(w, `{"response":"stored-session-token"}`)
								return
							}
						} else {
							wantToken := "stored-link-token"
							if auth == linkwarden.AuthCredentials {
								wantToken = "stored-session-token"
							}
							if secret != "Bearer "+wantToken {
								t.Error("API request did not use the stored token/session")
							}
						}
						failure := operation == "settings" || strings.HasPrefix(operation, "collections") && r.URL.Path == "/api/v1/collections" || strings.HasPrefix(operation, "tags") && r.URL.Path == "/api/v1/tags" || operation == "save" && r.URL.Path == "/api/v1/links"
						if failure {
							failed = true
							w.WriteHeader(http.StatusBadRequest)
							message := "remote diagnostic echoed " + secret
							if format == "json" {
								_ = json.NewEncoder(w).Encode(map[string]string{"response": message})
							} else {
								_, _ = fmt.Fprint(w, message)
							}
							return
						}
						if r.URL.Path == "/api/v1/collections" {
							_, _ = fmt.Fprint(w, `{"response":[{"id":1,"name":"Synthetic collection"}]}`)
						} else if r.URL.Path == "/api/v1/tags" {
							_, _ = fmt.Fprint(w, `{"response":[]}`)
						} else {
							t.Error("unexpected synthetic API path")
							w.WriteHeader(http.StatusNotFound)
						}
					}))
					defer remote.Close()
					db.configuration.Linkwarden.Enabled = true
					db.configuration.Linkwarden.URL = remote.URL
					db.configuration.Linkwarden.Auth = auth
					before := db.configuration
					req := httptest.NewRequest(http.MethodGet, "/article/1/linkwarden", nil)
					if operation == "settings" || operation == "save" || strings.HasSuffix(operation, "_post") {
						form := url.Values{"csrf_token": {"test-csrf"}}
						path := "/article/1/linkwarden"
						if operation == "settings" {
							path = "/settings/linkwarden"
							form.Set("enabled", "on")
							form.Set("url", remote.URL)
							form.Set("auth", string(auth))
							form.Set("username", "reader")
						} else {
							form.Set("name", "Edited synthetic title")
							form.Set("description", "Edited synthetic description")
							form.Set("return_to", "/interest/Computer%20Science")
							form.Set("collection", "1")
						}
						req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
						req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					}
					rec := httptest.NewRecorder()
					configurationHandler(t, db).ServeHTTP(rec, req)
					wantSaves := 0
					if operation == "save" {
						wantSaves = 1
					}
					if saves != wantSaves {
						t.Errorf("Linkwarden save requests = %d, want %d", saves, wantSaves)
					}
					if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `class="form-error"`) || calls == 0 || !failed {
						t.Fatalf("response = %d, calls = %d, injected failure reached = %t", rec.Code, calls, failed)
					}
					assertNoStoredSecrets(t, rec.Body.String())
					if strings.Contains(rec.Body.String(), "remote diagnostic") {
						t.Fatal("response contains untrusted remote error details")
					}
					if !reflect.DeepEqual(db.configuration, before) {
						t.Fatal("failed external request changed saved configuration")
					}
					if strings.HasSuffix(operation, "_post") || operation == "save" {
						for _, value := range []string{"Edited synthetic title", "Edited synthetic description", "/interest/Computer%20Science"} {
							if !strings.Contains(rec.Body.String(), value) {
								t.Error("external failure discarded submitted article edits or return location")
							}
						}
					}
				})
			}
		}
	}
}

func TestLinkwardenErrorsUseSafeLocalGuidance(t *testing.T) {
	for _, operation := range []string{"connection", "settings_save", "collections", "tags", "article_save", "local_validation"} {
		t.Run(operation, func(t *testing.T) {
			db := requestConfigurationFixture()
			db.configuration.Linkwarden.Enabled = true
			before := db.configuration
			s, err := newServer(db, testInterests(), "test-csrf")
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("synthetic remote stored-link-password stored-link-token")
			client := &fakeLinkwardenClient{collections: []linkwarden.Collection{{ID: 1, Name: "Synthetic collection"}}}
			s.linkwarden = client
			path := "/article/1/linkwarden"
			method := http.MethodGet
			form := url.Values{"csrf_token": {"test-csrf"}, "name": {"Synthetic title"}, "collection": {"1"}}
			want := ""
			switch operation {
			case "connection", "settings_save":
				path, method = "/settings/linkwarden", http.MethodPost
				form = url.Values{"csrf_token": {"test-csrf"}, "enabled": {"on"}, "url": {"https://example.invalid"}, "auth": {"credentials"}, "username": {"edited-reader"}}
				if operation == "connection" {
					client.testErr = failure
					want = "could not verify the Linkwarden connection"
				} else {
					db.saveLinkwardenErr = failure
					want = "could not save Linkwarden settings"
				}
			case "collections":
				client.collectionsErr = failure
				want = "could not load Linkwarden collections"
			case "tags":
				client.tagsErr = failure
				want = "could not load Linkwarden tags"
			case "article_save":
				client.createErr = failure
				method = http.MethodPost
				want = "check your library before trying again"
			case "local_validation":
				method = http.MethodPost
				form.Set("name", "")
				want = "name is required"
			}
			req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `class="form-error"`) || !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("response = %d; expected safe %s guidance", rec.Code, operation)
			}
			assertNoStoredSecrets(t, rec.Body.String())
			if !reflect.DeepEqual(db.configuration, before) {
				t.Fatal("failed request changed saved configuration")
			}
			if operation == "connection" || operation == "settings_save" {
				for _, value := range []string{"Leave blank to keep the stored password", "Leave blank to keep the stored token", `value="edited-reader"`, `value="https://example.invalid"`} {
					if !strings.Contains(rec.Body.String(), value) {
						t.Error("settings error form lost a nonsecret edit or stored-secret placeholder")
					}
				}
			}
		})
	}
}
