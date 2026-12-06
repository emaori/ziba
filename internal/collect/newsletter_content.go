package collect

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/emaori/ziba/internal/domain"
)

type newsletterKind string

const (
	newsletterUncertain newsletterKind = "uncertain"
	newsletterRoundup   newsletterKind = "roundup"
	newsletterPreview   newsletterKind = "preview"
	newsletterEssay     newsletterKind = "essay"

	minNewsletterProseWords     = 250
	minNewsletterParagraphWords = 30
	minNewsletterParagraphs     = 3
)

// Classification uses reading structure. Evidence contains counts and fixed
// reasons only, so subscriber URLs cannot leak into diagnostics.
type newsletterContent struct {
	filtered bool
	reason   string
	evidence string
	text     string
	links    []extractedLink
	kind     newsletterKind
}

type newsletterBlock struct {
	node      *html.Node
	card      *html.Node
	text      string
	links     []extractedLink
	heading   bool
	separator bool
	quoted    bool
	excluded  bool
	reference bool
}

var newsletterByline = regexp.MustCompile(`(?i)^(?:\d+\s+(?:minutes?|min)\s+by\s+|by\s+|di\s+)\S`)

// inspectNewsletter uses the complete email tree, before readability can remove
// article cards and leave only a curator's introduction.
func inspectNewsletter(markup string) newsletterContent {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return newsletterContent{text: markup, kind: newsletterUncertain, reason: "email HTML structure could not be parsed", evidence: "HTML parser failed"}
	}
	return classifyNewsletterBlocks(newsletterBlocks(doc))
}

func classifyNewsletterBlocks(blocks []newsletterBlock) newsletterContent {
	excludeNewsletterBoilerplate(blocks)
	markNewsletterReferences(blocks)
	var lines []string
	for _, b := range blocks {
		if !b.excluded && b.text != "" {
			lines = append(lines, b.text)
		}
	}
	headings, links, words, paragraphs := 0, 0, 0, 0
	for _, b := range blocks {
		if b.excluded || b.quoted || b.reference {
			continue
		}
		if b.heading {
			headings++
		}
		links += len(b.links)
		if n := len(strings.Fields(b.text)); !b.heading && n >= minNewsletterParagraphWords {
			words += n
			paragraphs++
		}
	}
	content := newsletterContent{text: strings.Join(lines, "\n"), kind: newsletterUncertain,
		filtered: len(blocks) > 0 && len(lines) == 0,
		reason:   "insufficient evidence for a complete email article, single-article preview or roundup",
		evidence: fmt.Sprintf("%d reading blocks; %d headings; %d editorial links; %d substantial prose paragraphs; %d prose words; article identity: %t", len(blocks), headings, links, paragraphs, words, newsletterArticleIdentity(blocks))}
	if links, kind := newsletterFragments(blocks); kind != "" {
		content.kind, content.links = kind, links
		if kind == newsletterUncertain {
			content.reason = "conflicting commentary sections and external reading references"
		}
		return content
	}

	// Titles with their own destination, or a nearby reading control, are
	// independent entries. A subsection heading by itself is not an entry.
	var entries []extractedLink
	seenEntries := map[string]bool{}
	for i, b := range blocks {
		if b.excluded || b.quoted || b.reference || !b.heading {
			continue
		}
		if link, ok := newsletterEntry(blocks, i); ok {
			if !seenEntries[link.url] {
				seenEntries[link.url] = true
				entries = append(entries, link)
			}
		}
		if len(entries) >= maxNewsletterLinks {
			break
		}
	}
	content.evidence += fmt.Sprintf("; %d independent article destinations", len(entries))
	if len(entries) >= 2 {
		content.kind, content.links = newsletterRoundup, entries
		return content
	}
	words, paragraphs = 0, 0
	for _, b := range blocks {
		if b.excluded || b.heading || b.quoted || b.separator || b.reference {
			continue
		}
		n := len(strings.Fields(b.text))
		if n >= minNewsletterParagraphWords {
			words += n
			paragraphs++
		}
	}
	// Prose volume corroborates an article body only after independent entries
	// have been ruled out. It never overrides a roundup's structure.
	if words >= minNewsletterProseWords && paragraphs >= minNewsletterParagraphs && newsletterArticleIdentity(blocks) {
		content.kind = newsletterEssay
		return content
	}
	if len(entries) == 1 {
		content.kind, content.links = newsletterPreview, entries
	}
	return content
}

