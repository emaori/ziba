package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
)

func TestStringSliceStoresOmittedValuesAsEmptyArray(t *testing.T) {
	if got := stringSlice(nil); got == nil || len(got) != 0 {
		t.Fatalf("stringSlice(nil) = %#v, want non-nil empty slice", got)
	}
	want := []string{"LLMs", "agents"}
	if got := stringSlice(want); !reflect.DeepEqual(got, want) {
		t.Fatalf("stringSlice(values) = %#v, want %#v", got, want)
	}
}

func TestInterestThresholdPersistence(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	// Exercise the schema default independently of testStore's reset value.
	if _, err := db.pool.Exec(ctx, `UPDATE app_settings SET threshold=DEFAULT WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	load := func() Configuration {
		t.Helper()
		cfg, err := db.Configuration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load()
	if cfg.Configured || cfg.Interests.Threshold != 60 {
		t.Fatalf("fresh setup = %+v, want unconfigured with threshold 60", cfg.Interests)
	}
	cfg.Interests.Topics = []config.Interest{{Topic: "AI", Priority: 1}}
	if err := db.FinishSetup(ctx, cfg.Interests, draftSources(), false); err != nil {
		t.Fatal(err)
	}
	cfg = load()
	if !cfg.Configured || cfg.Interests.Threshold != 60 {
		t.Fatalf("completed setup = %+v, want configured with threshold 60", cfg.Interests)
	}
	cfg.Interests.Threshold = 0
	if err := db.SaveConfiguration(ctx, cfg.Interests, nil); err != nil {
		t.Fatal(err)
	}
	got := load()
	if !got.Configured || got.Interests.Threshold != 0 {
		t.Fatalf("saved interests = %+v, want configured with threshold 0", got.Interests)
	}
}

func TestConfigurationPreservesExistingSourceData(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	sourceID := seedSource(t, db, "existing")
	articleID := seedArticle(t, db, sourceID, "https://example.com/article", 80, []string{"AI"}, now())

	interests := config.Interests{Threshold: 65, Topics: []config.Interest{{Topic: "AI", Priority: 1, Note: "Practical work"}}}
	sources := []domain.Source{{ID: sourceID, Name: "Renamed", Type: domain.SourceTypeRSS, URL: "https://example.com/existing", Enabled: true}}
	if err := db.SaveConfiguration(ctx, interests, sources); err != nil {
		t.Fatalf("SaveConfiguration: %v", err)
	}

	got, err := db.Configuration(ctx)
	if err != nil {
		t.Fatalf("Configuration: %v", err)
	}
	if !got.Configured || got.Interests.Threshold != 65 || len(got.Interests.Topics) != 1 {
		t.Errorf("configuration = %+v", got)
	}
	if len(got.Sources) != 1 || got.Sources[0].ID != sourceID || got.Sources[0].Name != "Renamed" {
		t.Errorf("sources = %+v", got.Sources)
	}
	var storedSource int64
	if err := db.pool.QueryRow(ctx, `SELECT source_id FROM articles WHERE id=$1`, articleID).Scan(&storedSource); err != nil {
		t.Fatalf("read article: %v", err)
	}
	if storedSource != sourceID {
		t.Errorf("article source = %d, want preserved %d", storedSource, sourceID)
	}
}

func TestNewsletterCredentialsRoundTripInternally(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	interests := config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "AI", Priority: 1}}}
	sources := []domain.Source{{Name: "Mail", Type: domain.SourceTypeNewsletter, URL: "imaps://mail.example/INBOX", Enabled: true, Newsletter: &domain.NewsletterOptions{Folder: "INBOX", Username: "reader", Password: "secret", LookBackDays: 2}}}
	if err := db.SaveConfiguration(ctx, interests, sources); err != nil {
		t.Fatalf("SaveConfiguration: %v", err)
	}
	got, err := db.Configuration(ctx)
	if err != nil {
		t.Fatalf("Configuration: %v", err)
	}
	if got.Sources[0].Newsletter.Username != "reader" || got.Sources[0].Newsletter.Password != "secret" {
		t.Error("newsletter credentials were not retained for collection")
	}
}

func TestBrowserFetchRoundTripsForRSSSource(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	interests := config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "Systems", Priority: 1}}}
	sources := []domain.Source{{
		Name: "Protected feed", Type: domain.SourceTypeRSS,
		URL: "https://example.com/feed", Enabled: true, BrowserFetch: true,
	}}
	if err := db.SaveConfiguration(ctx, interests, sources); err != nil {
		t.Fatalf("SaveConfiguration: %v", err)
	}
	got, err := db.Configuration(ctx)
	if err != nil {
		t.Fatalf("Configuration: %v", err)
	}
	if len(got.Sources) != 1 || !got.Sources[0].BrowserFetch {
		t.Fatalf("sources = %+v, want browser fetch enabled", got.Sources)
	}
}

func TestBrowserFetchIsRSSOnly(t *testing.T) {
	src, err := ValidateSourceInput(SourceInput{
		Name: "Mail", Type: "newsletter", URL: "imaps://mail.example",
		Enabled: true, BrowserFetch: true, Username: "reader", Password: "secret",
	}, nil)
	if err != nil {
		t.Fatalf("ValidateSourceInput: %v", err)
	}
	if src.BrowserFetch {
		t.Error("newsletter retained the RSS-only browser flag")
	}
}

func TestSourceInputRejectsUnsupportedTypes(t *testing.T) {
	for _, typ := range []string{"pdf", "website", "unsupported", ""} {
		t.Run(typ, func(t *testing.T) {
			_, err := ValidateSourceInput(SourceInput{
				Name: "Unsupported", Type: typ, URL: "https://example.com/source",
			}, nil)
			if err == nil || err.Error() != "type must be RSS or newsletter" {
				t.Fatalf("ValidateSourceInput type %q: got %v, want type validation error", typ, err)
			}
		})
	}
}

func TestFreshDatabaseRejectsUnsupportedSourceTypes(t *testing.T) {
	db := testStore(t)
	for _, typ := range []string{"pdf", "website", "unsupported"} {
		for _, enabled := range []bool{true, false} {
			if _, err := db.pool.Exec(context.Background(), `
				INSERT INTO sources (name, type, url, enabled)
				VALUES ('Invalid', $1, 'https://example.com/source', $2)`, typ, enabled); err == nil {
				t.Errorf("database accepted type %q with enabled=%v", typ, enabled)
			}
		}
	}
}

func TestLinkwardenSecretsArePreservedWhenFormsLeaveThemBlank(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	first := linkwarden.Configuration{Enabled: true, URL: "https://links.example", Auth: linkwarden.AuthCredentials, Username: "reader", Password: "secret-password"}
	if err := db.SaveLinkwarden(ctx, first); err != nil {
		t.Fatalf("SaveLinkwarden: %v", err)
	}
	first.Password = ""
	if err := db.SaveLinkwarden(ctx, first); err != nil {
		t.Fatalf("SaveLinkwarden blank password: %v", err)
	}
	got, err := db.Configuration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Linkwarden.Password != "secret-password" || got.Linkwarden.Username != "reader" {
		t.Errorf("Linkwarden configuration = %+v", got.Linkwarden)
	}
}

func TestScheduleImportsOnceThenBelongsToDatabase(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	if _, err := db.pool.Exec(ctx, `UPDATE app_settings SET collect_every=NULL, collect_at=NULL WHERE singleton`); err != nil {
		t.Fatalf("clear schedule: %v", err)
	}
	if err := db.InitializeSchedule(ctx, "3h", "05:30"); err != nil {
		t.Fatalf("InitializeSchedule: %v", err)
	}
	if err := db.InitializeSchedule(ctx, "not-a-duration", "not-a-time"); err != nil {
		t.Fatalf("second InitializeSchedule: %v", err)
	}
	got, err := db.Configuration(ctx)
	if err != nil {
		t.Fatalf("Configuration: %v", err)
	}
	if got.Schedule.Every != 3*time.Hour || got.Schedule.At.String() != "05:30" {
		t.Fatalf("imported schedule = %v at %v, want 3h at 05:30", got.Schedule.Every, got.Schedule.At)
	}

	want, _ := config.ParseCollectionSchedule("8h", "06:15")
	if err := db.SaveSchedule(ctx, want); err != nil {
		t.Fatalf("SaveSchedule: %v", err)
	}
	got, err = db.Configuration(ctx)
	if err != nil {
		t.Fatalf("Configuration after save: %v", err)
	}
	if got.Schedule != want {
		t.Errorf("saved schedule = %+v, want %+v", got.Schedule, want)
	}
}

func TestFinishSetupQueuesFirstCollectionOnce(t *testing.T) {
	db := testStore(t)
	ctx := context.Background()
	interests := config.Interests{Threshold: 60, Topics: []config.Interest{{Topic: "AI", Priority: 1}}}
	if err := db.FinishSetup(ctx, interests, draftSources(), true); err != nil {
		t.Fatalf("FinishSetup: %v", err)
	}
	running, _, err := db.CollectionState(ctx)
	if err != nil || !running {
		t.Fatalf("state before scheduler claim = %v, %v; want collecting", running, err)
	}
	requested, err := db.ClaimCollectionRequest(ctx)
	if err != nil || !requested {
		t.Fatalf("first claim = %v, %v; want true", requested, err)
	}
	requested, err = db.ClaimCollectionRequest(ctx)
	if err != nil || requested {
		t.Fatalf("second claim = %v, %v; want false", requested, err)
	}
	running, _, err = db.CollectionState(ctx)
	if err != nil || !running {
		t.Fatalf("state after request is claimed = %v, %v; want collecting", running, err)
	}
	db.EndCollection()
	running, _, err = db.CollectionState(ctx)
	if err != nil || running {
		t.Fatalf("state after collection ends = %v, %v; want idle", running, err)
	}
}

func now() time.Time { return time.Now() }

func draftSources() []domain.Source {
	return []domain.Source{{Name: "Draft", Type: domain.SourceTypeRSS, URL: "https://example.invalid/feed", Enabled: true}}
}
