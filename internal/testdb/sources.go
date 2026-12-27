package testdb

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/emaori/ziba/internal/domain"
)

// SeedSources creates the fixture rows that collected content references.
// Always use the destination's IDs and creation times, even for sources loaded
// from another database. Keep mailbox credentials in memory only.
func SeedSources(t *testing.T, pool *pgxpool.Pool, sources ...domain.Source) []domain.Source {
	t.Helper()
	seeded := slices.Clone(sources)
	for i := range seeded {
		src := &seeded[i]
		err := pool.QueryRow(t.Context(), `
			INSERT INTO sources (name, type, url, enabled, roundup, browser_fetch)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, created_at`,
			src.Name, src.Type, src.URL, src.Enabled, src.Roundup, src.BrowserFetch).Scan(&src.ID, &src.CreatedAt)
		if err != nil {
			t.Fatalf("seed source: %v", err)
		}
	}
	return seeded
}
