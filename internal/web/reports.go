package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/store"
	"github.com/jackc/pgx/v5"
)

type reportStore interface {
	SourceCollectionFailures(context.Context, []int64) (map[int64]int64, error)
	Reports(context.Context, domain.ReportFilter) ([]domain.Report, error)
	ReportSources(context.Context) ([]domain.ReportSource, error)
	Report(context.Context, int64) (domain.ReportDetail, error)
	ReportArticle(context.Context, int64, string, string) (int64, error)
	CloseReport(context.Context, int64) error
}

type reportsPage struct {
	layoutData
	Reports                         []domain.Report
	Sources                         []domain.ReportSource
	Filter                          domain.ReportFilter
	Detail                          domain.ReportDetail
	Article                         domain.Article
	ProblemType, Explanation, Error string
	Previous, Next                  string
}

func (p *reportsPage) layout() *layoutData { return &p.layoutData }

func reportLabel(stage string) string {
	labels := map[string]string{"article_text": "Incomplete or incorrect article text", "summary": "Incorrect or misleading summary",
		"interests": "Incorrect assigned interests", "other": "Another content problem", "collection": "Source collection", "source_parsing": "Feed entry parsing",
		"newsletter_parsing": "Newsletter parsing", "newsletter_classification": "Uncertain newsletter classification",
		"roundup_expansion": "Roundup expansion", "full_text": "Full-text retrieval", "assessment": "AI assessment",
		"content_quality": "Article text quality", "summarization": "AI summarization"}
	if label, ok := labels[stage]; ok {
		return label
	}
	return stage
}

func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := domain.ReportFilter{Status: q.Get("status"), Origin: q.Get("origin"), Limit: listPageSize + 1}
	if f.Status == "" {
		f.Status = "open"
	}
	if f.Status != "open" && f.Status != "closed" && f.Status != "all" || f.Origin != "" && f.Origin != "user" && f.Origin != "automatic" {
		http.Error(w, "invalid report filter", http.StatusBadRequest)
		return
	}
	var err error
	if q.Get("source") != "" {
		f.SourceID, err = strconv.ParseInt(q.Get("source"), 10, 64)
		if err != nil || f.SourceID < 1 {
			http.Error(w, "invalid source", 400)
			return
		}
	}
	if q.Get("offset") != "" {
		f.Offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil || f.Offset < 0 {
			http.Error(w, "invalid offset", 400)
			return
		}
	}
	dbFilter := f
	if dbFilter.Status == "all" {
		dbFilter.Status = ""
	}
	reports, err := s.reports.Reports(r.Context(), dbFilter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sources, err := s.reports.ReportSources(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := &reportsPage{layoutData: layoutData{Title: "Reports"}, Reports: reports, Sources: sources, Filter: f}
	link := func(offset int) string {
		values := url.Values{"status": {f.Status}, "origin": {f.Origin}, "offset": {strconv.Itoa(offset)}}
		if f.SourceID != 0 {
			values.Set("source", strconv.FormatInt(f.SourceID, 10))
		}
		return "/reports?" + values.Encode()
	}
	if f.Offset > 0 {
		page.Previous = link(max(0, f.Offset-listPageSize))
	}
	if len(reports) > listPageSize {
		page.Reports = reports[:listPageSize]
		page.Next = link(f.Offset + listPageSize)
	}
	s.render(w, r, "reports.html", page)
}

func (s *Server) reportID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return 0, false
	}
	return id, true
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.reportID(w, r)
	if !ok {
		return
	}
	report, err := s.reports.Report(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "report.html", &reportsPage{layoutData: layoutData{Title: "Report"}, Detail: report})
}

func (s *Server) reportPost(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := parseRequestForm(r); err != nil {
		http.Error(w, "invalid form", 400)
		return false
	}
	if !s.validCSRF(r) {
		http.Error(w, "invalid CSRF token", 403)
		return false
	}
	return true
}

func (s *Server) handleCloseReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.reportID(w, r)
	if !ok || !s.reportPost(w, r) {
		return
	}
	err := s.reports.CloseReport(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		s.pageError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/reports/%d", id), http.StatusSeeOther)
}

func (s *Server) handleArticleReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.reportID(w, r)
	if !ok {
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
	fallback := fmt.Sprintf("/article/%d", id)
	page := &reportsPage{layoutData: layoutData{ReturnTo: articleReturnTo(r.URL.Query().Get("return_to"), fallback, id), Title: "Report an article problem"}, Article: article}
	if r.Method == http.MethodPost {
		if !s.reportPost(w, r) {
			return
		}
		page.ReturnTo = articleReturnTo(r.PostForm.Get("return_to"), fallback, id)
		page.ProblemType = r.Form.Get("problem_type")
		page.Explanation = strings.TrimSpace(r.Form.Get("explanation"))
		switch {
		case !store.ValidReportType(page.ProblemType):
			page.Error = "Choose a problem type."
		case utf8.RuneCountInString(page.Explanation) > 4000:
			page.Error = "Keep the explanation within 4,000 characters."
		default:
			reportID, err := s.reports.ReportArticle(r.Context(), id, page.ProblemType, page.Explanation)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if page.ReturnTo != fallback {
				articleSuccess(w, r, page.ReturnTo, id, "report")
			} else {
				http.Redirect(w, r, fmt.Sprintf("/reports/%d", reportID), http.StatusSeeOther)
			}
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, r, "article_report.html", page)
}
