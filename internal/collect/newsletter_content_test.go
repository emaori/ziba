package collect

import (
	"strings"
	"testing"

	"github.com/emaori/ziba/internal/domain"
)

// These are the six original emails reviewed with the user for ZSY-62.
func TestNewsletterReviewedExamples(t *testing.T) {
	cases := []struct {
		file  string
		kind  newsletterKind
		items int
		title string
	}{
		{"pd704.eml", newsletterRoundup, 6, "Git beyond the basics"},
		{"quanta.eml", newsletterRoundup, 4, "The Evolving Story of How Chemistry Became Biology"},
		{"fowler-roundup.eml", newsletterRoundup, 6, "Marcus Borg"},
		{"fowler-preview.eml", newsletterPreview, 1, "Social Media Engagement: summer 2026"},
		{"ieee-introduction.eml", newsletterRoundup, 6, "Rivian’s Gambit for Full Autonomy"},
		{"guerre-essay.eml", newsletterEssay, 1, "Così si contrabbandano"},
	}
	for _, tt := range cases {
		t.Run(tt.file, func(t *testing.T) {
			raw := mailFixture(t, tt.file)
			content, err := readMessage(raw)
			if err != nil {
				t.Fatal(err)
			}
			if content.kind != tt.kind {
				t.Fatalf("kind=%s, want %s", content.kind, tt.kind)
			}
			retained, err := new(Newsletter).itemsFromMessage(mailbox, fixtureMessage(raw))
			if err != nil {
				t.Fatal(err)
			}
			if len(retained.Items) != tt.items {
				t.Fatalf("items=%d, want %d", len(retained.Items), tt.items)
			}
			if !strings.Contains(retained.Items[0].Title, tt.title) {
				t.Errorf("first title=%q, want %q", retained.Items[0].Title, tt.title)
			}
			for _, item := range retained.Items {
				if (domain.Article{URL: item.URL}).HasOriginal() == (tt.kind == newsletterEssay) {
					t.Errorf("unexpected article location: %s", item.URL)
				}
				for _, unwanted := range []string{"sponsored by", "Master of Science", "Single-Phase Direct Liquid", "76% Faster Replication", "Click here to subscribe", "preference center", "Read this issue online"} {
					if strings.Contains(item.Title, unwanted) {
						t.Errorf("non-editorial item: %q", item.Title)
					}
				}
			}
			if tt.file == "ieee-introduction.eml" && !strings.Contains(retained.Text, "How long would it take you") {
				t.Error("curator introduction was lost")
			}
			if tt.kind == newsletterEssay {
				if !strings.Contains(retained.Items[0].Text, "contrabbandieri di silicio") {
					t.Error("essay conclusion was lost")
				}
				if strings.Contains(retained.Items[0].Text, "Annulla l'iscrizione") {
					t.Error("subscription footer entered the article")
				}
			}
		})
	}
}

func essayParagraphs() string {
	paragraph := strings.Repeat("Design decisions need careful explanations because the surrounding context determines their effects. ", 9)
	return "<p>" + paragraph + "</p><p>" + paragraph + "</p><p>" + paragraph + "</p>"
}

