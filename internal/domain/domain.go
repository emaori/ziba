// Package domain holds the core types of Ziba: the vocabulary every other
// package speaks. It depends on nothing but the standard library, so any
// package can import it without creating an import cycle.
package domain

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// SourceType identifies the kind of origin a Source is, and therefore which
// Collector knows how to read it.
type SourceType string

const (
	SourceTypeRSS        SourceType = "rss"
	SourceTypeNewsletter SourceType = "newsletter"
)

// Source is a configured origin of content: an RSS feed or a newsletter mailbox.
type Source struct {
	ID      int64
	Name    string
	Type    SourceType
	URL     string
	Enabled bool

	// CreatedAt is when this source was first seen. It is set by the database on
	// first insert and never touched again, which is what makes it a stable
	// anchor for CollectFrom.
	CreatedAt time.Time

	// CollectFrom bounds how much history a source contributes.
	CollectFrom CollectFrom

	// Roundup marks a feed whose entries are not articles but issues of a link
	// digest: each entry points at a page that lists other people's articles.
	// Such a feed is read one level deeper — the entry is kept as provenance and
	// the links it leads to become the articles.
	//
	// It cannot be detected reliably from the feed itself, so it is configured.
	Roundup bool

	// BrowserFetch retrieves this feed through the optional Firefox sidecar.
	// It is an explicit compatibility escape hatch for publishers that reject
	// ordinary feed readers, and is valid only for RSS sources.
	BrowserFetch bool

	// Newsletter carries the database-owned settings only a mailbox needs,
	// and is nil otherwise.
	Newsletter *NewsletterOptions
}

// DefaultCollectGrace limits a new source's initial backlog.
const DefaultCollectGrace = 7 * 24 * time.Hour

// CollectFrom says how far back a source may reach.
//
// The cutoff is anchored to when the source was first seen, not to now. That is
// deliberate: a rolling window would silently discard everything older than the
// window whenever collection had been paused, so an outage would compound into
// lost articles. A fixed anchor costs only what the source's own window dropped.
type CollectFrom struct {
	// Grace is how far before the source was first seen to accept. Ignored when
	// Date is set or All is true.
	Grace time.Duration

	// Date is an absolute cutoff, and wins over Grace when set.
	Date time.Time

	// All disables the filter, accepting whatever the source offers.
	All bool
}

// Cutoff returns the earliest publication date this source accepts, and whether
// any filtering applies at all.
func (c CollectFrom) Cutoff(firstSeen time.Time) (time.Time, bool) {
	switch {
	case c.All:
		return time.Time{}, false
	case !c.Date.IsZero():
		return c.Date, true
	case c.Grace > 0:
		return firstSeen.Add(-c.Grace), true
	default:
		return firstSeen.Add(-DefaultCollectGrace), true
	}
}

// Accepts reports whether an item is recent enough for this source.
//
// An item with no date is accepted. Collectors substitute the collection time
// when a source gives no date, so this is mostly theoretical — but the choice
// matters: letting a little through is better than silently discarding content
// because a publisher omitted a timestamp.
func (c CollectFrom) Accepts(firstSeen, published time.Time) bool {
	cutoff, filtering := c.Cutoff(firstSeen)
	if !filtering || published.IsZero() {
		return true
	}
	return !published.Before(cutoff)
}

// NewsletterOptions describes a mailbox of newsletters.
//
// Newsletters are read as link aggregators: the email is a list of links with
// short blurbs, and the value is in the articles it points at.
type NewsletterOptions struct {
	Folder string
	// Username and Password are populated from database-owned configuration.
	// They are never rendered back into the web UI.
	Username string
	Password string

	// LookBackDays defines the recent window read on every run. It must exceed
	// the collection interval; deduplication handles messages seen more than once.
	LookBackDays int

	// MaxMessages caps how many emails one run reads.
	MaxMessages int
}

// ItemKind says whether a collected item is destined to become an article.
type ItemKind string

const (
	// ItemKindArticle is the default: the item becomes an Article.
	ItemKindArticle ItemKind = "article"

	// ItemKindRoundup is a page that lists other people's articles: one issue of
	// a link digest. It is fetched once so its links can become article
	// candidates, and the issue is retained after expansion.
	ItemKindRoundup ItemKind = "roundup"
)

// Outcome says what became of a collected item once the pipeline finished with
// it. An empty outcome means it has not finished — or, for rows collected
// before outcomes were recorded, that nobody knows.
type Outcome string

const (
	// OutcomeStored: the item became an article that did not exist before.
	OutcomeStored Outcome = "stored"

	// OutcomeDuplicate: the article was already known under the same address,
	// often because another source had already published the same link.
	OutcomeDuplicate Outcome = "duplicate"

	// OutcomeSkipped: the link led somewhere deliberately not stored — a video,
	// most often, reached through a newsletter's redirect.
	OutcomeSkipped Outcome = "skipped"

	// OutcomeExpanded: a roundup issue that was opened for the links it holds.
	OutcomeExpanded Outcome = "expanded"
)

