package fixtures

import (
	"strings"
	"testing"
)

// The scrubber runs once, on capture, and whatever it misses is committed. So
// its own test is the one that matters most in this package.
func TestScrubRemovesEverythingIdentifying(t *testing.T) {
	raw := `From: A Publisher <newsletter@publisher.example>
To: somebody@mailbox.example
Subject: CD#619

<a href="https://csharpdigest.net/links/22896/17f5691a-7c5e-47b7-9c38-85666e15eb10/email">An article</a>
<a href="https://app.alphasignal.ai/c?cid=48b16c953435c2a7&uid=7wgWEUsFQJukcvqY">Another</a>
<a href="https://news.us7.list-manage.com/unsubscribe?u=66fdd2122e968863d381a26e1&e=847feaba8a">Unsubscribe</a>
Reply to writer@somepublisher.com if you like.`

	got := NewScrubber().Text(raw)

	if leaks := Leaks(got); len(leaks) != 0 {
		t.Errorf("scrubbed text still leaks %v", leaks)
	}
	for _, secret := range []string{
		"newsletter@publisher.example",         // the sender
		"somebody@mailbox.example",             // and the recipient
		"17f5691a-7c5e-47b7-9c38-85666e15eb10", // the subscriber uuid
		"48b16c953435c2a7", "7wgWEUsFQJukcvqY", // alphasignal identifiers
		"847feaba8a",                // the recipient parameter
		"66fdd2122e968863d381a26e1", // the list identifier
		"writer@somepublisher.com",  // somebody else's address
	} {
		if strings.Contains(got, secret) {
			t.Errorf("%q survived scrubbing", secret)
		}
	}

	// The shape has to survive, or the fixtures stop testing anything.
	for _, kept := range []string{
		"csharpdigest.net/links/22896/", "app.alphasignal.ai/c?cid=",
		"list-manage.com/unsubscribe", "Subject: CD#619",
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("scrubbing destroyed %q, which the tests rely on", kept)
		}
	}
}

// Two distinct trackers must stay distinct: "the same article is linked twice
// under different trackers" is a case the corpus exists to pin.
func TestScrubKeepsDistinctTokensDistinct(t *testing.T) {
	s := NewScrubber()
	got := s.Text(`
		<a href="https://x.test/c?lid=cD3PNZoqUuUpd0qs">one</a>
		<a href="https://x.test/c?lid=Zlv1kQ2mAb9xYtRe">two</a>
		<a href="https://x.test/c?lid=cD3PNZoqUuUpd0qs">one again</a>`)

	first := strings.Count(got, "lid=t0001")
	if first != 2 {
		t.Errorf("the repeated tracker was replaced %d times consistently, want 2", first)
	}
	if !strings.Contains(got, "lid=t0002") {
		t.Errorf("the second tracker collapsed into the first:\n%s", got)
	}
}

// The corpus is committed, so the check that matters is on the files as they
// stand, not only on the rules that produced them. This is the test that would
// have caught the first capture, which let a display name, a bare domain and a
// line-wrapped uuid through.
func TestTheCorpusIsClean(t *testing.T) {
	for _, dir := range []string{"mail", "web"} {
		names, err := List(dir)
		if err != nil {
			t.Fatalf("list %s: %v", dir, err)
		}
		if len(names) == 0 {
			t.Errorf("%s holds no fixtures", dir)
		}

		for _, name := range names {
			body, err := Read(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if leaks := Leaks(string(body)); len(leaks) != 0 {
				t.Errorf("%s leaks %v", name, leaks)
			}
		}
	}
}

// Quoted-printable is how mail actually arrives, and it hides things from a
// naive rule: a value may be split across a soft line break, and the separator
// in a query string may itself be encoded.
//
// This once also covered a bare domain in a DKIM header and a display name
// split across a break. Both were rules about one particular person, and they
// went when the forwarding did — see scrub.go. What is left is shape-based and
// is what a real capture actually carries.
func TestScrubSeesThroughQuotedPrintable(t *testing.T) {
	raw := "Subscriber 17f5691a-7c5e-47b7-9c38-8=\r\n5666e15eb10 and e=3D847feaba8a\r\n" +
		"From: A Publisher <news=\r\nletter@publisher.example>"

	got := NewScrubber().Text(raw)

	for _, secret := range []string{"17f5691a", "5666e15eb10", "847feaba8a"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q survived:\n%s", secret, got)
		}
	}
	if leaks := Leaks(got); len(leaks) != 0 {
		t.Errorf("still leaking %v", leaks)
	}
}

// A subscriber identifier is not always a query parameter. One hid in a path
// segment, in base62 rather than hex, and slipped past two rules that were each
// looking somewhere else.
func TestScrubCatchesIdentifiersInPaths(t *testing.T) {
	raw := `<a href="https://app.alphasignal.ai/unsubscribe/u/7wgWEUsFQJukcvqY?cid=3Dabc">unsubscribe</a>`

	got := NewScrubber().Text(raw)
	if strings.Contains(got, "7wgWEUsFQJukcvqY") {
		t.Errorf("the path identifier survived: %s", got)
	}
	// The word the link filter matches on has to survive; the segments after it
	// are the token and may be replaced freely.
	if !strings.Contains(got, "/unsubscribe/") {
		t.Errorf("the path shape was destroyed: %s", got)
	}
	if !strings.Contains(got, "app.alphasignal.ai") {
		t.Errorf("the host was destroyed: %s", got)
	}
	if leaks := Leaks(got); len(leaks) != 0 {
		t.Errorf("still leaking %v", leaks)
	}
}

func TestScrubRemovesCompleteSignedPathTokens(t *testing.T) {
	for _, raw := range []string{
		`https://publisher.test/redirect/2/EncodedPayload12345.SignaturePart67890_AbCd==`,
		"https://publisher.test/redirect/2/EncodedPayload12345.Signa=\r\nturePart67890_AbCd=3D=3D",
		`https://publisher.test/redirect/2/t0001.SignaturePart67890_AbCd`,
	} {
		clean := NewScrubber().Text(raw)
		for _, fragment := range []string{"EncodedPayload", "SignaturePart", "67890_AbCd"} {
			if strings.Contains(clean, fragment) {
				t.Errorf("signed-token fragment survived scrubbing")
			}
		}
		if leaks := Leaks(clean); len(leaks) > 0 {
			t.Error("signed path still contains a tracking identifier")
		}
	}
	if len(Leaks(`https://publisher.test/redirect/2/t0001.SignaturePart67890_AbCd`)) == 0 {
		t.Error("leak detector missed a surviving signature after a replaced payload")
	}
	const article = `https://publisher.test/a-public-article-title.html`
	if got := NewScrubber().Text(article); got != article {
		t.Errorf("ordinary article path changed: %q", got)
	}
	const publicImage = `https://publisher.test/A.-Public-Writer-12345678`
	if got := NewScrubber().Text(publicImage); got != publicImage {
		t.Error("public image filename was mistaken for a signed token")
	}
	const hiddenAsset = `https://publisher.test/.public-asset-version1234`
	if got := NewScrubber().Text(hiddenAsset); got != hiddenAsset {
		t.Error("ordinary hidden asset path was modified")
	}
}

func TestScrubPreservesFoldedHTMLAttribute(t *testing.T) {
	got := NewScrubber().Text("<blockquote typ=\r\ne=3D\"cite\">A quotation</blockquote>")
	if got != `<blockquote type=3D"cite">A quotation</blockquote>` {
		t.Error("folded HTML attribute was mistaken for a recipient parameter")
	}
}
