// Package testdb guards the fixed disposable databases used by SQL tests.
// It is imported only by test code, never by the application.
package testdb

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// URL preserves the admin connection settings while selecting a suite database.
// URL query parameters override the path in pgx; keyword aliases are resolved
// in order, so the final dbname must follow even a quoted original value.
func URL(adminDSN, database string) (string, error) {
	target := adminDSN + " dbname=" + database
	if strings.HasPrefix(adminDSN, "postgres://") || strings.HasPrefix(adminDSN, "postgresql://") {
		parsed, err := url.Parse(adminDSN)
		if err != nil {
			return "", fmt.Errorf("parse test database URL: %w", err)
		}
		parsed.Path = "/" + database
		parsed.RawPath = ""
		query, err := url.ParseQuery(parsed.RawQuery)
		if err != nil {
			return "", fmt.Errorf("parse test database query: %w", err)
		}
		query.Del("dbname")
		query.Del("database")
		parsed.RawQuery = query.Encode()
		target = parsed.String()
	}
	// Parse the exact DSN that Store.Open and command setup will consume.
	cfg, err := pgxpool.ParseConfig(target)
	if err != nil {
		return "", fmt.Errorf("parse test database target: %w", err)
	}
	if err := Verify(cfg.ConnConfig, database); err != nil {
		return "", err
	}
	return target, nil
}

// Verify must also be called on the actual pool or connection before migrating
// or resetting it. Only the four fixed suite names are disposable test targets.
func Verify(cfg *pgx.ConnConfig, database string) error {
	switch database {
	case "ziba_store_test", "ziba_job_test", "ziba_integration", "ziba_startup_test":
	default:
		return fmt.Errorf("refusing unknown test database %q", database)
	}
	if cfg == nil || cfg.Database != database {
		return fmt.Errorf("refusing unsafe test database target; want %q", database)
	}
	return nil
}
