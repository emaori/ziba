package store

import (
	"context"
	"fmt"
	"time"

	"github.com/emaori/ziba/internal/domain"
)

type ReadingCount struct {
	ID                    int64
	Name                  string
	Date                  time.Time
	Published, High, Read int
}

func (r ReadingCount) Share() string {
	if r.Published == 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(r.High)/float64(r.Published))
}

type Activity struct {
	ReadingCount
	Active                   int
	Days, Sources, Interests []ReadingCount
}

// Separate publication and mark events. A reader can finish an older story
// today. Aggregate before expanding by topic so overlapping groups never
// inflate totals. Dates use the same PostgreSQL calendar as By day.
func (s *Store) ReadingActivity(ctx context.Context, period, minimum int, interests []string) (Activity, error) {
	var result Activity
	if period != 7 && period != 30 {
		return result, fmt.Errorf("invalid reading period")
	}
	rows, err := s.pool.Query(ctx, `
 WITH events AS (
 SELECT published_at::date AS day, source_id, categories, true AS published,
 score >= $2 AND categories && $3::text[] AS high
 FROM articles WHERE published_at >= current_date - ($1::int - 1) AND published_at < current_date + 1
 UNION ALL
 SELECT archived_at::date, source_id, categories, false, false
 FROM articles WHERE archived_at >= current_date - ($1::int - 1) AND archived_at < current_date + 1
 ), calendar AS (SELECT current_date - n AS day FROM generate_series(0,$1::int-1) n)
 SELECT 'day',0::bigint,'',calendar.day,count(*) FILTER (WHERE published),
 count(*) FILTER (WHERE high),count(*) FILTER (WHERE NOT published)
 FROM calendar LEFT JOIN events USING(day) GROUP BY calendar.day
 UNION ALL
 SELECT 'source',s.id,s.name,NULL,count(*) FILTER (WHERE published),
 count(*) FILTER (WHERE high),count(*) FILTER (WHERE NOT published)
 FROM sources s LEFT JOIN events ON s.id=source_id GROUP BY s.id
 UNION ALL
 SELECT 'interest',i.id,i.topic,NULL,count(*) FILTER (WHERE published),
 count(*) FILTER (WHERE high),count(*) FILTER (WHERE NOT published)
 FROM interests i LEFT JOIN events ON i.topic=ANY(categories)
 WHERE i.topic=ANY($3::text[]) GROUP BY i.id
 ORDER BY 4,3,2`, period, minimum, interests)
	if err != nil {
		return result, fmt.Errorf("query reading activity: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var group string
		var day *time.Time
		var count ReadingCount
		if err := rows.Scan(&group, &count.ID, &count.Name, &day, &count.Published, &count.High, &count.Read); err != nil {
			return result, err
		}
		switch group {
		case "day":
			count.Date = *day
			result.Days = append(result.Days, count)
			if count.Read > 0 {
				result.Active++
			}
			result.Published += count.Published
			result.High += count.High
			result.Read += count.Read
		case "source":
			result.Sources = append(result.Sources, count)
		case "interest":
			result.Interests = append(result.Interests, count)
		}
	}
	return result, rows.Err()
}

type ActivityQuery struct {
	Period, Minimum, Offset int
	Interests               []string
	Group, Metric           string
	ID                      int64
}

// ActivityArticles loads at most one page of summaries, never article bodies.
// Only constant predicates and orderings are interpolated into the SQL.
func (s *Store) ActivityArticles(ctx context.Context, q ActivityQuery) ([]domain.Article, error) {
	if q.Period != 7 && q.Period != 30 || q.Offset < 0 || q.ID <= 0 {
		return nil, fmt.Errorf("invalid activity page")
	}
	group := "a.source_id=$2"
	if q.Group == "interests" {
		group = "EXISTS (SELECT 1 FROM interests i WHERE i.id=$2 AND i.topic=ANY(a.categories) AND i.topic=ANY($3::text[]))"
	} else if q.Group != "sources" {
		return nil, fmt.Errorf("invalid activity group")
	}
	date := "a.published_at"
	order := "a.published_at DESC"
	switch q.Metric {
	case "read":
		date = "a.archived_at"
		order = "a.archived_at DESC"
	case "high":
		order = "a.score DESC, a.published_at DESC"
	case "published":
	default:
		return nil, fmt.Errorf("invalid activity metric")
	}
	// An undated article may still have a recent mark. Keep that missing
	// publication date distinct from collection time in Statistics.
	// Project the same PostgreSQL calendar dates as the aggregates. Ordering
	// still uses the original timestamps, including within a single day.
	const fields = articleIdentity + "a.published_at::date" + articleDetails
	rows, err := s.pool.Query(ctx, `SELECT `+fields+`, a.archived_at::date, '' AS body
 FROM articles a JOIN sources s ON s.id=a.source_id
 WHERE `+group+` AND `+date+` >= current_date - ($1::int - 1) AND `+date+` < current_date + 1
 AND ($4::boolean=false OR (a.score >= $5 AND a.categories && $3::text[]))
 ORDER BY `+order+`,a.id DESC LIMIT 10 OFFSET $6`, q.Period, q.ID, q.Interests, q.Metric == "high", q.Minimum, q.Offset)
	if err != nil {
		return nil, fmt.Errorf("query activity articles: %w", err)
	}
	return collectArchivable(rows, "activity")
}
