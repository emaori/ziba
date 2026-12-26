package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const startupDatabaseName = "ziba_startup_test"

func TestStartupDatabaseURL(t *testing.T) {
	for _, tt := range []struct {
		name string
		dsn  string
	}{
		{"url", "postgres://test:secret@localhost/admin?sslmode=disable"},
		{"postgresql_url", "postgresql://test:secret@localhost/admin?sslmode=disable"},
		{"dbname_override", "postgresql://test:secret@localhost/path?dbname=admin&sslmode=disable"},
		{"database_override", "postgresql://test:secret@localhost/path?database=another&sslmode=disable"},
		{"both_overrides", "postgres://test:secret@localhost/path?dbname=admin&database=another&sslmode=disable"},
		{"encoded_override", "postgres://test:secret@localhost/path?db%6eame=admin&dbname=another&sslmode=disable"},
		{"keyword_dbname", "host=localhost user=test password=secret dbname=admin sslmode=disable"},
		{"keyword_database", "host=localhost user=test password=secret database=another sslmode=disable"},
		{"keyword_both", "host=localhost user=test password=secret dbname=admin database=another sslmode=disable"},
		{"keyword_quoted", "host=localhost user=test password='quoted secret' dbname='original database' sslmode=disable  "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			target, err := startupDatabaseURL(tt.dsn)
			if err != nil {
				t.Fatal(err)
			}
			// Parse the exact string application commands receive with their pool
			// parser, rather than assigning the expected Database field directly.
			cfg, err := pgxpool.ParseConfig(target)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ConnConfig.Database != "ziba_startup_test" {
				t.Errorf("effective database = %q, want ziba_startup_test", cfg.ConnConfig.Database)
			}
			if cfg.ConnConfig.Host != "localhost" || cfg.ConnConfig.User != "test" || cfg.ConnConfig.TLSConfig != nil {
				t.Error("target changed connection settings other than the database")
			}
		})
	}
}

func startupDatabaseURL(adminURL string) (string, error) {
	return testdb.URL(adminURL, startupDatabaseName)
}

