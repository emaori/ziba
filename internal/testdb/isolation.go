package testdb

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// isolationCases names the supported DSN forms exercised against PostgreSQL.
// Keep required SQL evidence in sync when changing these identities.
var isolationCases = []string{
	"url", "postgresql_url", "dbname_override", "database_override",
	"both_overrides", "encoded_override", "keyword_dbname", "keyword_database",
	"keyword_both", "keyword_quoted",
}

// RunIsolation exercises a suite's real migration/reset helper without sources
// or providers. Every form initially selects the original admin database. Its
// schema and marker must survive while setup selects the fixed suite database.
func RunIsolation(t *testing.T, database string, setup func(*testing.T) string) {
	t.Helper()
	adminDSN := os.Getenv("ZIBA_DATABASE_URL")
	if adminDSN == "" {
		t.Skip("ZIBA_DATABASE_URL is not set; isolation tests require disposable PostgreSQL")
	}
	cfg, err := pgx.ParseConfig(adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	forms, err := isolationDSNs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	switch cfg.Database {
	case "ziba_store_test", "ziba_job_test", "ziba_integration", "ziba_startup_test":
		t.Fatal("isolation tests require a separate admin database")
	}
	admin, err := pgx.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Skipf("cannot reach disposable PostgreSQL: %v", err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })
	// Each package owns a separate probe so ordinary packages can run in parallel.
	schemaName := "testdb_probe_" + database
	schema := pgx.Identifier{schemaName}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema+"; CREATE TABLE "+schema+".marker (value text); INSERT INTO "+schema+".marker VALUES ('original admin data')"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("remove isolation probe: %v", err)
		}
	})
	for i, name := range isolationCases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ZIBA_DATABASE_URL", forms[i])
			before := adminSnapshot(t, admin, schemaName)
			defer func() {
				if after := adminSnapshot(t, admin, schemaName); after != before {
					t.Error("original admin database schema changed")
				}
				var marker string
				var count int
				if err := admin.QueryRow(context.Background(), "SELECT count(*), coalesce(min(value), '') FROM "+schema+".marker").Scan(&count, &marker); err != nil || count != 1 || marker != "original admin data" {
					t.Errorf("original admin marker changed: count=%d, value=%q, %v", count, marker, err)
				}
			}()
			if got := setup(t); got != database {
				t.Fatalf("connected database = %q, want %q", got, database)
			}
		})
	}
}

// These probes reserialize credentials for one disposable TCP endpoint. Refuse
// TLS or fallback endpoints before constructing any alternative DSN, rather than
// silently weakening the requested transport. Ordinary suite targets use URL,
// which preserves the original connection settings without this restriction.
func isolationDSNs(cfg *pgx.ConnConfig) ([]string, error) {
	network, _ := pgconn.NetworkAddress(cfg.Host, cfg.Port)
	if cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 || network != "tcp" {
		return nil, fmt.Errorf("refusing isolation probes: use a single disposable TCP endpoint with sslmode=disable")
	}
	u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		User: url.UserPassword(cfg.User, cfg.Password), Path: "/" + cfg.Database, RawQuery: "sslmode=disable"}
	base := u.String()
	u.Scheme = "postgresql"
	postgresql := u.String()
	u.Path = "/unused_path"
	query := "&dbname=" + url.QueryEscape(cfg.Database)
	database := "&database=" + url.QueryEscape(cfg.Database)
	keyword := fmt.Sprintf("host=%s port=%d user=%s password=%s sslmode=disable", quote(cfg.Host), cfg.Port, quote(cfg.User), quote(cfg.Password))
	return []string{
		base, postgresql, u.String() + query, u.String() + database,
		u.String() + query + database,
		u.String() + "&db%6eame=" + url.QueryEscape(cfg.Database) + "&dat%61base=" + url.QueryEscape(cfg.Database),
		keyword + " dbname=" + quote(cfg.Database), keyword + " database=" + quote(cfg.Database),
		keyword + " dbname=" + quote(cfg.Database) + " database=" + quote(cfg.Database),
		keyword + " dbname=" + quote(cfg.Database) + "  ",
	}, nil
}

func quote(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

func adminSnapshot(t *testing.T, conn *pgx.Conn, schemaName string) string {
	t.Helper()
	var snapshot string
	err := conn.QueryRow(context.Background(), `
		WITH namespaces AS (
		 SELECT oid, nspname, nspowner, nspacl FROM pg_namespace
		 WHERE NOT starts_with(nspname, 'pg_') AND nspname <> 'information_schema'
		 AND (NOT starts_with(nspname, 'testdb_probe_') OR nspname=$1)
		)
		SELECT jsonb_build_object(
		 'schemas', (SELECT jsonb_agg(ROW(oid,nspname,nspowner,nspacl)::text ORDER BY nspname) FROM namespaces),
		 'relations', (SELECT jsonb_agg(ROW(n.nspname,c.relname,c.relkind)::text ORDER BY n.nspname,c.relname)
		  FROM pg_class c JOIN namespaces n ON n.oid=c.relnamespace),
		 'columns', (SELECT jsonb_agg(ROW(n.nspname,c.relname,a.attname,a.atttypid,a.atttypmod,a.attnotnull)::text ORDER BY n.nspname,c.relname,a.attnum)
		  FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN namespaces n ON n.oid=c.relnamespace
		  WHERE a.attnum>0 AND NOT a.attisdropped),
		 'event_triggers', (SELECT jsonb_agg(ROW(evtname,evtevent,evtenabled)::text ORDER BY evtname) FROM pg_event_trigger)
		)::text`, schemaName).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
