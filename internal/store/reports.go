package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/emaori/ziba/internal/domain"
	"github.com/jackc/pgx/v5"
)

func problemKey(p domain.ProcessingProblem) string {
	input := fmt.Sprintf("source:%d", p.SourceID)
	switch {
	case p.RawItemID != 0:
		input = fmt.Sprintf("raw:%d", p.RawItemID)
	case p.ArticleID != 0:
		input = fmt.Sprintf("article:%d", p.ArticleID)
	case p.MessageKey != "":
		input = "message:" + p.MessageKey
	case p.InputKey != "":
		input = "input:" + p.InputKey
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s", p.SourceID, p.Stage, input))))
}

// RecordProblem records the first failure immediately and atomically appends
// every subsequent occurrence. Callers handle reporting errors independently
// from ingestion so that diagnostics cannot block unrelated work.
func (s *Store) RecordProblem(ctx context.Context, p domain.ProcessingProblem) (int64, error) {
	return s.recordReport(ctx, p, "automatic", "")
}

func ValidReportType(kind string) bool {
	switch kind {
	case "article_text", "summary", "interests", "other":
		return true
	}
	return false
}

func (s *Store) ReportArticle(ctx context.Context, articleID int64, kind, explanation string) (int64, error) {
	if !ValidReportType(kind) {
		return 0, fmt.Errorf("invalid report type")
	}
	a, err := s.Article(ctx, articleID)
	if err != nil {
		return 0, err
	}
	return s.recordReport(ctx, domain.ProcessingProblem{SourceID: a.SourceID, ArticleID: a.ID, Stage: kind}, "user", explanation)
}

func (s *Store) recordReport(ctx context.Context, p domain.ProcessingProblem, origin, explanation string) (int64, error) {
	var sourceName string
	if err := s.pool.QueryRow(ctx, `SELECT name FROM sources WHERE id=$1`, p.SourceID).Scan(&sourceName); err != nil {
		return 0, err
	}
	var messageID int64
	if p.MessageKey != "" {
		if err := s.pool.QueryRow(ctx, `SELECT id FROM newsletter_messages WHERE source_id=$1 AND message_key=$2`, p.SourceID, p.MessageKey).Scan(&messageID); err != nil {
			return 0, err
		}
	}
	materials, err := s.reportMaterials(ctx, messageID, p.RawItemID, p.ArticleID)
	if err != nil {
		return 0, err
	}
	for _, current := range p.Materials {
		replaced := false
		for i, retained := range materials {
			if retained.Kind == current.Kind && retained.ID == current.ID {
				materials[i] = current
				replaced = true
				break
			}
		}
		if !replaced {
			materials = append(materials, current)
		}
	}
	data, err := json.Marshal(materials)
	if err != nil {
		return 0, err
	}
	title := sourceName
	rank := 0
	for _, material := range materials {
		priority := map[string]int{"Newsletter message": 1, "Raw input": 2, "Article": 3}[material.Kind]
		if material.Title != "" && priority >= rank {
			title, rank = material.Title, priority
		}
	}
	var key any
	if origin == "automatic" {
		key = problemKey(p)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO reports
  (group_key,origin,stage,source_id,source_name,message_id,raw_item_id,article_id,title,explanation)
  VALUES ($1,$2,$3,$4,$5,NULLIF($6,0),NULLIF($7,0),NULLIF($8,0),$9,$10)
  ON CONFLICT (group_key) DO UPDATE SET last_seen=GREATEST(reports.last_seen,EXCLUDED.last_seen), first_seen=LEAST(reports.first_seen,EXCLUDED.first_seen), occurrences=reports.occurrences+1,
   recovered_at=NULL, title=EXCLUDED.title
  RETURNING id`, key, origin, p.Stage, p.SourceID, sourceName, messageID, p.RawItemID, p.ArticleID, title, explanation).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("save report: %w", err)
	}
	kind := "failure"
	if origin == "user" {
		kind = "user"
	}
	_, err = tx.Exec(ctx, `INSERT INTO report_events (report_id,kind,reason,fallback,classification,evidence,materials)
  VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, kind, domain.SafeDiagnostic(p.Reason), domain.SafeDiagnostic(p.Fallback), p.Classification, domain.SafeDiagnostic(p.Evidence), data)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit(ctx)
}

// RecoverProblem preserves occurrence history and closure state. An ordinary
// success without an earlier failure creates no report or event.
func (s *Store) RecoverProblem(ctx context.Context, p domain.ProcessingProblem) error {
	_, err := s.pool.Exec(ctx, `WITH recovered AS (
  UPDATE reports SET recovered_at=now()
  WHERE group_key=$1 AND recovered_at IS NULL RETURNING id
 ) INSERT INTO report_events (report_id,kind,reason)
 SELECT id,'recovery','A later attempt succeeded' FROM recovered`, problemKey(p))
	return err
}

const reportColumns = `r.id,r.source_id,COALESCE(r.raw_item_id,0),
 COALESCE(r.article_id,(SELECT article_id FROM article_origins WHERE raw_item_id=r.raw_item_id),0),
 COALESCE(r.message_id,0),r.source_name,r.title,r.origin,r.stage,r.explanation,
 r.first_seen,r.last_seen,r.occurrences,r.closed_at,r.recovered_at`

func scanReport(row interface{ Scan(...any) error }) (domain.Report, error) {
	var r domain.Report
	err := row.Scan(&r.ID, &r.SourceID, &r.RawItemID, &r.ArticleID, &r.MessageID, &r.SourceName, &r.Title, &r.Origin, &r.Stage, &r.Explanation,
		&r.FirstSeen, &r.LastSeen, &r.Occurrences, &r.ClosedAt, &r.RecoveredAt)
	return r, err
}

func (s *Store) Reports(ctx context.Context, f domain.ReportFilter) ([]domain.Report, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT `+reportColumns+` FROM reports r
 WHERE ($1='' OR ($1='open' AND r.closed_at IS NULL) OR ($1='closed' AND r.closed_at IS NOT NULL))
 AND ($2='' OR r.origin=$2) AND ($3::bigint=0 OR r.source_id=$3)
 ORDER BY r.last_seen DESC,r.id DESC LIMIT $4 OFFSET $5`, f.Status, f.Origin, f.SourceID, f.Limit, max(f.Offset, 0))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Report, error) { return scanReport(row) })
}

// SourceCollectionFailures returns only the latest unresolved collection
// report for each requested source, in the same order used by Reports.
func (s *Store) SourceCollectionFailures(ctx context.Context, sourceIDs []int64) (map[int64]int64, error) {
	selected := make(map[int64]int64)
	if len(sourceIDs) == 0 {
		return selected, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (source_id) source_id, id
        FROM reports WHERE source_id = ANY($1) AND stage = 'collection'
          AND closed_at IS NULL AND recovered_at IS NULL
        ORDER BY source_id, last_seen DESC, id DESC`, sourceIDs)
	if err != nil {
		return nil, fmt.Errorf("read source collection reports: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sourceID, reportID int64
		if err := rows.Scan(&sourceID, &reportID); err != nil {
			return nil, err
		}
		selected[sourceID] = reportID
	}
	return selected, rows.Err()
}

func (s *Store) ReportSources(ctx context.Context) ([]domain.ReportSource, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.id,s.name FROM sources s WHERE EXISTS (SELECT 1 FROM reports r WHERE r.source_id=s.id) ORDER BY s.name,s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ReportSource, error) {
		var s domain.ReportSource
		err := row.Scan(&s.ID, &s.Name)
		return s, err
	})
}