func TestNewsletterStructuralDecisions(t *testing.T) {
	cases := []struct {
		name, markup string
		kind         newsletterKind
		links        int
	}{
		{"lowercase headlines after long introduction", essayParagraphs() + `<h2><a href="https://example.com/one">first independent article</a></h2><p>By One Author</p><h2><a href="https://example.com/two">second independent article</a></h2>`, newsletterRoundup, 2},
		{"uppercase citations within full essay", `<h1>Design and its consequences</h1><p>By An Author</p>` + essayParagraphs() + `<p>See <a href="https://example.com/research">Research and Engineering</a> and <a href="https://example.com/context">Context Matters</a> for supporting evidence.</p>`, newsletterEssay, 0},
		{"bibliography remains part of full essay", `<h1>One argument</h1><p>By An Author</p>` + essayParagraphs() + `<h2>References</h2><h3><a href="https://example.com/a">First cited paper</a></h3><p>By One Researcher</p><h3><a href="https://example.com/b">Second cited paper</a></h3><p>By Another Researcher</p>`, newsletterEssay, 0},
		{"short linked title", `<h2><a href="https://example.com/tiny">Tiny</a></h2><p>By A Writer</p><p>A preview of a single article.</p>`, newsletterPreview, 1},
		{"short buttons borrow local titles", `<h3>First research result</h3><p>By A Writer</p><p>A description.</p><p><a href="https://example.com/one">Read the article</a></p><h3>Second research result</h3><p>A description.</p><p><a href="https://example.com/two">Read more</a></p>`, newsletterRoundup, 2},
		{"linked images borrow local titles", `<section><h2>First independent article</h2><a href="https://example.com/one"><img src="https://example.com/image.png"></a><p>A description.</p></section><section><h2>Second independent article</h2><a href="https://example.com/two"><img src="https://example.com/image2.png"></a><p>A description.</p></section>`, newsletterRoundup, 2},
		{"subsections do not imply roundup", `<h1>One article</h1><p>By A Writer</p><h2>First aspect</h2>` + essayParagraphs() + `<h2>Another aspect</h2>` + essayParagraphs(), newsletterEssay, 0},
		{"headings with broken destinations", `<h2>First independent article</h2><p>A short description.</p><a href="mailto:no@example.com">Read more</a><h2>Second independent article</h2><p>A short description.</p><a href="#missing">Read more</a>`, newsletterUncertain, 0},
		{"long unstructured paragraphs lack article identity", essayParagraphs(), newsletterUncertain, 0},
		{"broken roundup links with substantial summaries", `<h2>First item</h2><p>By One Author</p>` + essayParagraphs() + `<h2>Second item</h2><p>By Another Author</p>` + essayParagraphs(), newsletterUncertain, 0},
		{"quoted headlines remain essay citations", `<h1>One article</h1>` + essayParagraphs() + `<blockquote><h2><a href="https://example.com/a">First quotation</a></h2><h2><a href="https://example.com/b">Second quotation</a></h2></blockquote>`, newsletterEssay, 0},
		{"unstructured long notice", `<div>` + strings.Repeat("Your account notification. ", 120) + `</div>`, newsletterUncertain, 0},
		{"hidden card cannot override essay", `<h1>An article</h1>` + essayParagraphs() + `<div style="DISPLAY: none"><h2><a href="https://example.com/one">First fake item</a></h2><h2><a href="https://example.com/two">Second fake item</a></h2></div>`, newsletterEssay, 0},
		{"short notice", `<p>Someone signed in from another device.</p>`, newsletterUncertain, 0},
		{"ambiguous separated commentary", `<p>Independent introduction with <a href="https://example.com/one">one reference</a> to another article.</p><p>***</p><p>Another discussion with <a href="https://example.com/two">another reference</a> for the reader.</p><p>***</p><p>A longer personal observation without any reference to external reading material.</p><p>***</p><p>A separate recollection without an external article to retrieve for the reader.</p><p>***</p><p>A final observation without any external reading material or article reference.</p>`, newsletterUncertain, 0},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := inspectNewsletter(tt.markup)
			if got.kind != tt.kind || len(got.links) != tt.links {
				t.Fatalf("kind=%s links=%d, want %s/%d", got.kind, len(got.links), tt.kind, tt.links)
			}
			if tt.links > 0 && readingControl(got.links[0].text) {
				t.Errorf("button label became headline: %q", got.links[0].text)
			}
		})
	}
}

func TestUncertainNewsletterRetainsTextWithoutArticle(t *testing.T) {
	retained, err := new(Newsletter).itemsFromMessage(mailbox, message("Unclear", "Editor", `<h2>First missing article</h2><p>A description.</p><h2>Second missing article</h2><p>Another description.</p>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(retained.Items) != 0 || !strings.Contains(retained.Text, "Second missing article") {
		t.Fatalf("uncertain message was not retained intact: %+v", retained)
	}
}

func TestPlainNewsletter(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		kind       newsletterKind
		links      int
	}{
		{"preview", "An article title\n\nhttps://example.com/one?utm_source=email\n\nA preview of the article.", newsletterPreview, 1},
		{"roundup", "First article\n\nhttps://example.com/one\n\nA description.\n\nSecond article\n\nhttps://example.com/two\n\nAnother description.", newsletterRoundup, 2},
		{"full essay", "One article\n\nBy A Writer\n\n" + strings.ReplaceAll(strings.ReplaceAll(essayParagraphs(), "<p>", ""), "</p>", "\n\n"), newsletterEssay, 0},
		{"notice", "A short account notification.", newsletterUncertain, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := "MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + tt.text
			got, err := readMessage([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got.kind != tt.kind || len(got.links) != tt.links {
				t.Fatalf("kind=%s links=%d, want %s/%d", got.kind, len(got.links), tt.kind, tt.links)
			}
		})
	}
}

func TestNewsletterCandidateLimitAndDuplicateURLs(t *testing.T) {
	markup := strings.Repeat(`<h2><a href="https://example.com/same?utm_source=email">Repeated article title</a></h2>`, 50)
	got := inspectNewsletter(markup)
	if got.kind != newsletterPreview || len(got.links) != 1 {
		t.Fatalf("duplicates: kind=%s links=%d", got.kind, len(got.links))
	}
	var many strings.Builder
	for i := 0; i < 50; i++ {
		many.WriteString(`<h2><a href="https://example.com/` + strings.Repeat("x", i+1) + `">Independent article</a></h2>`)
	}
	got = inspectNewsletter(many.String())
	if len(got.links) != maxNewsletterLinks {
		t.Fatalf("candidate limit=%d, want %d", len(got.links), maxNewsletterLinks)
	}
}