// A bibliography following an established article is part of that article,
// rather than a separate roundup merely because its citations have titles.
func markNewsletterReferences(blocks []newsletterBlock) {
	words, paragraphs := 0, 0
	for i, b := range blocks {
		if b.excluded || b.quoted || b.reference {
			continue
		}
		s := strings.ToLower(strings.TrimSpace(b.text))
		if s == "references" || s == "sources" || s == "further reading" || s == "bibliography" || s == "fonti" || s == "riferimenti" {
			if words >= minNewsletterProseWords && paragraphs >= minNewsletterParagraphs && newsletterArticleIdentity(blocks[:i]) {
				for j := i; j < len(blocks); j++ {
					blocks[j].reference = true
				}
				return
			}
		}
		if n := len(strings.Fields(b.text)); !b.heading && n >= minNewsletterParagraphWords {
			words += n
			paragraphs++
		}
	}
}

func newsletterArticleIdentity(blocks []newsletterBlock) bool {
	bylines, titles, level := 0, 0, byte('7')
	for _, b := range blocks {
		if b.excluded || b.quoted || b.reference {
			continue
		}
		if newsletterByline.MatchString(b.text) {
			bylines++
		}
		if b.heading && b.node != nil && len(b.node.Data) == 2 && b.node.Data[0] == 'h' {
			if b.node.Data[1] < level {
				level, titles = b.node.Data[1], 0
			}
			if b.node.Data[1] == level {
				titles++
			}
		}
	}
	return bylines <= 1 && titles <= 1 && (bylines == 1 || titles == 1)
}

