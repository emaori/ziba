package evaluation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/job"
	"github.com/emaori/ziba/internal/pipeline"
	"github.com/emaori/ziba/internal/store"
	"github.com/jackc/pgx/v5"
)

func databaseChecks(ctx context.Context, databaseURL string) (checks []Check) {
	names := []string{"SQL priority/eligibility/order/ties", "assessment bounded retries", "retrieval bounded retries and recovery", "roundup bounded retries"}
	if databaseURL == "" {
		var checks []Check
		for _, name := range names {
			checks = append(checks, Check{Name: name, Status: Skip, Actual: "supply an explicit disposable ziba_eval_* database URL"})
		}
		return checks
	}
	failure := func(err error) []Check { return []Check{{Name: "database setup", Status: Fail, Actual: err.Error()}} }
	u, err := url.Parse(databaseURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return failure(fmt.Errorf("test database must be a PostgreSQL URL"))
	}
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return failure(fmt.Errorf("invalid test database URL"))
	}
	if !strings.HasPrefix(cfg.Database, "ziba_eval_") {
		return failure(fmt.Errorf("refusing database without ziba_eval_ name prefix"))
	}
	// Ignore any supplied search_path. All writes below are confined to a fresh
	// random schema owned by this invocation, including the migration ledger.
	q := u.Query()
	q.Set("search_path", "pg_catalog")
	u.RawQuery = q.Encode()
	admin, err := store.Open(ctx, u.String())
	if err != nil {
		return failure(fmt.Errorf("connect disposable test database: %w", err))
	}
	defer admin.Close()
	random := make([]byte, 12)
	if _, err = rand.Read(random); err != nil {
		return failure(err)
	}
	schema := "ziba_eval_" + hex.EncodeToString(random)
	identifier := pgx.Identifier{schema}.Sanitize()
	if _, err = admin.Pool().Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		return failure(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, cleanupErr := admin.Pool().Exec(cleanup, "DROP SCHEMA "+identifier+" CASCADE"); cleanupErr != nil {
			checks = append(checks, Check{Name: "database cleanup", Status: Fail, Actual: cleanupErr.Error()})
		}
	}()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := store.Open(ctx, u.String())
	if err != nil {
		return failure(err)
	}
	defer db.Close()
	if _, err = db.Migrate(ctx); err != nil {
		return failure(err)
	}
	for i, fn := range []func(context.Context, *store.Store) error{sqlRanking, retryAssessment, retryRetrieval, retryRoundup} {
		check := Check{Name: names[i], Status: Pass, Expected: "all independent rule assertions pass"}
		if err = fn(ctx, db); err != nil {
			check.Status = Fail
			check.Actual = err.Error()
		}
		checks = append(checks, check)
	}
	return checks
}

func seedSource(ctx context.Context, db *store.Store, name string) (int64, error) {
	var id int64
	err := db.Pool().QueryRow(ctx, `INSERT INTO sources(name,type,url) VALUES($1,'rss',$2) RETURNING id`, name, "https://fixtures.invalid/"+name).Scan(&id)
	return id, err
}

