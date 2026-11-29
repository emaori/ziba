# The fixture corpus

Real inputs, frozen, so that tests can assert exact numbers.

Every file here was captured from a live source and **scrubbed** on the way in:
the reader's address, the address they forward from, subscriber identifiers,
tracking parameters and unsubscribe tokens are all replaced with stable
stand-ins. Distinct values stay distinct — "two trackers pointing at one
article" is a case under test — but none of them is anybody's.

Refresh with `make capture`, which re-fetches and re-scrubs. It refuses to
write anything the scrubber's own check still finds identifying.

| Directory | Holds |
|---|---|
| `mail/` | newsletters as delivered, one `.eml` each |
| `web/`  | feeds, article pages, and recorded redirects |

A file in `web/` beginning `ziba-fixture-redirect:` stands for a redirect to the
address that follows, which is how a newsletter's click tracker is recorded.

The fixture HTTP client answers through an in-memory transport backed by these
files. Recorded publisher addresses remain in the inputs; a request with no
matching fixture fails instead of reaching the network. Use `fixtures.Client()`
when replaying the corpus. `make capture` deliberately uses the real network.

The ZSY-62 newsletter examples (`pd704`, `quanta`, `fowler-roundup`,
`fowler-preview`, `ieee-introduction`, and `guerre-essay`) preserve the editorial
HTML of emails reviewed with the user. Delivery/security headers are replaced
with fixture headers, query values and subscriber tokens are scrubbed, and the
HTML is stored as UTF-8 MIME content. They cover roundups, a single-article
preview, an editorial introduction followed by article entries, and a complete
Italian article with citations. They are fixed review samples, not additional
subjects fetched by `make capture`. Plain-text behavior is covered separately
by collector tests.

Every external URL in these six review samples, including tracking pixels,
subscription controls, images and encoded image-proxy destinations, uses a
reserved `.invalid` hostname. Destinations originally excluded by host use the
non-HTTP `fixture://` scheme so they remain excluded without contacting a real
service. Recipient/delivery headers are replaced, query values are fixture
placeholders, and complete signed tracking tokens are removed. Public article
text and author attribution remain part of the examples. A regression test
checks canonical headers, decoded addresses, URLs and HTML destinations. The
older network-replay corpus continues to use publisher-shaped URLs served only
by the offline fixture transport.

The older `fowler.eml` is a commentary roundup, not a complete email essay.
Its former essay expectation was corrected in ZSY-62. The C# Digest fixture's
quoted-printable `type="cite"` attribute was also repaired after an old scrub
had corrupted it; forwarding wrappers must not count as article quotations.
