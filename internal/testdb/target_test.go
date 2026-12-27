package testdb

import (
	"maps"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestURL(t *testing.T) {
	for _, database := range []string{"ziba_store_test", "ziba_job_test", "ziba_integration", "ziba_startup_test"} {
		t.Run(database, func(t *testing.T) {
			for _, tt := range []struct{ name, dsn string }{
				{"url", "postgres://test:secret@localhost/admin?sslmode=disable&application_name=test+suite&pool_max_conns=3&connect_timeout=2"},
				{"postgresql_url", "postgresql://test:secret@localhost/admin?sslmode=disable"},
				{"dbname_override", "postgres://test:secret@localhost/path?dbname=admin&sslmode=disable"},
				{"database_override", "postgresql://test:secret@localhost/path?database=admin&sslmode=disable"},
				{"both_overrides", "postgres://test:secret@localhost/path?dbname=admin&database=another&sslmode=disable"},
				{"encoded_override", "postgres://test:secret@localhost/orig%69nal?db%6eame=admin&dat%61base=another&dbname=other&sslmode=disable"},
				{"keyword_dbname", "host=localhost user=test password=secret dbname=admin sslmode=disable"},
				{"keyword_database", "host=localhost user=test password=secret database=admin sslmode=disable"},
				{"keyword_both", "host=localhost user=test password=secret dbname=admin database=another sslmode=disable"},
				{"keyword_quoted", "host=localhost user=test password='quoted \\'secret\\\\' dbname='original database' sslmode=disable  "},
			} {
				t.Run(tt.name, func(t *testing.T) {
					target, err := URL(tt.dsn, database)
					if err != nil {
						t.Fatal(err)
					}
					cfg, err := pgxpool.ParseConfig(target)
					if err != nil {
						t.Fatal(err)
					}
					if cfg.ConnConfig.Database != database {
						t.Fatalf("effective database = %q, want %q", cfg.ConnConfig.Database, database)
					}
					original, err := pgxpool.ParseConfig(tt.dsn)
					if err != nil {
						t.Fatal(err)
					}
					if cfg.ConnConfig.Host != original.ConnConfig.Host || cfg.ConnConfig.Port != original.ConnConfig.Port ||
						cfg.ConnConfig.User != original.ConnConfig.User || cfg.ConnConfig.Password != original.ConnConfig.Password ||
						cfg.ConnConfig.TLSConfig != nil || cfg.MaxConns != original.MaxConns ||
						!maps.Equal(cfg.ConnConfig.RuntimeParams, original.ConnConfig.RuntimeParams) ||
						cfg.ConnConfig.ConnectTimeout != original.ConnConfig.ConnectTimeout {
						t.Fatal("target changed connection settings other than the database")
					}
				})
			}
		})
	}
}

func TestVerify(t *testing.T) {
	for _, database := range []string{"ziba_store_test", "ziba_job_test", "ziba_integration", "ziba_startup_test"} {
		t.Run(database, func(t *testing.T) {
			cfg, err := pgx.ParseConfig("host=localhost dbname=" + database)
			if err != nil {
				t.Fatal(err)
			}
			if err := Verify(cfg, database); err != nil {
				t.Fatal(err)
			}
			other := "ziba_store_test"
			if other == database {
				other = "ziba_job_test"
			}
			for _, wrong := range []string{"admin", "", "ziba_store_test_other", other} {
				cfg, err := pgx.ParseConfig("host=localhost dbname=" + wrong)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Database = wrong
				if Verify(cfg, database) == nil {
					t.Fatalf("accepted database %q", wrong)
				}
			}
			if Verify(nil, database) == nil {
				t.Fatal("accepted missing configuration")
			}
		})
	}
	if _, err := URL("host=localhost dbname=admin", "admin"); err == nil {
		t.Fatal("accepted a target outside the fixed suite databases")
	}
	for _, invalid := range []string{"postgres://localhost/admin?dbname=%zz", "host=localhost dbname='unterminated"} {
		if _, err := URL(invalid, "ziba_store_test"); err == nil {
			t.Fatalf("accepted malformed connection string %q", invalid)
		}
	}
}
