package testdb

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestIsolationDSNsRefuseTransportChanges(t *testing.T) {
	for _, mode := range []string{"allow", "prefer", "require", "verify-ca", "verify-full"} {
		t.Run(mode, func(t *testing.T) {
			cfg, err := pgx.ParseConfig("postgres://test:secret@localhost/admin?sslmode=" + mode)
			if err != nil {
				t.Fatal(err)
			}
			forms, err := isolationDSNs(cfg)
			if err == nil || len(forms) != 0 {
				t.Fatal("constructed probe DSNs from a connection that permits or requires TLS")
			}
		})
	}
	for _, tt := range []struct{ name, dsn string }{
		{"fallback_hosts", "host=first,second user=test password=secret dbname=admin sslmode=disable"},
		{"unix_socket", "host=/var/run/postgresql user=test password=secret dbname=admin sslmode=verify-full"},
		{"drive_socket", "postgres://test:secret@localhost/admin?host=C%3A%5Cpostgres&sslmode=verify-full"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := pgx.ParseConfig(tt.dsn)
			if err != nil {
				t.Fatal(err)
			}
			if forms, err := isolationDSNs(cfg); err == nil || len(forms) != 0 {
				t.Fatal("constructed probe DSNs from an incompatible endpoint")
			}
		})
	}
	cfg, err := pgx.ParseConfig("postgres://test:secret@localhost/admin?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	forms, err := isolationDSNs(cfg)
	if err != nil || len(forms) != len(isolationCases) {
		t.Fatalf("disposable non-TLS probe forms: %d, %v", len(forms), err)
	}
	for _, dsn := range forms {
		probe, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if probe.TLSConfig != nil || len(probe.Fallbacks) != 0 || probe.Host != cfg.Host ||
			probe.Port != cfg.Port || probe.User != cfg.User || probe.Password != cfg.Password || probe.Database != cfg.Database {
			t.Fatal("probe changed the disposable endpoint, credentials or transport")
		}
	}
}

func TestAdminSnapshotDetectsNamespaceChanges(t *testing.T) {
	dsn := os.Getenv("ZIBA_DATABASE_URL")
	if dsn == "" {
		t.Skip("ZIBA_DATABASE_URL is not set; namespace checks require disposable PostgreSQL")
	}
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect disposable admin database: %v", err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	for _, change := range []string{"identity", "owner", "acl"} {
		t.Run(change, func(t *testing.T) {
			name := "testdb_probe_snapshot_" + change
			schema := pgx.Identifier{name}.Sanitize()
			exec := func(sql string) {
				t.Helper()
				if _, err := conn.Exec(t.Context(), sql); err != nil {
					t.Fatal(err)
				}
			}
			exec("CREATE SCHEMA " + schema)
			t.Cleanup(func() {
				if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
					t.Errorf("remove namespace probe: %v", err)
				}
			})
			before := adminSnapshot(t, conn, name)
			switch change {
			case "identity":
				// An empty schema can be recreated with its name and apparent
				// contents unchanged. Its identity must still expose the reset.
				exec("DROP SCHEMA " + schema + "; CREATE SCHEMA " + schema)
			case "owner":
				exec("ALTER SCHEMA " + schema + " OWNER TO pg_database_owner")
			case "acl":
				exec("GRANT USAGE ON SCHEMA " + schema + " TO PUBLIC")
			}
			if after := adminSnapshot(t, conn, name); after == before {
				t.Fatalf("admin snapshot missed namespace %s change", change)
			}
		})
	}
}
