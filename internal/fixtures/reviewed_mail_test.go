package fixtures

import (
	"bytes"
	"html"
	"io"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
)

var reviewedEmails = []string{
	"pd704.eml", "quanta.eml", "fowler-roundup.eml", "fowler-preview.eml",
	"ieee-introduction.eml", "guerre-essay.eml",
}

var encodedFixtureByte = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
var fixtureURL = regexp.MustCompile(`(?i)(?:https?|fixture)://[^\s<>"']+`)
var relativeFixtureURL = regexp.MustCompile(`(?:^|[\s"'(,])//([A-Za-z0-9.\-]+)`)
var retinaFixtureAsset = regexp.MustCompile(`[A-Za-z0-9._\-]+@[23]x\.(?:png|jpg|jpeg|webp)`)

func decodedFixtureText(text string) string {
	for i := 0; i < 6; i++ {
		next := encodedFixtureByte.ReplaceAllStringFunc(text, func(s string) string {
			n, _ := strconv.ParseUint(s[1:], 16, 8)
			return string([]byte{byte(n)})
		})
		next = html.UnescapeString(next)
		next = strings.ReplaceAll(next, `\/`, `/`)
		if next == text {
			break
		}
		text = next
	}
	return text
}

// Reviewed uploads must be safe even if somebody opens the MIME/HTML fixture.
// Check decoded URLs too: image proxies can contain a second encoded URL.
func TestReviewedEmailFixturesArePrivateAndInert(t *testing.T) {
	for _, name := range reviewedEmails {
		t.Run(name, func(t *testing.T) {
			raw, err := Read("mail/" + name)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			allowed := map[string]bool{"From": true, "To": true, "Subject": true, "Message-Id": true, "Mime-Version": true, "Content-Type": true, "Content-Transfer-Encoding": true}
			for key := range msg.Header {
				if !allowed[key] {
					t.Errorf("unexpected original delivery header: %s", key)
				}
			}
			if msg.Header.Get("From") != "Publisher <publisher@fixture.test>" || msg.Header.Get("To") != "Reader <reader@fixture.test>" {
				t.Error("recipient/sender headers are not fixture values")
			}
			if msg.Header.Get("Message-Id") != "<"+strings.TrimSuffix(name, ".eml")+"@fixture.test>" {
				t.Error("original message identity survived")
			}
			if msg.Header.Get("Content-Type") != "text/html; charset=utf-8" || msg.Header.Get("Content-Transfer-Encoding") != "8bit" || msg.Header.Get("Mime-Version") != "1.0" {
				t.Fatal("review fixtures must use canonical decoded UTF-8 HTML MIME")
			}
			body, err := io.ReadAll(msg.Body)
			if err != nil {
				t.Fatal(err)
			}
			text := decodedFixtureText(string(body))
			// Percent-decoded retina filenames such as icon@2x.png are image
			// assets, not recipient email addresses.
			personalText := retinaFixtureAsset.ReplaceAllString(text, "retina-image.png")
			for _, address := range anyAddress.FindAllString(personalText, -1) {
				if !strings.HasSuffix(address, "@fixture.test") {
					t.Error("non-fixture email address survived decoding")
				}
			}
			if len(Leaks(personalText)) > 0 {
				t.Error("tracking identifier survived decoding")
			}
			for _, target := range fixtureURL.FindAllString(text, -1) {
				u, err := url.Parse(target)
				if err != nil || u.User != nil || !strings.HasSuffix(u.Hostname(), ".invalid") {
					t.Error("outbound or credential-bearing URL survived decoding")
				}
			}
			for _, target := range relativeFixtureURL.FindAllStringSubmatch(text, -1) {
				if !strings.HasSuffix(target[1], ".invalid") {
					t.Error("protocol-relative external destination survived")
				}
			}
			doc, err := xhtml.Parse(strings.NewReader(string(body)))
			if err != nil {
				t.Fatal(err)
			}
			var walk func(*xhtml.Node)
			walk = func(n *xhtml.Node) {
				for _, a := range n.Attr {
					if a.Key != "href" && a.Key != "src" && a.Key != "action" && a.Key != "background" {
						continue
					}
					value := decodedFixtureText(strings.TrimSpace(a.Val))
					if value == "" || strings.HasPrefix(value, "#") {
						continue
					}
					u, err := url.Parse(value)
					if err != nil {
						t.Error("invalid fixture destination")
						continue
					}
					if (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "fixture") || !strings.HasSuffix(u.Hostname(), ".invalid") {
						t.Error("active or unexpected destination in " + a.Key)
					}
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c)
				}
			}
			walk(doc)
		})
	}
}