func TestStartupMigrations(t *testing.T) {
	const incomplete = "configuration is incomplete; open Ziba in a browser to finish setup"
	files, err := filepath.Glob("../../internal/store/migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("find migrations: %v", err)
	}
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = filepath.Base(file)
	}
	latest := names[len(names)-1:]
	upgrade := names[:len(names)-1]
	tests := []struct {
		name        string
		prior       []string
		configured  bool
		prepare     func(*testing.T, *pgx.Conn)
		start       func(context.Context) (*setup, error)
		wantNames   []string
		wantError   string
		wantWarning bool
		wantRunner  bool
	}{
		{name: "fresh_setup", start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerReal)
		}, wantNames: names},
		{name: "up_to_date_setup", prior: names, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerNone)
		}},
		{name: "incomplete_command", start: func(context.Context) (*setup, error) {
			return nil, run([]string{"run"})
		}, wantNames: names, wantError: incomplete},
		{name: "incomplete_run_offline", start: func(context.Context) (*setup, error) {
			return nil, run([]string{"run", "-offline"})
		}, wantNames: names, wantError: incomplete},
		{name: "configured_no_schedule", prior: names, configured: true, start: func(ctx context.Context) (*setup, error) {
			return nil, serveCmd(ctx, []string{"-addr", "invalid", "-no-schedule"})
		}, wantError: "missing port in address"},
		{name: "configured_offline", prior: upgrade, configured: true, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerOffline)
		}, wantNames: latest, wantRunner: true},
		{name: "missing_key_fallback", prior: upgrade, configured: true, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerReal)
		}, wantNames: latest, wantWarning: true, wantRunner: true},
		{name: "analyzer_failure", prior: upgrade, configured: true, start: func(ctx context.Context) (*setup, error) {
			return nil, runCmd(ctx, nil)
		}, wantNames: latest, wantError: "analysis unavailable"},
		{name: "journal_failure", prior: upgrade, configured: true, prepare: func(t *testing.T, _ *pgx.Conn) {
			file := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(file, nil, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ZIBA_MODEL_JOURNAL", "true")
			t.Setenv("ZIBA_LOG_DIR", filepath.Join(file, "journal"))
		}, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerReal)
		}, wantNames: latest, wantError: "not a directory"},
		{name: "schedule_failure", prepare: func(t *testing.T, _ *pgx.Conn) {
			t.Setenv("ZIBA_COLLECT_EVERY", "invalid")
		}, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerReal)
		}, wantNames: names, wantError: "import legacy schedule"},
		{name: "migration_failure", prepare: func(t *testing.T, conn *pgx.Conn) {
			startupSQL(t, conn, `
				CREATE FUNCTION startup_probe.fail_migration() RETURNS event_trigger LANGUAGE plpgsql AS $$
				BEGIN
					IF current_query() LIKE '%ADD COLUMN entities%' THEN
						RAISE EXCEPTION 'injected migration failure';
					END IF;
				END $$;
				CREATE EVENT TRIGGER startup_fail_migration ON ddl_command_start
				WHEN TAG IN ('ALTER TABLE') EXECUTE FUNCTION startup_probe.fail_migration();`)
		}, start: func(ctx context.Context) (*setup, error) {
			return newServeSetup(ctx, analyzerReal)
		}, wantNames: names[:1], wantError: "injected migration failure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := startupDatabase(t)
			if len(tt.prior) > 0 {
				prepareStartupSchema(t, conn, tt.prior)
			}
			if tt.configured {
				startupSQL(t, conn, `
					INSERT INTO interests(topic,priority) VALUES ('Systems',1);
					INSERT INTO sources(name,type,url,enabled) VALUES ('Fixture','rss','https://example.invalid/feed',false);
					UPDATE app_settings SET configured=true,collect_every='0s',collect_at='04:00';`)
			}
			if tt.prepare != nil {
				tt.prepare(t, conn)
			}
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(previous)
			s, err := tt.start(t.Context())
			if s != nil {
				defer s.Close()
				if (s.runner != nil) != tt.wantRunner {
					t.Errorf("runner present = %v, want %v", s.runner != nil, tt.wantRunner)
				}
				if _, readErr := s.store.Configuration(t.Context()); readErr != nil {
					t.Errorf("schema not ready for configuration: %v", readErr)
				}
			}
			if tt.wantError == "" {
				if err != nil || s == nil {
					t.Fatalf("startup = %v, %v; want usable setup", s, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("startup error = %v, want %q", err, tt.wantError)
			}
			if errors.Is(err, errAnalyzerUnavailable) != (tt.name == "analyzer_failure") {
				t.Errorf("analyzer error classification = %v", err)
			}
			assertStartupAttempts(t, conn, 1)
			applied, warnings := startupLogs(t, logs.Bytes())
			if !slices.Equal(applied, tt.wantNames) {
				t.Errorf("logged migrations = %v, want %v", applied, tt.wantNames)
			}
			wantWarnings := 0
			if tt.wantWarning {
				wantWarnings = 1
			}
			if warnings != wantWarnings {
				t.Errorf("analyzer fallback warnings = %d, want %d", warnings, wantWarnings)
			}
		})
	}
}

func TestMigrateCommandReporting(t *testing.T) {
	conn := startupDatabase(t)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	for attempt := 1; attempt <= 2; attempt++ {
		output := captureStartupOutput(t, func() error { return migrateCmd(t.Context()) })
		var names []string
		rows, err := conn.Query(t.Context(), "SELECT name FROM schema_migrations ORDER BY version")
		if err != nil {
			t.Fatal(err)
		}
		names, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		want := "schema is up to date\n"
		if attempt == 1 {
			want = "applied " + strings.Join(names, "\napplied ") + "\n"
		}
		if output != want {
			t.Errorf("migrate attempt %d output = %q, want %q", attempt, output, want)
		}
		assertStartupAttempts(t, conn, attempt)
	}
	if logs.Len() != 0 {
		t.Errorf("explicit migrate also wrote startup logs: %s", logs.Bytes())
	}
}