func sqlRanking(ctx context.Context, db *store.Store) error {
	source, err := seedSource(ctx, db, "ranking")
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	var ids []int64
	for i, row := range []struct {
		r          int
		w          *int
		categories []string
		want       *int
	}{{60, intPtr(90), []string{"AI"}, intPtr(81)}, {90, intPtr(60), []string{"AI"}, intPtr(69)}, {60, intPtr(10), []string{"AI"}, intPtr(25)}, {60, intPtr(0), []string{"AI"}, intPtr(18)}, {60, nil, []string{"AI"}, nil}, {59, intPtr(100), []string{"AI"}, intPtr(88)}, {100, intPtr(100), []string{}, intPtr(100)}, {81, intPtr(81), []string{"AI"}, intPtr(81)}} {
		a := domain.Article{SourceID: source, URL: fmt.Sprintf("https://fixtures.invalid/rank/%d", i), Title: "Ranking fixture", FullText: "Retained input", CollectedAt: now, PublishedAt: now, Categories: row.categories, Entities: []string{}, AnalyzedAt: now, Summary: "Retained summary"}
		relevance := domain.RelevanceScore(row.r)
		a.Relevance = &relevance
		if row.w != nil {
			value := domain.RelevanceScore(*row.w)
			a.ReadingValue = &value
		}
		a.ID, _, err = db.SaveArticle(ctx, a)
		if err != nil {
			return err
		}
		ids = append(ids, a.ID)
		if err = db.SaveAnalysis(ctx, a); err != nil {
			return err
		}
		var priority *int
		if err = db.Pool().QueryRow(ctx, `SELECT score FROM articles WHERE id=$1`, a.ID).Scan(&priority); err != nil {
			return err
		}
		if printPointer(priority) != printPointer(row.want) {
			return fmt.Errorf("row %d: priority %s, expected %s", i, printPointer(priority), printPointer(row.want))
		}
	}
	if _, err = db.GenerateDigest(ctx, now.Add(time.Second), 60, []string{"AI"}); err != nil {
		return err
	}
	digest, err := db.LatestDigest(ctx)
	if err != nil {
		return err
	}
	var actual []int64
	for _, a := range digest.Articles {
		actual = append(actual, a.ID)
	}
	want := []int64{ids[7], ids[0], ids[1], ids[2], ids[3], ids[4]}
	if !slices.Equal(actual, want) {
		return fmt.Errorf("ranked IDs %v, expected %v", actual, want)
	}
	return nil
}

func intPtr(v int) *int { return &v }

type retryAnalyzer struct {
	calls atomic.Int32
	fail  bool
}

func (a *retryAnalyzer) Assess(context.Context, domain.Article) (pipeline.Assessment, error) {
	a.calls.Add(1)
	if a.fail {
		return pipeline.Assessment{}, fmt.Errorf("controlled assessment failure")
	}
	v := domain.RelevanceScore(80)
	return pipeline.Assessment{Categories: []string{"AI"}, Entities: []string{}, ContentQuality: domain.ContentComplete, Relevance: 80, ReadingValue: &v}, nil
}
func (a *retryAnalyzer) Summarize(context.Context, domain.Article, pipeline.Assessment) (string, pipeline.Usage, error) {
	return "Controlled summary", pipeline.Usage{}, nil
}

func evalRunner(db *store.Store, analyzer pipeline.Analyzer, client *http.Client) *job.Runner {
	return job.New(config.Config{}, nil, config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "AI", Priority: 1}}}, db, slog.New(slog.NewTextHandler(io.Discard, nil)), job.Options{Analyzer: analyzer, HTTPClient: client})
}

