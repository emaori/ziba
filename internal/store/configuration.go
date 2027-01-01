package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/linkwarden"
)

// Configuration is the complete user-owned configuration used by one run.
type Configuration struct {
	Configured bool
	Interests  config.Interests
	Sources    []domain.Source
	Schedule   config.CollectionSchedule
	Linkwarden linkwarden.Configuration
}

// InitializeSchedule imports the retired environment settings exactly once.
// Empty legacy values become the current defaults. Concurrent starts are safe:
// the first update fills both NULL columns and later calls leave them alone.
func (s *Store) InitializeSchedule(ctx context.Context, legacyEvery, legacyAt string) error {
	var initialized bool
	if err := s.pool.QueryRow(ctx, `
		SELECT collect_every IS NOT NULL AND collect_at IS NOT NULL
		FROM app_settings WHERE singleton`).Scan(&initialized); err != nil {
		return fmt.Errorf("check collection schedule: %w", err)
	}
	if initialized {
		return nil
	}
	schedule, err := config.ParseCollectionSchedule(legacyEvery, legacyAt)
	if err != nil {
		return fmt.Errorf("import legacy schedule: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE app_settings
		SET collect_every=COALESCE(collect_every, $1),
		    collect_at=COALESCE(collect_at, $2), updated_at=now()
		WHERE singleton`, schedule.Every.String(), schedule.At.String())
	if err != nil {
		return fmt.Errorf("initialize collection schedule: %w", err)
	}
	return nil
}

// SaveSchedule validates and stores the live collection schedule.
func (s *Store) SaveSchedule(ctx context.Context, schedule config.CollectionSchedule) error {
	validated, err := config.ParseCollectionSchedule(schedule.Every.String(), schedule.At.String())
	if err != nil {
		return err
	}
	var paused *string
	if schedule.Every == 0 && schedule.PausedEvery != 0 {
		if schedule.PausedEvery < time.Minute {
			return fmt.Errorf("invalid paused interval")
		}
		value := schedule.PausedEvery.String()
		paused = &value
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE app_settings SET collect_every=$1, collect_at=$2, paused_every=$3, updated_at=now()
		WHERE singleton`, validated.Every.String(), validated.At.String(), paused)
	if err != nil {
		return fmt.Errorf("save collection schedule: %w", err)
	}
	return nil
}

// SaveSetupInterests persists the first wizard step without enabling Ziba.
func (s *Store) SaveSetupInterests(ctx context.Context, interests config.Interests) error {
	if len(interests.Topics) > 0 {
		if err := config.ValidateInterests(interests); err != nil {
			return err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := requireDraft(ctx, tx); err != nil {
		return err
	}
	if err := writeInterests(ctx, tx, interests); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE app_settings SET threshold=$1, updated_at=now() WHERE singleton`, interests.Threshold); err != nil {
		return fmt.Errorf("save setup threshold: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit setup interests: %w", err)
	}
	return nil
}

// SaveSetupSources persists wizard source drafts without enabling Ziba.
func (s *Store) SaveSetupSources(ctx context.Context, interests config.Interests, sources []domain.Source) error {
	return s.saveConfiguration(ctx, interests, sources, false, false, true)
}

// DeleteSetupSource removes a draft created before setup completed. Collection
// cannot run in setup mode, so a draft source cannot own collected articles.
// The configured guard keeps this operation unavailable after setup.
func (s *Store) DeleteSetupSource(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM sources
		WHERE id=$1 AND NOT (SELECT configured FROM app_settings WHERE singleton)
 AND NOT EXISTS (SELECT FROM raw_items WHERE source_id=$1)`, id)
	if err != nil {
		return fmt.Errorf("delete setup source: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("setup source not found")
	}
	return nil
}

// Configuration returns one consistent snapshot from PostgreSQL.
func (s *Store) Configuration(ctx context.Context) (Configuration, error) {
	var out Configuration
	var every, at, paused sql.NullString
	if err := s.pool.QueryRow(ctx, `
		SELECT configured, threshold, collect_every, collect_at, paused_every,
		       linkwarden_enabled, linkwarden_url, linkwarden_auth,
		       linkwarden_username, linkwarden_password, linkwarden_token
		FROM app_settings WHERE singleton`).Scan(
		&out.Configured, &out.Interests.Threshold, &every, &at, &paused,
		&out.Linkwarden.Enabled, &out.Linkwarden.URL, &out.Linkwarden.Auth,
		&out.Linkwarden.Username, &out.Linkwarden.Password, &out.Linkwarden.Token); err != nil {
		return out, fmt.Errorf("read application settings: %w", err)
	}
	if every.Valid && at.Valid {
		var err error
		out.Schedule, err = config.ParseCollectionSchedule(every.String, at.String)
		if err != nil {
			return out, fmt.Errorf("read collection schedule: %w", err)
		}
	}

	if paused.Valid && out.Schedule.Every == 0 {
		var err error
		out.Schedule.PausedEvery, err = time.ParseDuration(paused.String)
		if err != nil {
			return out, fmt.Errorf("read paused schedule: %w", err)
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic, priority, subtopics, note
		FROM interests ORDER BY position, id`)
	if err != nil {
		return out, fmt.Errorf("query interests: %w", err)
	}
	out.Interests.Topics, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (config.Interest, error) {
		var interest config.Interest
		err := row.Scan(&interest.ID, &interest.Topic, &interest.Priority, &interest.Subtopics, &interest.Note)
		return interest, err
	})
	if err != nil {
		return out, fmt.Errorf("read interests: %w", err)
	}

	rows, err = s.pool.Query(ctx, `
		SELECT id, name, type, url, enabled, created_at, roundup, browser_fetch,
		       collect_from, newsletter_folder, newsletter_username,
		       newsletter_password, newsletter_days, newsletter_max
		FROM sources WHERE type IN ('rss', 'newsletter') ORDER BY CASE WHEN NOT (SELECT configured FROM app_settings WHERE singleton) THEN id END, name, id`)
	if err != nil {
		return out, fmt.Errorf("query configured sources: %w", err)
	}
	out.Sources, err = pgx.CollectRows(rows, scanConfiguredSource)
	if err != nil {
		return out, fmt.Errorf("read configured sources: %w", err)
	}
	return out, nil
}

// SaveLinkwarden stores the integration independently from article collection
// configuration. Blank secret fields preserve the existing write-only values.
func (s *Store) SaveLinkwarden(ctx context.Context, in linkwarden.Configuration) error {
	var password, token string
	if err := s.pool.QueryRow(ctx, `
		SELECT linkwarden_password, linkwarden_token
		FROM app_settings WHERE singleton`).Scan(&password, &token); err != nil {
		return fmt.Errorf("read Linkwarden secrets: %w", err)
	}
	if in.Password == "" {
		in.Password = password
	}
	if in.Token == "" {
		in.Token = token
	}
	if err := in.Validate(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE app_settings
		SET linkwarden_enabled=$1, linkwarden_url=$2, linkwarden_auth=$3,
		    linkwarden_username=$4, linkwarden_password=$5,
		    linkwarden_token=$6, updated_at=now()
		WHERE singleton`, in.Enabled, strings.TrimRight(strings.TrimSpace(in.URL), "/"),
		in.Auth, strings.TrimSpace(in.Username), in.Password, strings.TrimSpace(in.Token))
	if err != nil {
		return fmt.Errorf("save Linkwarden configuration: %w", err)
	}
	return nil
}

func scanConfiguredSource(row pgx.CollectableRow) (domain.Source, error) {
	var src domain.Source
	var sourceType, collectFrom, folder, username, password string
	var days, maxMessages int
	err := row.Scan(&src.ID, &src.Name, &sourceType, &src.URL, &src.Enabled,
		&src.CreatedAt, &src.Roundup, &src.BrowserFetch, &collectFrom, &folder,
		&username, &password, &days, &maxMessages)
	if err != nil {
		return src, err
	}
	src.Type = domain.SourceType(sourceType)
	src.CollectFrom, err = config.ParseCollectFrom(collectFrom)
	if err != nil {
		return src, err
	}
	if src.Type == domain.SourceTypeNewsletter {
		src.Newsletter = &domain.NewsletterOptions{
			Folder: folder, Username: username, Password: password,
			LookBackDays: days, MaxMessages: maxMessages,
		}
	}
	return src, nil
}

// SaveConfiguration atomically replaces interests and upserts sources. Source
// IDs are retained by their natural key, preserving every existing article.
func (s *Store) SaveConfiguration(ctx context.Context, interests config.Interests, sources []domain.Source) error {
	return s.saveConfiguration(ctx, interests, sources, true, false, false)
}

// FinishSetup enables Ziba and optionally queues one immediate first run in the
// same transaction, so a restart between those actions cannot lose the request.
func (s *Store) FinishSetup(ctx context.Context, interests config.Interests, sources []domain.Source, collectNow bool) error {
	if len(sources) == 0 {
		return fmt.Errorf("add at least one source")
	}
	return s.saveConfiguration(ctx, interests, sources, true, collectNow, true)
}

func (s *Store) saveConfiguration(ctx context.Context, interests config.Interests, sources []domain.Source, configured, collectNow, setup bool) error {
	if err := config.ValidateInterests(interests); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin configuration update: %w", err)
	}
	defer tx.Rollback(ctx)

	if setup {
		if err := requireDraft(ctx, tx); err != nil {
			return err
		}
	}
	if err := writeInterests(ctx, tx, interests); err != nil {
		return err
	}
	keep := make([]int64, 0, len(sources))
	for _, src := range sources {
		collectFrom := formatCollectFrom(src.CollectFrom)
		folder, username, password, days, maxMessages := "", "", "", 1, 0
		if src.Newsletter != nil {
			folder, username, password = src.Newsletter.Folder, src.Newsletter.Username, src.Newsletter.Password
			days, maxMessages = src.Newsletter.LookBackDays, src.Newsletter.MaxMessages
		}
		// Only an unused draft may change its natural key in place. Once a
		// source has history the old record stays attached to its articles.
		if !configured && src.ID > 0 {
			if _, err := tx.Exec(ctx, `UPDATE sources SET type=$2,url=$3,browser_fetch=$4,roundup=$5 WHERE id=$1
 AND NOT EXISTS (SELECT FROM articles WHERE source_id=$1)
 AND NOT EXISTS (SELECT FROM raw_items WHERE source_id=$1)
 AND NOT EXISTS (SELECT FROM newsletter_messages WHERE source_id=$1)
 AND NOT EXISTS (SELECT FROM reports WHERE source_id=$1)`, src.ID, src.Type, src.URL, src.BrowserFetch, src.Roundup); err != nil {
				return fmt.Errorf("update draft address: %w", err)
			}
		}
		var id int64
		err := tx.QueryRow(ctx, `
			INSERT INTO sources
			    (name, type, url, enabled, roundup, browser_fetch, collect_from,
			     newsletter_folder, newsletter_username, newsletter_password,
			     newsletter_days, newsletter_max)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (type, url) DO UPDATE SET
			    name=EXCLUDED.name, enabled=EXCLUDED.enabled,
			    roundup=EXCLUDED.roundup,
			    browser_fetch=EXCLUDED.browser_fetch,
			    collect_from=EXCLUDED.collect_from,
			    newsletter_folder=EXCLUDED.newsletter_folder,
			    newsletter_username=EXCLUDED.newsletter_username,
			    newsletter_password=EXCLUDED.newsletter_password,
			    newsletter_days=EXCLUDED.newsletter_days,
			    newsletter_max=EXCLUDED.newsletter_max
			RETURNING id`, src.Name, string(src.Type), src.URL, src.Enabled,
			src.Roundup, src.BrowserFetch, collectFrom, folder, username, password,
			days, maxMessages).Scan(&id)
		if err != nil {
			return fmt.Errorf("save source %q: %w", src.Name, err)
		}
		keep = append(keep, id)
	}
	if len(keep) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE sources SET enabled=FALSE WHERE enabled AND NOT (id=ANY($1))`, keep); err != nil {
			return fmt.Errorf("disable removed sources: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE app_settings SET configured=$2, threshold=$1,
		collection_requested=collection_requested OR $3, updated_at=now()
		WHERE singleton`, interests.Threshold, configured, collectNow); err != nil {
		return fmt.Errorf("save application settings: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit configuration: %w", err)
	}
	return nil
}

// stringSlice translates an omitted form list into PostgreSQL's empty array
// rather than SQL NULL.
func stringSlice(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// ClaimCollectionRequest atomically consumes the one-time request made by the
// setup wizard. Only one scheduler can receive true.
func (s *Store) ClaimCollectionRequest(ctx context.Context) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE app_settings SET collection_requested=FALSE
		WHERE singleton AND configured AND collection_requested`)
	if err != nil {
		return false, fmt.Errorf("claim collection request: %w", err)
	}
	claimed := tag.RowsAffected() == 1
	if claimed {
		s.collectionRunning.Store(true)
	}
	return claimed, nil
}

func formatCollectFrom(value domain.CollectFrom) string {
	switch {
	case value.All:
		return "all"
	case !value.Date.IsZero():
		return value.Date.Format(time.DateOnly)
	case value.Grace > 0 && value.Grace%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", int(value.Grace/(24*time.Hour)))
	case value.Grace > 0:
		return value.Grace.String()
	default:
		return ""
	}
}

// SourceInput is the write model used by setup and Settings forms.
type SourceInput struct {
	ID                             int64
	Name, Type, URL, CollectFrom   string
	Enabled, Roundup, BrowserFetch bool
	Folder, Username, Password     string
	Days, MaxMessages              int
}

// ValidateSourceInput converts a form into the same domain model used by jobs.
func ValidateSourceInput(in SourceInput, existing *domain.Source) (domain.Source, error) {
	if strings.TrimSpace(in.Name) == "" {
		return domain.Source{}, fmt.Errorf("name is required")
	}
	typ := domain.SourceType(in.Type)
	if typ != domain.SourceTypeRSS && typ != domain.SourceTypeNewsletter {
		return domain.Source{}, fmt.Errorf("type must be RSS or newsletter")
	}
	address, err := config.SourceAddress(typ, in.URL)
	if err != nil {
		return domain.Source{}, err
	}
	var cf domain.CollectFrom
	if typ == domain.SourceTypeRSS {
		cf, err = config.ParseCollectFrom(in.CollectFrom)
		if err != nil {
			return domain.Source{}, fmt.Errorf("collect from: %w", err)
		}
	}
	if in.Roundup && typ != domain.SourceTypeRSS {
		in.Roundup = false
	}
	if in.BrowserFetch && typ != domain.SourceTypeRSS {
		in.BrowserFetch = false
	}
	src := domain.Source{ID: in.ID, Name: strings.TrimSpace(in.Name), Type: typ, URL: address, Enabled: in.Enabled, Roundup: in.Roundup, BrowserFetch: in.BrowserFetch, CollectFrom: cf}
	if typ == domain.SourceTypeNewsletter {
		folder := strings.TrimSpace(in.Folder)
		if folder == "" {
			folder = "INBOX"
		}
		src.URL = strings.TrimSuffix(address, "/") + "/" + url.PathEscape(folder)
		username, password := in.Username, in.Password
		if existing != nil && existing.Newsletter != nil {
			if username == "" {
				username = existing.Newsletter.Username
			}
			if password == "" {
				password = existing.Newsletter.Password
			}
		}
		if username == "" || password == "" {
			return domain.Source{}, fmt.Errorf("newsletter username and password are required")
		}
		days := in.Days
		if days == 0 {
			days = config.DefaultNewsletterDays
		}
		if days < 0 {
			return domain.Source{}, fmt.Errorf("newsletter days cannot be negative")
		}
		if in.MaxMessages < 0 {
			return domain.Source{}, fmt.Errorf("maximum messages cannot be negative")
		}
		src.Newsletter = &domain.NewsletterOptions{Folder: folder, Username: username, Password: password, LookBackDays: days, MaxMessages: in.MaxMessages}
	}
	return src, nil
}

func requireDraft(ctx context.Context, tx pgx.Tx) error {
	var configured bool
	if err := tx.QueryRow(ctx, `SELECT configured FROM app_settings WHERE singleton FOR UPDATE`).Scan(&configured); err != nil {
		return err
	}
	if configured {
		return fmt.Errorf("setup already completed")
	}
	return nil
}

// Keep each existing row's identity across edits and remove only dropped rows.
func writeInterests(ctx context.Context, tx pgx.Tx, interests config.Interests) error {
	keep := make([]int64, 0, len(interests.Topics))
	for _, v := range interests.Topics {
		if v.ID != 0 {
			keep = append(keep, v.ID)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM interests WHERE NOT (id=ANY($1))`, keep); err != nil {
		return err
	}
	for position, v := range interests.Topics {
		args := []any{v.Topic, v.Priority, stringSlice(v.Subtopics), v.Note, position}
		if v.ID == 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO interests (topic,priority,subtopics,note,position) VALUES ($1,$2,$3,$4,$5)`, args...); err != nil {
				return err
			}
		} else {
			result, err := tx.Exec(ctx, `UPDATE interests SET topic=$1,priority=$2,subtopics=$3,note=$4,position=$5 WHERE id=$6`, append(args, v.ID)...)
			if err != nil {
				return err
			}
			if result.RowsAffected() != 1 {
				return fmt.Errorf("interest changed, reload and try again")
			}
		}
	}
	return nil
}
