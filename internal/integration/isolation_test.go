//go:build integration && testdbisolation

package integration

import (
	"os"
	"testing"

	"github.com/emaori/ziba/internal/testdb"
)

func TestDatabaseIsolation(t *testing.T) {
	testdb.RunIsolation(t, testDatabase, func(t *testing.T) string {
		db := prepareTestStore(t, t.Context(), os.Getenv("ZIBA_DATABASE_URL"))
		t.Cleanup(db.Close)
		var database string
		if err := db.Pool().QueryRow(t.Context(), "SELECT current_database()").Scan(&database); err != nil {
			t.Fatal(err)
		}
		return database
	})
}