func retryAssessment(ctx context.Context, db *store.Store) error {
	source, err := seedSource(ctx, db, "assessment-retry")
	if err != nil {
		return err
	}
	id, _, err := db.SaveArticle(ctx, domain.Article{SourceID: source, URL: "https://fixtures.invalid/retry", Title: "Retry", FullText: "AI engineering findings", CollectedAt: time.Now()})
	if err != nil {
		return err
	}
	a := &retryAnalyzer{fail: true}
	runner := evalRunner(db, a, nil)
	for range 5 {
		if err = runner.Drain(ctx, 1); err != nil {
			return err
		}
	}
	var count int
	var terminal bool
	if err = db.Pool().QueryRow(ctx, `SELECT failure_count,failed_at IS NOT NULL FROM articles WHERE id=$1`, id).Scan(&count, &terminal); err != nil {
		return err
	}
	if a.calls.Load() != 4 || count != 4 || !terminal {
		return fmt.Errorf("assessment attempts=%d failures=%d terminal=%t", a.calls.Load(), count, terminal)
	}
	if _, _, err = db.SaveArticle(ctx, domain.Article{SourceID: source, URL: "https://fixtures.invalid/newer", Title: "Newer", FullText: "AI evidence", CollectedAt: time.Now()}); err != nil {
		return err
	}
	good := &retryAnalyzer{}
	if err = evalRunner(db, good, nil).Drain(ctx, 1); err != nil {
		return err
	}
	if good.calls.Load() != 1 {
		return fmt.Errorf("terminal item blocked or retried with newer article")
	}
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func retryRetrieval(ctx context.Context, db *store.Store) error {
	source, err := seedSource(ctx, db, "retrieval-retry")
	if err != nil {
		return err
	}
	var calls atomic.Int32
	available := false
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if !available {
			return response(r, 403, []byte("blocked")), nil
		}
		res := response(r, 200, []byte("<html><title>Recovered</title><article><p>"+strings.Repeat("Concrete AI engineering results and reproducible measurements. ", 40)+"</p></article></html>"))
		res.Header.Set("Content-Type", "text/html")
		return res, nil
	})}
	runner := evalRunner(db, nil, client)
	for _, suffix := range []string{"terminal", "recover"} {
		if _, err = db.SaveRawItems(ctx, []domain.RawItem{{SourceID: source, URL: "https://fixtures.invalid/fetch-" + suffix, Title: "AI evidence", Text: "Retained excerpt", CollectedAt: time.Now()}}); err != nil {
			return err
		}
	}
	if err = runner.Drain(ctx, 1); err != nil {
		return err
	}
	if calls.Load() != 2 {
		return fmt.Errorf("retrieval repeated inside one drain: %d attempts", calls.Load())
	}
	var id int64
	if err = db.Pool().QueryRow(ctx, `SELECT id FROM articles WHERE url='https://fixtures.invalid/fetch-recover'`).Scan(&id); err != nil {
		return err
	}
	a, err := db.Article(ctx, id)
	if err != nil {
		return err
	}
	if a.FullText != "Retained excerpt" {
		return fmt.Errorf("fallback body lost")
	}
	a.Categories = []string{"AI"}
	a.Entities = []string{}
	v := domain.RelevanceScore(80)
	a.Relevance = &v
	a.ReadingValue = &v
	a.Summary = "Stale summary"
	a.AnalyzedAt = time.Now()
	if err = db.SaveAnalysis(ctx, a); err != nil {
		return err
	}
	// Recover just one URL, leaving the other to reach its terminal state.
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if strings.Contains(r.URL.Path, "recover") {
			res := response(r, 200, []byte("<html><title>Recovered</title><article><p>"+strings.Repeat("Concrete AI engineering results and reproducible measurements. ", 40)+"</p></article></html>"))
			res.Header.Set("Content-Type", "text/html")
			return res, nil
		}
		return response(r, 403, []byte("blocked")), nil
	})
	for range 4 {
		if err = runner.Drain(ctx, 1); err != nil {
			return err
		}
	}
	a, err = db.Article(ctx, id)
	if err != nil {
		return err
	}
	if a.ID != id || a.Relevance != nil || a.Summary != "" || !strings.Contains(a.FullText, "reproducible measurements") {
		return fmt.Errorf("retrieval recovery did not retain identity and clear stale analysis")
	}
	var terminal bool
	var count int
	if err = db.Pool().QueryRow(ctx, `SELECT failure_count,failed_at IS NOT NULL FROM raw_items WHERE url='https://fixtures.invalid/fetch-terminal'`).Scan(&count, &terminal); err != nil {
		return err
	}
	if count != 4 || !terminal || calls.Load() != 6 {
		return fmt.Errorf("retrieval failures=%d terminal=%t calls=%d", count, terminal, calls.Load())
	}
	return nil
}

func retryRoundup(ctx context.Context, db *store.Store) error {
	source, err := seedSource(ctx, db, "roundup-retry")
	if err != nil {
		return err
	}
	if _, err = db.SaveRawItems(ctx, []domain.RawItem{{SourceID: source, URL: "https://fixtures.invalid/roundup", Kind: domain.ItemKindRoundup, Title: "Roundup", CollectedAt: time.Now()}}); err != nil {
		return err
	}
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(r, 403, []byte("blocked")), nil
	})}
	runner := evalRunner(db, nil, client)
	for range 5 {
		if err = runner.Drain(ctx, 1); err != nil {
			return err
		}
	}
	if calls.Load() != 4 {
		return fmt.Errorf("roundup attempts=%d, expected 4", calls.Load())
	}
	return nil
}
