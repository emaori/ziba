package collect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"

	"github.com/emaori/ziba/internal/domain"
)

// RSS collects from RSS and Atom feeds. Both formats, and the several dialects
// of each, are handled by gofeed: parsing them by hand is a well-known way to
// lose an afternoon.
type RSS struct {
	client  *http.Client
	browser FeedBrowser
	log     *slog.Logger
}

// NewRSS builds the feed collector.
func NewRSS(client *http.Client, browser FeedBrowser, log *slog.Logger) *RSS {
	return &RSS{client: client, browser: browser, log: log}
}

// Type implements domain.Collector.
func (c *RSS) Type() domain.SourceType { return domain.SourceTypeRSS }

// Collect fetches the feed and returns one raw item per entry. The text of each
// item is whatever the feed carried, which is usually an excerpt — the full
// text is retrieved later, following the link.
func (c *RSS) Collect(ctx context.Context, src domain.Source) (domain.Collection, error) {
	var feed *gofeed.Feed
	if src.BrowserFetch {
		if c.browser == nil {
			return domain.Collection{}, fmt.Errorf("browser feed fetching is enabled but no browser client is configured")
		}
		body, err := c.browser.Fetch(ctx, src.URL)
		if err != nil {
			return domain.Collection{}, err
		}
		feed, err = gofeed.NewParser().Parse(bytes.NewReader(body))
		if err != nil {
			return domain.Collection{}, fmt.Errorf("parse browser feed %s: %w", src.URL, err)
		}
	} else {
		resp, err := get(ctx, c.client, src.URL)
		if err != nil {
			return domain.Collection{}, err
		}
		defer resp.Body.Close()

		feed, err = gofeed.NewParser().Parse(resp.Body)
		if err != nil {
			return domain.Collection{}, fmt.Errorf("parse feed %s: %w", src.URL, err)
		}
	}

	now := time.Now().UTC()
	items := make([]domain.RawItem, 0, len(feed.Items))
	var problems, recoveries []domain.ProcessingProblem

	for _, entry := range feed.Items {
		item, err := c.toRawItem(src, entry, now)
		if err != nil {
			// One malformed entry must not cost the whole feed.
			c.log.Warn("skipping feed entry", "source", src.Name, "title", entry.Title, "error", err)
			if !errors.Is(err, errSkipItem) {
				problems = append(problems, domain.ProcessingProblem{SourceID: src.ID, InputKey: feedEntryKey(entry), Stage: "source_parsing", Reason: "Feed entry has an invalid or unsupported article URL", Fallback: "Skip malformed entry and continue collecting the feed",
					Materials: []domain.ReportMaterial{{Kind: "Raw input", Title: entry.Title, URL: entry.Link, Text: firstNonEmpty(entry.Content, entry.Description)}}})
			}
			continue
		}
		items = append(items, item)
		recoveries = append(recoveries, domain.ProcessingProblem{SourceID: src.ID, InputKey: feedEntryKey(entry), Stage: "source_parsing"})
	}
	return domain.Collection{Items: items, Problems: problems, Recoveries: recoveries}, nil
}

func (c *RSS) toRawItem(src domain.Source, entry *gofeed.Item, now time.Time) (domain.RawItem, error) {
	if entry.Link == "" {
		return domain.RawItem{}, fmt.Errorf("%w: no link", errSkipItem)
	}
	url, err := domain.NormalizeURL(entry.Link)
	if err != nil {
		return domain.RawItem{}, err
	}

	published := now
	if entry.PublishedParsed != nil {
		published = entry.PublishedParsed.UTC()
	} else if entry.UpdatedParsed != nil {
		// Some feeds only carry an update date; it is a better guess than now.
		published = entry.UpdatedParsed.UTC()
	}

	// A roundup feed's entries are issues, not articles: they are marked so the
	// expansion stage opens them instead of the full-text stage storing them.
	kind := domain.ItemKindArticle
	if src.Roundup {
		kind = domain.ItemKindRoundup
	}

	return domain.RawItem{
		SourceID:    src.ID,
		Kind:        kind,
		Title:       strings.TrimSpace(entry.Title),
		URL:         url,
		Author:      firstAuthor(entry),
		PublishedAt: published,
		CollectedAt: now,
		Text:        firstNonEmpty(entry.Content, entry.Description),
	}, nil
}

func firstAuthor(entry *gofeed.Item) string {
	for _, a := range entry.Authors {
		if a != nil && strings.TrimSpace(a.Name) != "" {
			return strings.TrimSpace(a.Name)
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func feedEntryKey(entry *gofeed.Item) string {
	key := entry.GUID
	if key == "" {
		key = entry.Link
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}