// RawItem is a freshly collected element, before any AI processing.
type RawItem struct {
	ID          int64
	SourceID    int64
	Kind        ItemKind
	Title       string
	URL         string
	Author      string
	PublishedAt time.Time
	CollectedAt time.Time

	// Text is whatever the source itself supplied, before anything was fetched
	// from the article's own page. What that amounts to varies enormously, and
	// it is stored exactly as given rather than cleaned up:
	//
	//   - a feed gives whatever it chose to publish, as markup. That ranges from
	//     one sentence to the entire post — measured across the configured
	//     feeds, from about 50 characters to 27,000.
	//   - a newsletter essay carries the email body as plain text.
	//   - a link extracted from a newsletter has none: only the page it points
	//     at can supply the text.
	//
	// For an article it is a fallback, read when the article's page is fetched and
	// used only if that fetch fails — which is what keeps a blocked publisher
	// from costing an entry entirely. Newsletter messages are retained separately.
	Text string
}

// NewsletterMessage is a retained email and the article candidates extracted from it.
// Key is scoped to SourceID and does not depend on the source's display name.
type NewsletterMessage struct {
	Classification       string
	ClassificationReason string
	Evidence             string
	ParseError           string
	SourceID             int64
	Key                  string
	Title                string
	Author               string
	PublishedAt          time.Time
	CollectedAt          time.Time
	Text                 string
	Items                []RawItem
}

// Collection keeps processing inputs separate from retained email messages.
type Collection struct {
	Recoveries []ProcessingProblem
	Problems   []ProcessingProblem
	Items      []RawItem
	Messages   []NewsletterMessage
}

// RelevanceScore expresses how relevant an article is to the configured
// interests, from 0 to 100.
type RelevanceScore int

// AnalysisTextLimit is the maximum article body sent to an AI model, measured
// in Unicode code points. The reader also uses it to explain input clipping.
const AnalysisTextLimit = 64_000

// ContentQuality records whether the text retrieved for an article can support
// an ordinary summary. It is deliberately separate from Summary: display code
// must not guess reliability from prose written by a model.
type ContentQuality string

const (
	ContentComplete    ContentQuality = "complete"
	ContentLimited     ContentQuality = "limited"
	ContentMismatched  ContentQuality = "mismatched"
	ContentUnavailable ContentQuality = "unavailable"
)

// Article is the central entity: a normalized, processed item. Its identity is
// URL, normalized at collection time, never the title — two sources may publish
// the same story under different headlines, and the same headline may be reused
// by different articles.
type Article struct {
	ID       int64
	SourceID int64

	// SourceName is filled in by queries that join the source, because every
	// screen that shows an article shows where it came from. It is display
	// data, not part of the article's identity.
	SourceName string

	Title       string
	URL         string
	Author      string
	PublishedAt time.Time
	CollectedAt time.Time
	FullText    string

	// Filled in by the AI pipeline.
	Categories           []string
	Entities             []string
	Tone                 string
	Summary              string
	ContentQuality       ContentQuality
	ContentQualityReason string

	// Nil components mean that assessment evidence is unavailable, or that
	// this article predates the current scoring policy.
	Relevance    *RelevanceScore
	ReadingValue *RelevanceScore
	// Score is reading priority; ReadingValue distinguishes unknown from zero.
	Score       RelevanceScore
	ScoreReason string
	AnalyzedAt  time.Time

	// InputTokens and OutputTokens are what the analysis cost, summed over the
	// assessment and the summary. Zero for an article analyzed offline, which
	// is a true answer rather than a missing one: that run cost nothing.
	InputTokens  int
	OutputTokens int

	// ArchivedAt is when the reader marked this read. While it is set the
	// article is out of circulation: gone from the interest tabs and from the
	// daily selection, though still present in the day-by-day view, which shows
	// everything on purpose.
	ArchivedAt time.Time
}

// Archived reports whether the reader has marked this article read.
func (a Article) Archived() bool { return !a.ArchivedAt.IsZero() }

// LimitedOverview reports whether Summary was produced without a complete,
// trustworthy article body.
func (a Article) LimitedOverview() bool {
	return a.Summary != "" && a.ContentQuality != "" && a.ContentQuality != ContentComplete
}

// HasReadableText reports whether the stored body should be shown to a reader.
// Mismatched text belongs to another page or an index and is more misleading
// than an honest retrieval notice.
func (a Article) HasReadableText() bool {
	return strings.TrimSpace(a.FullText) != "" &&
		a.ContentQuality != ContentMismatched && a.ContentQuality != ContentUnavailable
}

// HasOriginal reports whether there is somewhere else to read this.
//
// Usually there is, and the reader offers it. An essay sent by email has no
// external original — the email is the article — and its address is the
// synthetic one that identifies the message, which no browser can open.
func (a Article) HasOriginal() bool {
	u, err := url.Parse(a.URL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// Digest is the daily selection of the most relevant articles, ranked by score.
// Only the date part of Date is meaningful.
type Digest struct {
	Read     int // Eligible members of this snapshot already marked read.
	Date     time.Time
	Articles []Article
}

// Collector knows how to collect from one type of Source. Adding support for a
// new type of source means implementing this interface, not changing the
// pipeline.
//
// Implementations must respect ctx: collection is I/O-bound and runs on a
// schedule, so a slow source has to be cancellable.
type Collector interface {
	// Type reports which SourceType this collector handles.
	Type() SourceType

	// Collect reads the source and returns what it found. Returning zero items
	// with a nil error is normal: it means nothing new was published.
	Collect(ctx context.Context, src Source) (Collection, error)
}
