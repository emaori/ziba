package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/jackc/pgx/v5"
)

func (f *fakeStore) Reports(_ context.Context, filter domain.ReportFilter) ([]domain.Report, error) {
	f.reportFilter = filter
	var reports []domain.Report
	for _, r := range f.reports {
		reports = append(reports, r.Report)
	}
	return reports, nil
}
func (f *fakeStore) ReportSources(context.Context) ([]domain.ReportSource, error) {
	return []domain.ReportSource{{ID: 1, Name: "Newsletter"}}, nil
}
func (f *fakeStore) Report(_ context.Context, id int64) (domain.ReportDetail, error) {
	r, ok := f.reports[id]
	if !ok {
		return r, pgx.ErrNoRows
	}
	return r, nil
}
func (f *fakeStore) CloseReport(_ context.Context, id int64) error {
	r, ok := f.reports[id]
	if !ok {
		return pgx.ErrNoRows
	}
	now := time.Now()
	r.ClosedAt = &now
	f.reports[id] = r
	return nil
}
func (f *fakeStore) ReportArticle(_ context.Context, id int64, kind, explanation string) (int64, error) {
	if f.reports == nil {
		f.reports = map[int64]domain.ReportDetail{}
	}
	reportID := int64(len(f.reports) + 1)
	f.reports[reportID] = domain.ReportDetail{Report: domain.Report{ID: reportID, ArticleID: id, SourceID: f.article.SourceID,
		SourceName: f.article.SourceName, Title: f.article.Title, Origin: "user", Stage: kind, Explanation: explanation, Occurrences: 1},
		Materials: []domain.ReportMaterial{domain.ArticleMaterial(f.article)}}
	return reportID, nil
}

func reportPost(t *testing.T, h http.Handler, path string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestArticleReportAndClosureLeaveArticleUnchanged(t *testing.T) {
	f := &fakeStore{article: sampleArticle()}
	before := f.article
	h := newTestServer(t, f)
	code, body := get(t, h, fmt.Sprintf("/article/%d/report", before.ID))
	if code != 200 || !strings.Contains(body, "csrf_token") || !strings.Contains(body, "Incomplete or incorrect article text") {
		t.Fatalf("report form: %d %s", code, body)
	}
	rec := reportPost(t, h, fmt.Sprintf("/article/%d/report", before.ID), url.Values{"csrf_token": {testCSRFToken}, "problem_type": {"summary"}, "explanation": {"The ending is wrong <script>alert(1)</script>"}})
	if rec.Code != 303 || rec.Header().Get("Location") != "/reports/1" {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body.String())
	}
	code, body = get(t, h, "/reports/1")
	if code != 200 || !strings.Contains(body, "The ending is wrong &lt;script&gt;") || !strings.Contains(body, "Assigned interests:") || !strings.Contains(body, "Retained text") {
		t.Fatalf("inspect: %d %s", code, body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("report explanation injected markup")
	}
	rec = reportPost(t, h, "/reports/1/close", url.Values{"csrf_token": {testCSRFToken}})
	if rec.Code != 303 || f.reports[1].ClosedAt == nil {
		t.Fatalf("close: %d", rec.Code)
	}
	code, body = get(t, h, "/reports/1")
	if code != 200 || strings.Contains(body, ">Close report</button>") {
		t.Fatal("closed report not inspectable")
	}
	if !reflect.DeepEqual(before, f.article) || len(f.archivedCalls) > 0 {
		t.Fatal("report changed the article")
	}
}

func TestReportsValidateFiltersAndMutations(t *testing.T) {
	f := &fakeStore{article: sampleArticle()}
	h := newTestServer(t, f)
	path := fmt.Sprintf("/article/%d/report", f.article.ID)
	for _, test := range []struct {
		path   string
		values url.Values
		code   int
	}{
		{path, url.Values{"problem_type": {"summary"}}, 403},
		{path, url.Values{"csrf_token": {testCSRFToken}, "problem_type": {"invalid"}}, 400},
		{path, url.Values{"csrf_token": {testCSRFToken}, "problem_type": {"other"}, "explanation": {strings.Repeat("a", 4001)}}, 400},
		{"/reports/1/close", url.Values{}, 403},
		{"/reports/99/close", url.Values{"csrf_token": {testCSRFToken}}, 404},
	} {
		if rec := reportPost(t, h, test.path, test.values); rec.Code != test.code {
			t.Errorf("%s: %d, want %d", test.path, rec.Code, test.code)
		}
	}
	if len(f.reports) != 0 {
		t.Fatal("invalid submission saved")
	}
	for _, path := range []string{"/reports?status=wrong", "/reports?origin=wrong", "/reports?source=abc", "/reports?offset=-1"} {
		if code, _ := get(t, h, path); code != 400 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code, _ := get(t, h, "/reports?status=closed&origin=automatic&source=1"); code != 200 {
		t.Fatalf("filters: %d", code)
	}
	if f.reportFilter.Status != "closed" || f.reportFilter.Origin != "automatic" || f.reportFilter.SourceID != 1 {
		t.Fatalf("filter lost: %+v", f.reportFilter)
	}
	if code, _ := get(t, h, "/reports?status=all"); code != 200 || f.reportFilter.Status != "" {
		t.Fatal("all statuses unavailable")
	}
	if code, _ := get(t, h, "/reports/1/close"); code != 405 {
		t.Fatalf("GET close: %d", code)
	}
	if code, _ := get(t, h, "/reports/99"); code != 404 {
		t.Fatalf("missing report: %d", code)
	}
}

func TestSourceOnlyReportShowsRecoveryAndClassificationEvidence(t *testing.T) {
	now := time.Now()
	f := &fakeStore{reports: map[int64]domain.ReportDetail{1: {Report: domain.Report{ID: 1, SourceID: 1, SourceName: "Newsletter", Origin: "automatic", Stage: "newsletter_classification", Occurrences: 2, RecoveredAt: &now}, Events: []domain.ReportEvent{{Kind: "failure", Classification: "uncertain", Evidence: "3 headings", Fallback: "Retain message"}, {Kind: "recovery"}}, Materials: []domain.ReportMaterial{{Kind: "Newsletter message", Title: "Unknown issue", Text: "Readable retained email"}}}}}
	h := newTestServer(t, f)
	code, body := get(t, h, "/reports/1")
	for _, want := range []string{"Recovered on", "3 headings", "Classification: uncertain", "Readable retained email", "Retain message"} {
		if code != 200 || !strings.Contains(body, want) {
			t.Errorf("report missing %q (%d)", want, code)
		}
	}
	if strings.Contains(body, "View article") {
		t.Fatal("message-only report fabricated an article")
	}
}

func (f *fakeStore) SourceCollectionFailures(_ context.Context, ids []int64) (map[int64]int64, error) {
	selected := map[int64]int64{}
	for _, source := range ids {
		for _, r := range f.reports {
			if r.SourceID != source || r.Stage != "collection" || r.ClosedAt != nil || r.RecoveredAt != nil {
				continue
			}
			old := f.reports[selected[source]]
			if old.ID == 0 || r.LastSeen.After(old.LastSeen) || r.LastSeen.Equal(old.LastSeen) && r.ID > old.ID {
				selected[source] = r.ID
			}
		}
	}
	return selected, nil
}
