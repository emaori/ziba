//go:build integration && testdbisolation

package integration

import (
	"os"
	"testing"
	"time"

	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/testdb"
)

func TestDatabaseIsolation(t *testing.T) {
	testdb.RunIsolation(t, testDatabase, func(t *testing.T) string {
		// The configured database and the reset integration database assign
		// different identities. Only the in-memory runner needs the credentials.
		mail := domain.Source{ID: 42, CreatedAt: time.Unix(1, 0), Type: domain.SourceTypeNewsletter,
			Name: "Mail", URL: "imap://mail.example/INBOX", Enabled: true,
			Newsletter: &domain.NewsletterOptions{Username: "reader", Password: "synthetic"}}
		db, sources := prepareTestStore(t, t.Context(), os.Getenv("ZIBA_DATABASE_URL"), []domain.Source{mail})
		t.Cleanup(db.Close)
		stored, err := db.Configuration(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(sources) != 1 || len(stored.Sources) != 1 {
			t.Fatal("expected one integration fixture")
		}
		src, row := sources[0], stored.Sources[0]
		if src.ID == mail.ID || src.ID != row.ID || src.CreatedAt.Equal(mail.CreatedAt) || !src.CreatedAt.Equal(row.CreatedAt) {
			t.Fatal("integration source did not use the destination ID and creation time")
		}
		if src.Newsletter == nil || src.Newsletter.Username != "reader" || src.Newsletter.Password != "synthetic" ||
			row.Newsletter == nil || row.Newsletter.Username != "" || row.Newsletter.Password != "" {
			t.Fatal("integration credentials must stay in memory only")
		}
		var database string
		if err := db.Pool().QueryRow(t.Context(), "SELECT current_database()").Scan(&database); err != nil {
			t.Fatal(err)
		}
		return database
	})
}
