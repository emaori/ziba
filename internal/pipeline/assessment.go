package pipeline

import (
	"fmt"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
)

// assessmentResponse is shared by the providers so both decode and validate
// the same contract. Reading value can explicitly be unknown.
type assessmentResponse struct {
	Categories     []string              `json:"categories"`
	Entities       []string              `json:"entities"`
	Tone           string                `json:"tone"`
	ContentQuality domain.ContentQuality `json:"content_quality"`
	ContentReason  string                `json:"content_reason"`
	Relevance      *int                  `json:"relevance"`
	ReadingValue   *int                  `json:"reading_value"`
	Reason         string                `json:"reason"`
}

func (r assessmentResponse) assessment(a domain.Article, interests config.Interests, used Usage) (Assessment, error) {
	if r.Relevance == nil {
		return Assessment{}, fmt.Errorf("assessment response has no relevance")
	}
	switch r.ContentQuality {
	case domain.ContentComplete, domain.ContentLimited, domain.ContentMismatched, domain.ContentUnavailable:
	default:
		return Assessment{}, fmt.Errorf("assessment response has invalid content quality %q", r.ContentQuality)
	}
	known := make(map[string]bool, len(interests.Topics))
	for _, topic := range interests.Topics {
		known[topic.Topic] = true
	}
	categories := make([]string, 0, maxCategories)
	for _, category := range r.Categories {
		if known[category] && len(categories) < maxCategories {
			categories = append(categories, category)
			known[category] = false
		}
	}
	as := Assessment{
		Categories: categories, Entities: r.Entities, Tone: r.Tone,
		ContentQuality: normalizedContentQuality(r.ContentQuality, a.FullText),
		ContentReason:  r.ContentReason, Relevance: domain.ClampScore(domain.RelevanceScore(*r.Relevance)),
		Reason: r.Reason, Usage: used,
	}
	if r.ReadingValue != nil && as.ContentQuality != domain.ContentMismatched && as.ContentQuality != domain.ContentUnavailable {
		value := domain.ClampScore(domain.RelevanceScore(*r.ReadingValue))
		as.ReadingValue = &value
	}
	return markTruncatedContent(a, as), nil
}