// Every test owns the fixed startup database on a disposable PostgreSQL server.
// The event trigger counts migrator entries, including an up-to-date no-op.
func startupDatabase(t *testing.T) *pgx.Conn {
	t.Helper()
	adminURL := os.Getenv("ZIBA_DATABASE_URL")
	if adminURL == "" {
		t.Skip("ZIBA_DATABASE_URL is not set; startup tests require disposable PostgreSQL")
	}
	cfg, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Skipf("cannot reach PostgreSQL: %v", err)
	}
	var exists bool
	if err := admin.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname='ziba_startup_test')").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		startupSQL(t, admin, "CREATE DATABASE ziba_startup_test")
	}
	admin.Close(t.Context())
	startupURL, err := startupDatabaseURL(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	target, err := pgxpool.ParseConfig(startupURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := testdb.Verify(target.ConnConfig, startupDatabaseName); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.ConnectConfig(t.Context(), target.ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	if err := testdb.Verify(conn.Config(), startupDatabaseName); err != nil {
		t.Fatal(err)
	}
	startupSQL(t, conn, `
		DROP EVENT TRIGGER IF EXISTS startup_migrations;
		DROP EVENT TRIGGER IF EXISTS startup_fail_migration;
		DROP SCHEMA IF EXISTS startup_probe CASCADE;
		DROP SCHEMA public CASCADE;
		CREATE SCHEMA public;
		CREATE SCHEMA startup_probe;
		CREATE TABLE startup_probe.attempts (id BIGSERIAL);
		CREATE FUNCTION startup_probe.count_migrations() RETURNS event_trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF current_query() LIKE '%CREATE TABLE IF NOT EXISTS schema_migrations%' THEN
				INSERT INTO startup_probe.attempts DEFAULT VALUES;
			END IF;
		END $$;
		CREATE EVENT TRIGGER startup_migrations ON ddl_command_start
		WHEN TAG IN ('CREATE TABLE') EXECUTE FUNCTION startup_probe.count_migrations();`)
	for _, key := range []string{"ZIBA_AI_PROVIDER", "OPENAI_API_KEY", "ANTHROPIC_API_KEY",
		"ZIBA_FAST_MODEL", "ZIBA_CAPABLE_MODEL", "ZIBA_FAST_EFFORT", "ZIBA_CAPABLE_EFFORT",
		"ZIBA_MODEL_JOURNAL", "ZIBA_LOG_DIR", "ZIBA_COLLECT_EVERY", "ZIBA_COLLECT_AT", "ZIBA_DIGEST_AT", "ZIBA_BROWSER_URL"} {
		t.Setenv(key, "")
	}
	t.Setenv("ZIBA_DATABASE_URL", startupURL)
	return conn
}

func prepareStartupSchema(t *testing.T, conn *pgx.Conn, names []string) {
	t.Helper()
	startupSQL(t, conn, "CREATE TABLE schema_migrations (version BIGINT PRIMARY KEY,name TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now())")
	for i, name := range names {
		sql, err := os.ReadFile(filepath.Join("../../internal/store/migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		startupSQL(t, conn, string(sql))
		if _, err := conn.Exec(t.Context(), "INSERT INTO schema_migrations(version,name) VALUES ($1,$2)", i+1, name); err != nil {
			t.Fatal(err)
		}
	}
}

func startupSQL(t *testing.T, conn *pgx.Conn, sql string) {
	t.Helper()
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func assertStartupAttempts(t *testing.T, conn *pgx.Conn, want int) {
	t.Helper()
	var got int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM startup_probe.attempts").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("migration attempts = %d, want %d", got, want)
	}
}

func startupLogs(t *testing.T, data []byte) ([]string, int) {
	t.Helper()
	var names []string
	warnings := 0
	decoder := json.NewDecoder(bytes.NewReader(data))
	for decoder.More() {
		var record struct{ Msg, Name string }
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		switch record.Msg {
		case "migration applied":
			if warnings != 0 {
				t.Error("migration reported after analyzer fallback")
			}
			names = append(names, record.Name)
		case "scheduling without analysis":
			warnings++
		}
	}
	return names, warnings
}

func captureStartupOutput(t *testing.T, command func() error) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	previous := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = previous }()
	if err := command(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}

func TestStartupDatabaseIsolation(t *testing.T) {
	testdb.RunIsolation(t, startupDatabaseName, func(t *testing.T) string {
		conn := startupDatabase(t)
		var database string
		if err := conn.QueryRow(t.Context(), "SELECT current_database()").Scan(&database); err != nil {
			t.Fatal(err)
		}
		return database
	})
}
