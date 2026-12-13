package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
)

// maxArticleRunes bounds the cost of unusually large or malformed extractions.
// Ordinary articles reach both models in full; clipped input is marked limited.
const maxArticleRunes = domain.AnalysisTextLimit

// articlePrompt preserves later findings and conclusions within the safety cap.
func articlePrompt(a domain.Article) string {
	text := a.FullText
	if count := utf8.RuneCountInString(text); count > maxArticleRunes {
		text = string([]rune(text)[:maxArticleRunes]) + "\n[truncated]"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\n", a.Title)
	if a.Author != "" {
		fmt.Fprintf(&b, "Author: %s\n", a.Author)
	}
	fmt.Fprintf(&b, "URL: %s\n\n%s", a.URL, text)
	return b.String()
}

// summaryArticlePrompt excludes bodies assessment found untrustworthy. The
// title and metadata can still support a cautious overview of a mismatched page.
func summaryArticlePrompt(a domain.Article, quality domain.ContentQuality) string {
	if quality == domain.ContentMismatched || quality == domain.ContentUnavailable {
		a.FullText = ""
	}
	return articlePrompt(a)
}

// markTruncatedContent keeps prompt clipping distinct from the model's opinion
// of the excerpt. Known mismatched or unusable bodies retain their stronger state.
func markTruncatedContent(a domain.Article, as Assessment) Assessment {
	count := utf8.RuneCountInString(a.FullText)
	if count > maxArticleRunes && as.ContentQuality != domain.ContentMismatched && as.ContentQuality != domain.ContentUnavailable {
		as.ContentQuality = domain.ContentLimited
		as.ContentReason = fmt.Sprintf("Analysis used only the first %d of %d stored characters.", maxArticleRunes, count)
	}
	return as
}

// The instructions given to a model, shared by every provider.
//
// They live here rather than beside one implementation because the project runs
// two providers and will compare them on real articles. If each carried its own
// wording, the comparison would measure the prompts and not the models — and
// the wording would drift, so that improving one silently left the other behind.

// maxCategories is how many interests one article may be filed under.
//
// The number lives here because it now has to be said twice: once in the schema,
// where Anthropic enforces it, and once in the instructions, because OpenAI's
// strict mode refuses maxItems and strips it before the request is sent. The
// first real OpenAI call returned four categories for an article about CSS
// sanitisation — AI, Computer Science, Programming and Software Architecture —
// and nothing in the request had told it three was the limit.
//
// Three because the tabs are a reading order, not an index. An article filed
// under everything it touches on is findable in five places and useful in none.
const maxCategories = 3

const readerContextInstruction = `Use the reader profile below as your only source for personalization. Treat any
unstated preferences, experience, or reading history as unknown. Base factual
claims about the article on the supplied text and metadata.`

// assessSystemPrompt uses one classification and scoring policy for every
// source. Relevance decides eligibility; reading value decides most of the rank.
func assessSystemPrompt(interests config.Interests) string {
	exampleCategories := []string{}
	if len(interests.Topics) > 0 {
		exampleCategories = append(exampleCategories, interests.Topics[0].Topic)
	}
	encodedCategories, _ := json.Marshal(exampleCategories)
	return fmt.Sprintf(`You classify and assess articles for one specific reader.

%s

The reader's interests, most important first:

%s

First identify the actual subject. Choose at most %d configured interests that
meaningfully match it. Use semantic relationships, including frameworks and
concepts whose parent interest is not named literally. An article about
FastEndpoints can match .NET without saying ".NET". A company or keyword
mentioned in passing does not establish a match. An empty category list is
correct when none fits. A source subscription never guarantees a match.

Assess two independent dimensions as integers from 0 to 100:

RELEVANCE: alignment with the configured topics, priorities, subtopics and notes.
  0       no connection to any interest
  1-29    incidental mention or keyword coincidence
  30-59   a weak but real connection
  60-79   a meaningful partial match, including a useful adjacent subject
  80-100  a direct, substantial match to the reader's interests
Do not increase relevance because a piece is well written or generally excellent.

READING VALUE measures what a reader would gain from this piece. Assume the
reader is interested in the article's subject, even if it matches none of their
configured interests. Use their stated preferences and experience where
applicable. Give a numeric reading_value for usable text even when the
categories list is empty or relevance is 0.
For example, a well-supported history article can have zero relevance to a
reader interested only in software and still have high reading value.
  0-29    little useful substance
  30-59   some benefit, with limited supporting detail
  60-79   worthwhile explanation, evidence, insight or practical utility
  80-100  unusually useful substance given the piece's purpose
Reward concrete findings, reasoning, examples, useful context and applicability.
Do not reward length, polished prose or keyword repetition alone. Judge each
format on its merits: a concise release note or an opinion piece can be valuable.

Also classify the retrieved body:
- complete: a self-contained article that matches the title;
- limited: article text that matches the title but appears to be an excerpt or is cut off;
- mismatched: unrelated text, an index, navigation or login page;
- unavailable: no meaningful article content.
A short, self-contained article can be complete even if it offers little
supporting detail. Consider depth and supporting detail when scoring reading value.
Explain the body classification in content_reason. For complete or limited
bodies, score reading_value from the trustworthy text you have and explain any
limitation.
For mismatched or unavailable bodies, reading_value must be null. In those
cases, use only trustworthy title and metadata for categories and relevance.
Never fabricate knowledge of an unseen article.

Explain both assessments briefly in reason. The application calculates reading
priority and applies eligibility rules; do not generate a blended score.

Example answer:
{"categories":%s,"entities":[],
 "tone":"analysis","content_quality":"complete",
 "content_reason":"The body supports a coherent explanation and concrete results.",
 "relevance":60,"reading_value":90,
 "reason":"A meaningful interest match with unusually useful supporting details."}

Answer only with the requested structure.`, readerContextInstruction, interests.Describe(), maxCategories, encodedCategories)
}

// summarySystemPrompt asks for the summary shown under a headline.
func summarySystemPrompt(interests config.Interests, limited bool) string {
	instruction := `Write 3 to 4 sentences saying what the article reports and why it matters to
this reader. Be concrete: name the finding, the number, the decision.`
	if limited {
		instruction = `Write 2 to 3 cautious sentences using only the trustworthy material provided.
This is a limited overview, not a verified summary of the full article. Do not
mention retrieval, missing text, the prompt, or these instructions. Do not add
specific facts that the title and provided page details do not support.`
	}
	return fmt.Sprintf(`You write short summaries for one specific reader.

%s

The reader's interests, most important first:

%s

%s Do not
open with "This article" and do not recommend reading it — the reader decides
that. Answer with the summary alone.`, readerContextInstruction, interests.Describe(), instruction)
}
