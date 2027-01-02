package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/domain"
)

type interestCountStore struct {
	*fakeStore
	total      int
	failure    string
	queryCalls int
	countCalls int
	wantOffset int
	t          *testing.T
}

func (f *interestCountStore) ArticlesByInterest(_ context.Context, interest string, threshold domain.RelevanceScore, limit, offset int) ([]domain.Article, error) {
	f.queryCalls++
	if interest != "Robotics" || threshold != 60 || limit != 50 || offset != f.wantOffset {
		f.t.Fatalf("interest query = %q, %d, %d, %d", interest, threshold, limit, offset)
	}
	if f.failure == "list" {
		return nil, fmt.Errorf("synthetic list failure")
	}
	return f.articles, nil
}

func (f *interestCountStore) CountArticlesByInterest(_ context.Context, interest string, threshold domain.RelevanceScore) (int, error) {
	f.countCalls++
	if interest != "Robotics" || threshold != 60 {
		f.t.Fatalf("interest count = %q, %d", interest, threshold)
	}
	if f.failure == "count" {
		return 0, fmt.Errorf("synthetic count failure")
	}
	return f.total, nil
}

func TestInterestTotalAndPagination(t *testing.T) {
	for _, total := range []int{0, 1, 49, 50, 51, 100, 101} {
		for _, offset := range []int{0, 50, 100, 150} {
			t.Run(fmt.Sprintf("total_%d/offset_%d", total, offset), func(t *testing.T) {
				shown := min(50, max(0, total-offset))
				articles := make([]domain.Article, shown)
				for i := range articles {
					articles[i] = sampleArticle()
					articles[i].Title = fmt.Sprintf("Card %d", offset+i+1)
				}
				f := &interestCountStore{fakeStore: &fakeStore{articles: articles}, total: total, wantOffset: offset, t: t}
				code, body := get(t, newTestServer(t, f), fmt.Sprintf("/interest/Robotics?offset=%d", offset))
				if code != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`data-unread="%[1]d">%[1]d unread · By reading priority`, total)) {
					t.Fatalf("status=%d; missing total %d", code, total)
				}
				if got := strings.Count(body, `class="card`); got != shown {
					t.Errorf("cards=%d; want %d", got, shown)
				}
				for text, want := range map[string]bool{
					"More <svg":                             total > offset+shown,
					"> First page</a>":                      offset > 0,
					"Back to top":                           shown > 0,
					"Nothing unread for this interest.":     total == 0,
					"No more unread articles on this page.": total > 0 && shown == 0,
				} {
					if strings.Contains(body, text) != want {
						t.Errorf("%q present=%v; want %v", text, !want, want)
					}
				}
				if total > offset+shown && !strings.Contains(body, fmt.Sprintf(`href="/interest/Robotics?offset=%d"`, offset+50)) {
					t.Error("missing next page URL")
				}
			})
		}
	}
}

func TestInterestCountFailuresAndUnknownInterest(t *testing.T) {
	for _, failure := range []string{"list", "count"} {
		t.Run(failure, func(t *testing.T) {
			f := &interestCountStore{fakeStore: &fakeStore{}, failure: failure, t: t}
			code, body := get(t, newTestServer(t, f), "/interest/Robotics")
			if code != http.StatusInternalServerError || !strings.Contains(body, "something went wrong") || strings.Contains(body, "0 unread") {
				t.Fatalf("failure rendered a successful count: status=%d body=%s", code, body)
			}
		})
	}
	f := &interestCountStore{fakeStore: &fakeStore{}, t: t}
	if code, _ := get(t, newTestServer(t, f), "/interest/unknown"); code != http.StatusNotFound || f.queryCalls != 0 || f.countCalls != 0 {
		t.Fatalf("unknown interest: status=%d list calls=%d count calls=%d", code, f.queryCalls, f.countCalls)
	}
}

func TestDigestCountIncludesEveryVisibleCard(t *testing.T) {
	for _, total := range []int{51, 101} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			articles := make([]domain.Article, total)
			for i := range articles {
				articles[i] = sampleArticle()
			}
			f := &fakeStore{digest: domain.Digest{Articles: articles}}
			code, body := get(t, newTestServer(t, f), "/")
			if code != http.StatusOK || !strings.Contains(body, fmt.Sprintf("of %d read", total)) || strings.Count(body, `class="card`) != total {
				t.Fatalf("digest did not render all %d cards/count: status=%d", total, code)
			}
		})
	}
}
