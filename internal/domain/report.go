package domain

import (
	"regexp"
	"strings"
	"time"
)

// ProcessingProblem identifies one input and stage. Repeated failures share a
// report; recovery and the reader's decision to close it are independent.
type ProcessingProblem struct {
	SourceID, RawItemID, ArticleID int64
	MessageKey, InputKey           string
	Stage, Reason, Fallback        string
	Classification, Evidence       string
	Materials                      []ReportMaterial
}

// ReportMaterial is a snapshot of input or output, without source credentials.
type ReportMaterial struct {
	Kind, Title, URL, Text, Summary string
	ID                              int64
	Interests                       []string
	ContentQuality, ContentReason   string
	ScoreReason                     string
}

func ArticleMaterial(a Article) ReportMaterial {
	return ReportMaterial{Kind: "Article", ID: a.ID, Title: a.Title, URL: a.URL,
		Text: a.FullText, Summary: a.Summary, Interests: a.Categories,
		ContentQuality: string(a.ContentQuality), ContentReason: SafeDiagnostic(a.ContentQualityReason),
		ScoreReason: SafeDiagnostic(a.ScoreReason)}
}

type Report struct {
	ID, SourceID, RawItemID, ArticleID, MessageID int64
	SourceName, Title, Origin, Stage, Explanation string
	FirstSeen, LastSeen                           time.Time
	Occurrences                                   int
	ClosedAt, RecoveredAt                         *time.Time
}

type ReportEvent struct {
	At                       time.Time
	Kind, Reason, Fallback   string
	Classification, Evidence string
	Materials                []ReportMaterial
}

type ReportDetail struct {
	Report
	Events    []ReportEvent
	Materials []ReportMaterial
}

type ReportFilter struct {
	Status, Origin string
	SourceID       int64
	Limit, Offset  int
}

type ReportSource struct {
	ID   int64
	Name string
}

var diagnosticAddress = regexp.MustCompile(`(?i)(?:https?|imaps?)://[^\s<>"']+|[\w.+-]+@[\w.-]+\.[a-z]{2,}`)
var diagnosticSecret = regexp.MustCompile(`(?i)(?:bearer\s+\S+|(?:password|token|api[_-]?key|authorization|username)\s*[:=]\s*\S+)|[a-zA-Z0-9_+/=-]{40,}`)

// SafeDiagnostic keeps transport errors useful without copying subscriber URLs,
// mailbox identities or opaque credentials into the diagnostic history.
func SafeDiagnostic(s string) string {
	s = diagnosticAddress.ReplaceAllString(s, "[address omitted]")
	s = diagnosticSecret.ReplaceAllString(s, "[credential omitted]")
	return strings.ToValidUTF8(s, "�")
}
