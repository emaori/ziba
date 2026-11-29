package pipeline

import (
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

// scoreBands anchor the number to something describable.
//
// Without them a model invents a scale, and a small one invents a different
// scale for every article. Naming the bands is the single change most likely to
// make the scores comparable across a day's collection — and comparable is all
// they need to be, since their only job is to order the page and clear a
// threshold.
const scoreBands = `  0      not relevant at all
  5-10   mentioned in passing
  15-30  a weak but real connection
  35-60  an important theme, but not what the piece is about
  65-100 what the piece is actually about`

// workedExample is one filled-in answer.
//
// A single example is worth more than another paragraph of instruction,
// especially to a smaller model: it settles the shape, the rounding and the
// tone of the reason in one go. Rounding to fives is deliberate — a model
// asked for 0 to 100 will produce 73 and 74 as though the difference meant
// something, and nothing downstream can use that precision.
const workedExample = `Round the score to a multiple of 5. Example answer:

{"categories":["Software Architecture"],
 "entities":["PostgreSQL","Amazon RDS"],
 "tone":"analysis",
 "content_quality":"complete",
 "content_reason":"The body is coherent with the title and contains article prose.",
 "score":70,
 "reason":"A detailed account of a database migration, which is squarely system design."}`

// assessSystemPrompt asks what an article is about and how much it is worth.
//
// declared changes the question rather than qualifying it. A source that states
// its own subject is not being classified, it is being judged: the reader
// decided the subject matters by subscribing, so what they need to know is
// whether this particular piece is worth their time.
func assessSystemPrompt(interests config.Interests, declared []string) string {
	quality := `

Also judge whether the retrieved body can support a summary:
- complete: coherent article prose corresponding to the title;
- limited: relevant but clearly partial or truncated content;
- mismatched: non-empty content that does not correspond to the title, such as
  an index, navigation page, login page, or collection of unrelated headlines;
- unavailable: no meaningful article content.
Do not call content complete merely because it is long. Explain this judgement
in content_reason; this diagnostic is stored internally, not shown as summary.
When content is limited, mismatched, or unavailable, base categories, entities,
tone, score, and reason only on trustworthy title and metadata, not on unrelated
or boilerplate body text.`
	if len(declared) > 0 {
		return fmt.Sprintf(`You rate articles for one specific reader.

This article comes from a source the reader follows deliberately, on these
subjects: %s. Do not question whether the subject is relevant — it is.

Rate from 0 to 100 how interesting and worth reading this particular piece is:

%s

Reward depth, originality, and something the reader would not already know.
Rate low a release note, a routine announcement, a rehash of common knowledge,
or a thinly disguised advertisement — even though the subject is right.

Answer only with the requested structure.%s`, strings.Join(declared, ", "), scoreBands, quality)
	}

	return fmt.Sprintf(`You classify and rate articles for one specific reader.

First identify what the article is about, factually and without judging its
quality. Then rate how relevant it is to this reader.

The reader's interests, most important first:

%s

Choose at most %d of them, and only the ones the article is genuinely about. An
article that fits none is correctly given none. Listing every interest a piece
touches on is worse than listing one: it puts the article in front of the reader
in several places without telling them what it is.

Rate from 0 to 100, using these bands:

%s

Reward depth and usefulness to these interests; do not reward an article merely
for mentioning a keyword. An article outside every interest scores low even when
it is excellent in general.

%s

Answer only with the requested structure.%s`,
		interests.Describe(), maxCategories, scoreBands, workedExample, quality)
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

The reader's interests, most important first:

%s

%s Do not
open with "This article" and do not recommend reading it — the reader decides
that. Answer with the summary alone.`, interests.Describe(), instruction)
}
