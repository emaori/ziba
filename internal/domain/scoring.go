package domain

// ReadingPriority combines two independent assessments. The database uses
// the same integer formula in its generated score column (migration 0022).
// Half points round up to the nearest integer; components are bounded first.
func ReadingPriority(relevance, readingValue RelevanceScore) RelevanceScore {
	relevance = ClampScore(relevance)
	readingValue = ClampScore(readingValue)
	return (3*relevance + 7*readingValue + 5) / 10
}

// ClampScore keeps an assessment inside the shared 0–100 scale.
func ClampScore(value RelevanceScore) RelevanceScore {
	return min(max(value, 0), 100)
}

// Eligible separates topic fit from reading priority. A low-value article
// can qualify, while an excellent article with no matching interest cannot.
func (a Article) Eligible(threshold RelevanceScore) bool {
	return a.Relevance != nil && *a.Relevance >= threshold && len(a.Categories) > 0
}