func newsletterBlocks(doc *html.Node) []newsletterBlock {
	var blocks []newsletterBlock
	var current newsletterBlock
	var text strings.Builder
	seen := map[*html.Node]bool{}
	type parsedAnchor struct {
		link  extractedLink
		valid bool
	}
	anchors := map[*html.Node]parsedAnchor{}
	anchor := func(n *html.Node) (extractedLink, bool) {
		if parsed, ok := anchors[n]; ok {
			return parsed.link, parsed.valid
		}
		link, valid := newsletterAnchor(n)
		anchors[n] = parsedAnchor{link, valid}
		return link, valid
	}
	flush := func() {
		current.text = strings.Join(strings.Fields(text.String()), " ")
		if current.text != "" {
			current.separator = decorativeSeparator(current.text)
			current.heading = newsletterHeading(current)
			blocks = append(blocks, current)
		}
		current = newsletterBlock{}
		text.Reset()
		seen = map[*html.Node]bool{}
	}
	var walk func(*html.Node, *html.Node, bool)
	walk = func(n, block *html.Node, quoted bool) {
		if n.Type == html.ElementNode {
			if hiddenNewsletterNode(n) {
				return
			}
			if n.Data == "img" {
				for p := n.Parent; p != nil; p = p.Parent {
					if p.Data == "a" {
						if link, ok := anchor(p); ok && link.text == "" {
							flush()
							blocks = append(blocks, newsletterBlock{node: n, links: []extractedLink{link}, quoted: quoted})
						}
						break
					}
				}
			}
			if blockElements[n.Data] || n.Data == "td" || n.Data == "th" {
				flush()
				block = n
				defer flush()
			}
			if n.Data == "hr" {
				blocks = append(blocks, newsletterBlock{node: n, separator: true})
				return
			}
			if !blockElements[n.Data] && n.Data != "td" && n.Data != "th" {
				text.WriteByte(' ')
			}
			quoted = quoted || n.Data == "blockquote" && attr(n, "type") != "cite"
		}
		if n.Type == html.TextNode && strings.TrimSpace(n.Data) != "" {
			if current.node != block {
				flush()
			}
			current.node, current.quoted = block, quoted
			text.WriteString(n.Data)
			for p := n.Parent; p != nil; p = p.Parent {
				if p.Type == html.ElementNode && p.Data == "a" && !seen[p] {
					seen[p] = true
					if link, ok := anchor(p); ok {
						current.links = append(current.links, link)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, block, quoted)
		}
	}
	walk(doc, doc, false)
	flush()
	for i := 0; i+1 < len(blocks); i++ {
		if newsletterByline.MatchString(blocks[i+1].text) && len(strings.Fields(blocks[i].text)) <= 30 && len(blocks[i].links) > 0 {
			blocks[i].heading = true
		}
	}
	// Count headings once, so image/title association does not rescan the whole
	// message for each card. A whole article containing many headings is not a card.
	headings := map[*html.Node]int{}
	for _, b := range blocks {
		if b.heading && !b.quoted {
			for p := b.node; p != nil; p = p.Parent {
				headings[p]++
			}
		}
	}
	for i := range blocks {
		b := &blocks[i]
		if b.node == nil || b.node.Data != "img" {
			continue
		}
		for p := b.node.Parent; p != nil && p.Data != "body" && p.Data != "html"; p = p.Parent {
			if headings[p] == 1 {
				b.card = p
				break
			}
			if headings[p] > 1 {
				break
			}
		}
	}
	return blocks
}

func hiddenNewsletterNode(n *html.Node) bool {
	switch n.Data {
	case "head", "script", "style", "nav", "footer":
		return true
	}
	style := strings.Join(strings.Fields(strings.ToLower(attr(n, "style"))), "")
	if strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") || strings.Contains(style, "mso-hide:all") {
		return true
	}
	for _, a := range n.Attr {
		if a.Key == "hidden" || a.Key == "aria-hidden" && a.Val == "true" {
			return true
		}
	}
	for _, class := range strings.Fields(attr(n, "class")) {
		switch class {
		case "footer", "preheader", "subscription-widget-wrap", "subscribe-widget", "subscription-widget":
			return true
		}
	}
	return false
}

func newsletterAnchor(n *html.Node) (extractedLink, bool) {
	href := strings.TrimSpace(attr(n, "href"))
	u, err := url.Parse(href)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || isNonEditorial(u) {
		return extractedLink{}, false
	}
	title := strings.Join(strings.Fields(textOf(n)), " ")
	if newsletterControl(title) {
		return extractedLink{}, false
	}
	normalized, err := domain.NormalizeURL(href)
	return extractedLink{url: normalized, text: title}, err == nil
}

func newsletterControl(text string) bool {
	s := strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{"unsubscribe", "annulla l'iscrizione", "subscribe", "iscriviti", "click here to subscribe", "please visit the", "view this email", "read this issue online", "privacy policy", "manage your", "update your preferences", "forward to", "advertise", "follow us", "follow on", "work with us", "partner with us"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	switch s {
	case "signup", "archive", "contact us", "terms", "iscritto", "metti mi piace", "commento", "restack", "leggi nell'app":
		return true
	}
	return false
}

func readingControl(text string) bool {
	s := strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{"read the article", "read more", "read the full", "read story", "continue reading", "more…", "more...", "leggi l'articolo", "continua a leggere"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func decorativeSeparator(text string) bool {
	if utf8.RuneCountInString(text) < 3 {
		return false
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func newsletterHeading(b newsletterBlock) bool {
	if b.node == nil || b.separator || newsletterByline.MatchString(b.text) || newsletterControl(b.text) || readingControl(b.text) {
		return false
	}
	for n := b.node; n != nil; n = n.Parent {
		class := strings.ToLower(attr(n, "class"))
		if strings.Contains(class, "author") || strings.Contains(class, "byline") {
			return false
		}
	}
	if strings.HasPrefix(b.node.Data, "h") && len(b.node.Data) == 2 && b.node.Data[1] >= '1' && b.node.Data[1] <= '6' {
		return true
	}
	if len(strings.Fields(b.text)) > 30 {
		return false
	}
	for _, link := range b.links {
		if looksLikeURL(link.text) {
			continue
		}
		if newsletterTitleLink(b.text, link.text) && !strings.HasSuffix(b.text, ".") {
			return true
		}
	}
	return false
}

func excludeNewsletterBoilerplate(blocks []newsletterBlock) {
scan:
	for i := range blocks {
		b := &blocks[i]
		s := strings.ToLower(b.text)
		b.excluded = newsletterControl(b.text)
		for _, prefix := range []string{"inizio messaggio inoltrato:", "begin forwarded message:", "da:", "from:", "data:", "date:", "oggetto:", "subject:", "a:", "to:", "master feed of "} {
			if strings.HasPrefix(s, prefix) {
				b.excluded = true
			}
		}
		for _, prefix := range []string{"you are receiving this", "this email was sent", "if you no longer wish", "copyright", "©"} {
			if strings.HasPrefix(s, prefix) || s == "feedback" || s == "newsletters" {
				for j := i; j < len(blocks); j++ {
					blocks[j].excluded = true
				}
				break scan
			}
		}
	}
	for i, b := range blocks {
		s := strings.ToLower(b.text)
		start := -1
		if strings.HasPrefix(s, "sponsored by") || strings.HasPrefix(s, "word from our sponsor") {
			start = i
			for j := i - 1; j >= 0; j-- {
				if blocks[j].heading {
					start = j
					break
				}
			}
		} else if s == "advertisement" {
			start = i
			for j := i + 1; j < len(blocks); j++ {
				if blocks[j].heading {
					i = j
					break
				}
			}
		}
		if start >= 0 {
			for j := start; j < len(blocks); j++ {
				if j > i && blocks[j].heading {
					break
				}
				blocks[j].excluded = true
			}
		}
		if s == "white papers" {
			for j := i; j < len(blocks); j++ {
				if j > i && newsletterSection(blocks[j].text) {
					break
				}
				blocks[j].excluded = true
			}
		}
	}
}

func newsletterSection(text string) bool {
	s := strings.ToLower(text)
	return s == "careers" || s == "by the numbers" || s == "featured article" || strings.HasPrefix(s, "more from ")
}

func newsletterEntry(blocks []newsletterBlock, i int) (extractedLink, bool) {
	b := blocks[i]
	if b.node != nil && len(b.node.Data) == 2 && b.node.Data[0] == 'h' {
		for _, next := range blocks[i+1:] {
			if next.heading && next.node != nil && len(next.node.Data) == 2 && next.node.Data[0] == 'h' {
				if next.node.Data[1] > b.node.Data[1] {
					return extractedLink{}, false
				}
				break
			}
			if len(strings.Fields(next.text)) >= 30 || readingControl(next.text) {
				break
			}
		}
	}
	for _, link := range b.links {
		if !looksLikeURL(link.text) && newsletterTitleLink(b.text, link.text) {
			link.text = b.text
			return link, true
		}
	}
	for j := i - 1; j >= 0 && j >= i-2; j-- {
		if blocks[j].heading || blocks[j].separator || blocks[j].excluded || len(strings.Fields(blocks[j].text)) >= 30 {
			break
		}
		for _, link := range blocks[j].links {
			if link.text == "" && sameNewsletterCard(blocks, i, j) {
				link.text = b.text
				return link, true
			}
		}
	}
	for j := i + 1; j < len(blocks) && j <= i+8; j++ {
		if blocks[j].excluded {
			continue
		}
		if blocks[j].heading || blocks[j].separator {
			break
		}
		for _, link := range blocks[j].links {
			if readingControl(link.text) || link.text == "" && sameNewsletterCard(blocks, i, j) {
				link.text = b.text
				return link, true
			}
		}
	}
	return extractedLink{}, false
}

func sameNewsletterCard(blocks []newsletterBlock, title, image int) bool {
	card := blocks[image].card
	return card != nil && newsletterDescendant(blocks[title].node, card)
}

func newsletterDescendant(node, ancestor *html.Node) bool {
	for n := node; n != nil; n = n.Parent {
		if n == ancestor {
			return true
		}
	}
	return false
}

// Repeated decorative dividers plus introductions referencing external material
// distinguish a commentary digest from an article's ordinary subsection headings.
func newsletterFragments(blocks []newsletterBlock) ([]extractedLink, newsletterKind) {
	counts := map[string]int{}
	for _, b := range blocks {
		if !b.excluded && !b.quoted && b.separator && b.text != "" {
			counts[b.text]++
		}
	}
	divider := ""
	for _, b := range blocks {
		if !b.quoted && counts[b.text] >= 2 {
			divider = b.text
			break
		}
	}
	if divider == "" {
		return nil, ""
	}
	var links []extractedLink
	start := 0
	segments, referenced := 0, 0
	for end := 0; end <= len(blocks); end++ {
		if end < len(blocks) && (blocks[end].text != divider || blocks[end].quoted) {
			continue
		}
		var opening []newsletterBlock
		for _, b := range blocks[start:end] {
			if !b.excluded && !b.heading && !b.separator && !b.quoted && len(strings.Fields(b.text)) >= 8 {
				opening = append(opening, b)
			}
		}
		if len(opening) > 0 {
			segments++
			for k, b := range opening {
				if k >= 3 {
					break
				}
				if link, ok := newsletterOpeningReference(b); ok {
					link.text = b.text
					if r := []rune(link.text); len(r) > 180 {
						link.text = string(r[:180]) + "…"
					}
					links = append(links, link)
					referenced++
					break
				}
			}
		}
		start = end + 1
	}
	if segments >= 3 && referenced >= 2 {
		if referenced*2 >= segments {
			return uniqueNewsletterLinks(links), newsletterRoundup
		}
		return nil, newsletterUncertain
	}
	return nil, ""
}

func newsletterOpeningReference(b newsletterBlock) (extractedLink, bool) {
	for _, link := range b.links {
		position := strings.Index(b.text, link.text)
		if position >= 0 && len(strings.Fields(b.text[:position])) <= 60 {
			return link, true
		}
	}
	return extractedLink{}, false
}

func newsletterTitleLink(text, caption string) bool {
	return strings.HasPrefix(caption, text) || utf8.RuneCountInString(caption)*5 >= utf8.RuneCountInString(text)*4 && utf8.RuneCountInString(text)*5 >= utf8.RuneCountInString(caption)*4
}

func uniqueNewsletterLinks(links []extractedLink) []extractedLink {
	seen := map[string]bool{}
	var result []extractedLink
	for _, link := range links {
		if !seen[link.url] {
			seen[link.url] = true
			result = append(result, link)
		}
		if len(result) >= maxNewsletterLinks {
			break
		}
	}
	return result
}

var plainNewsletterParagraph = regexp.MustCompile(`\n\s*\n`)
var plainNewsletterURL = regexp.MustCompile(`https?://[^\s<>]+`)

func inspectPlainNewsletter(text string) newsletterContent {
	var blocks []newsletterBlock
	for _, paragraph := range plainNewsletterParagraph.Split(strings.ReplaceAll(text, "\r\n", "\n"), -1) {
		paragraph = strings.Join(strings.Fields(paragraph), " ")
		if paragraph == "" {
			continue
		}
		b := newsletterBlock{text: paragraph, separator: decorativeSeparator(paragraph)}
		for _, address := range plainNewsletterURL.FindAllString(paragraph, -1) {
			address = strings.TrimRight(address, ").,;")
			n := &html.Node{Type: html.ElementNode, Data: "a", Attr: []html.Attribute{{Key: "href", Val: address}}}
			n.AppendChild(&html.Node{Type: html.TextNode, Data: address})
			if link, ok := newsletterAnchor(n); ok {
				b.links = append(b.links, link)
			}
		}
		address, addressErr := domain.NormalizeURL(strings.Trim(paragraph, "() "))
		if len(b.links) == 1 && addressErr == nil && address == b.links[0].url && len(blocks) > 0 {
			previous := &blocks[len(blocks)-1]
			if len(strings.Fields(previous.text)) <= 30 && !newsletterByline.MatchString(previous.text) && !newsletterControl(previous.text) {
				previous.heading = true
				link := b.links[0]
				link.text = previous.text
				previous.links = append(previous.links, link)
				continue
			}
		}
		blocks = append(blocks, b)
	}
	return classifyNewsletterBlocks(blocks)
}
