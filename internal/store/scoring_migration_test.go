package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestArticleScoringMigrationPreservesArticles(t *testing.T) {
	db := testStore(t)
	ctx := t.Context()
	schema := pgx.Identifier{fmt.Sprintf("scoring_upgrade_%d", time.Now().UnixNano())}.Sanitize()
	if _, err := db.pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer db.pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	cfg := db.pool.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	legacy := &Store{pool: pool}
	defer legacy.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE schema_migrations(version BIGINT PRIMARY KEY,name TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations {
		if migration.version < 22 {
			if err := applyMigration(ctx, conn, migration); err != nil {
				t.Fatal(err)
			}
		}
	}
	conn.Release()
	if _, err := pool.Exec(ctx, `
		INSERT INTO sources(name,type,url,categories) VALUES ('AI feed','rss','https://example.com/feed',ARRAY['AI']);
		INSERT INTO articles(source_id,url,title,full_text,summary,categories,score,processed_at,archived_at,input_tokens)
		VALUES (1,'https://example.com/old','Keep title','Keep body','Keep summary',ARRAY['AI'],95,now(),now(),123);
		INSERT INTO digests(date,threshold) VALUES ('2026-12-06',60);
		INSERT INTO digest_articles(digest_id,article_id,ordinal) VALUES (1,1,1);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	assertCount(t, legacy, `SELECT count(*) FROM articles WHERE id=1 AND title='Keep title' AND full_text='Keep body' AND summary='Keep summary'
		AND processed_at IS NOT NULL AND archived_at IS NOT NULL AND input_tokens=123 AND categories=ARRAY['AI']
		AND relevance IS NULL AND reading_value IS NULL AND score IS NULL`, 1)
	assertCount(t, legacy, `SELECT count(*) FROM digest_articles WHERE article_id=1 AND ordinal=1`, 1)
	assertCount(t, legacy, `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='sources' AND column_name='categories'`, 0)
	if applied, err := legacy.Migrate(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("repeat migration: %v, %v", applied, err)
	}
	for _, tt := range []struct{ relevance, value, priority int }{{60, 90, 81}, {90, 60, 69}, {60, 10, 25}, {60, 85, 78}, {100, 0, 30}} {
		var priority int
		if err := pool.QueryRow(ctx, `UPDATE articles SET relevance=$1,reading_value=$2 WHERE id=1 RETURNING score`, tt.relevance, tt.value).Scan(&priority); err != nil {
			t.Fatal(err)
		}
		if priority != tt.priority {
			t.Errorf("priority(%d,%d) = %d, want %d", tt.relevance, tt.value, priority, tt.priority)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE articles SET reading_value=101 WHERE id=1`); err == nil {
		t.Error("out-of-range reading value accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE articles SET relevance=-1 WHERE id=1`); err == nil {
		t.Error("out-of-range relevance accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE articles SET reading_value=NULL WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, legacy, `SELECT count(*) FROM articles WHERE id=1 AND score IS NULL`, 1)
}