func (s *Store) Report(ctx context.Context, id int64) (domain.ReportDetail, error) {
	r, err := scanReport(s.pool.QueryRow(ctx, `SELECT `+reportColumns+` FROM reports r WHERE r.id=$1`, id))
	if err != nil {
		return domain.ReportDetail{}, err
	}
	detail := domain.ReportDetail{Report: r}
	rows, err := s.pool.Query(ctx, `SELECT occurred_at,kind,reason,fallback,classification,evidence,materials FROM report_events WHERE report_id=$1 ORDER BY id`, id)
	if err != nil {
		return detail, err
	}
	detail.Events, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ReportEvent, error) {
		var e domain.ReportEvent
		var data []byte
		err := row.Scan(&e.At, &e.Kind, &e.Reason, &e.Fallback, &e.Classification, &e.Evidence, &data)
		if err == nil {
			err = json.Unmarshal(data, &e.Materials)
		}
		return e, err
	})
	if err != nil {
		return detail, err
	}
	detail.Materials, err = s.reportMaterials(ctx, r.MessageID, r.RawItemID, r.ArticleID)
	return detail, err
}

func (s *Store) CloseReport(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE reports SET closed_at=COALESCE(closed_at,now()) WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// Resolve all known provenance, including article associations created after
// the failure and other newsletters that supplied a duplicate article.
func (s *Store) reportMaterials(ctx context.Context, messageID, rawID, articleID int64) ([]domain.ReportMaterial, error) {
	rows, err := s.pool.Query(ctx, `
 WITH inputs AS (
  SELECT id FROM raw_items WHERE id=$2
  UNION SELECT raw_item_id FROM newsletter_message_items WHERE message_id=$1
  UNION SELECT raw_item_id FROM article_origins WHERE article_id=$3
 ), messages AS (
  SELECT id FROM newsletter_messages WHERE id=$1
  UNION SELECT message_id FROM newsletter_message_items WHERE raw_item_id IN (SELECT id FROM inputs)
 ), outputs AS (
  SELECT id FROM articles WHERE id=$3
  UNION SELECT article_id FROM article_origins WHERE raw_item_id IN (SELECT id FROM inputs)
 )
 SELECT 'Newsletter message',id,title,'',text,'','{}'::text[],'','','' FROM newsletter_messages WHERE id IN (SELECT id FROM messages)
 UNION ALL SELECT 'Raw input',id,title,url,text,'','{}'::text[],'','','' FROM raw_items WHERE id IN (SELECT id FROM inputs)
 UNION ALL SELECT 'Article',id,title,url,full_text,summary,categories,content_quality,content_quality_reason,score_reason FROM articles WHERE id IN (SELECT id FROM outputs)
 ORDER BY 1,2`, messageID, rawID, articleID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.ReportMaterial, error) {
		var m domain.ReportMaterial
		err := row.Scan(&m.Kind, &m.ID, &m.Title, &m.URL, &m.Text, &m.Summary, &m.Interests, &m.ContentQuality, &m.ContentReason, &m.ScoreReason)
		m.ContentReason = domain.SafeDiagnostic(m.ContentReason)
		m.ScoreReason = domain.SafeDiagnostic(m.ScoreReason)
		return m, err
	})
}
