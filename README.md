# Ziba

[![Docker build](https://github.com/emaori/ziba/actions/workflows/image.yml/badge.svg)](https://github.com/emaori/ziba/actions/workflows/image.yml)
[![Latest release](https://img.shields.io/github/v/release/emaori/ziba?sort=semver)](https://github.com/emaori/ziba/releases)
[![License: MIT](https://img.shields.io/github/license/emaori/ziba)](LICENSE)
[![ghcr.io](https://img.shields.io/badge/ghcr.io-ziba-blue?logo=docker)](https://github.com/emaori/ziba/pkgs/container/ziba)

Ziba turns RSS feeds and email newsletters into a personal magazine. It stores
articles in PostgreSQL, ranks them by your interests and serves a rolling
24-hour digest.

[Deploy](#deploy) · [Set up sources](#first-run) · [Understand the digest](#how-articles-are-selected) · [Investigate a problem](#reports) · [Develop locally](#local-development-and-checks)

## Deploy

**Ziba has no login.** Anyone who can reach the app can read your articles,
inspect retained mail and change Settings. The supplied [compose.yaml](compose.yaml)
publishes port 8080 on all interfaces. For local access, change the mapping to
`127.0.0.1:8080:8080` before starting. Arrange a reverse proxy or VPN separately
for remote access.

1. In a private copy of `compose.yaml`, replace `POSTGRES_PASSWORD` and put the
   same password after `ziba:` in `ZIBA_DATABASE_URL`. URL-encode special
   characters in the URL. Keep secrets out of Git.
2. For AI analysis, export `OPENAI_API_KEY`. **Provider calls cost money.**
   To use Anthropic, change `ZIBA_AI_PROVIDER` to `anthropic`, enable
   `ANTHROPIC_API_KEY` in Compose, supply that key and set both model IDs.
   Without a working analyzer the server still collects, retrieves and serves
   articles. New articles need analysis to appear in the digest or interest lists.
3. Set `TZ` to your local timezone, for example `Europe/Rome`. Compose uses UTC
   by default. Start the stack and open `http://localhost:8080`.

```sh
docker compose up -d --wait
```

Compose runs [Ziba](https://github.com/emaori/ziba/pkgs/container/ziba),
PostgreSQL 17 on `127.0.0.1:5432` and `ghcr.io/emaori/ziba-browser` on a private
network. A direct Compose deployment needs no `.env` file.

### Models and upgrades

| Setting | Compose default | Purpose |
| --- | --- | --- |
| `ZIBA_AI_PROVIDER` | `openai` | The standalone app defaults to `anthropic` |
| `ZIBA_FAST_MODEL` | `gpt-6-luna` | Assess each article |
| `ZIBA_CAPABLE_MODEL` | `gpt-6.1-terra` | Summarize eligible articles |
| `ZIBA_FAST_EFFORT`, `ZIBA_CAPABLE_EFFORT` | `low` | Optional reasoning effort for supported OpenAI models. Anthropic ignores it |
| `ZIBA_BROWSER_URL` | `http://ziba-browser:3000` | Firefox helper for feeds that opt in |

When upgrading, pull a released image with GPT-6 reasoning support before
changing models. Remove old model overrides to inherit the defaults or set both
IDs in the shell or Compose `.env`. Direct CLI runs need both IDs for real AI.

Migration 0022 keeps articles, bodies, summaries, read state and digest links.
Old scores become unknown. Ziba does not automatically reassess the archive,
reclassify completed mail or reconstruct historical email links.

## First run

The illustrated introduction explains how Ziba chooses stories. Continue setup
to resume a draft. Add suggestions with one tap and tap again to remove them.
Edited suggestions and explicit removals ask for confirmation. Both draft lists
can return to zero. Add at least one entry on each step to finish.

1. **Interests** — add your own topics or edit a preset. Include priorities,
   subtopics and notes to guide new assessments.
2. **Sources** — add an RSS feed (presets available) or a newsletter mailbox.
   For a mailbox use `imaps://` and enter credentials separately. For Gmail use
   an App Password without spaces. Stored usernames and passwords never appear
   on the form. Leave replacements blank to keep them.
3. **Schedule** — the default interval of `6h` starting at `04:00` runs at
   04:00, 10:00, 16:00 and 22:00 server time. Turn **Automatic collection**
   off to pause future runs while retaining the interval and start time.
   Clear **Collect when I finish setup** to skip the immediate run.

Settings opens a grouped index on phones and Interests beside the navigation
on wider screens. With JavaScript, Interests and Sources match each search
word in any order and offer quick changes with Undo. Without scripts, browse
the full lists and use the ordinary add, edit, priority and collection forms.
Remove is available for drafts during first-run setup.
Source search includes the name, type, server origin and mailbox folder.
Private feed paths and query strings stay out of the index. If a switch
changes a source so it no longer matches the current filters,
its row stays visible until you undo, dismiss or change the filters. Counts
include only matching sources. Saving or cancelling an edit preserves your
filters and reveals the returned entry. Use Digest for the next minimum score,
Schedule for upcoming runs, Appearance for reading style and theme, and
Integrations for Linkwarden. **Collection failed · View report** under a
source opens its latest unresolved collection report, even when the source
is disabled. Closing or recovering a report removes it from consideration.
The existing `/settings/linkwarden` address still works.

**Discard changes** restores saved preferences. After a rejected save it
loads a fresh copy of the section without sending any form values.
If you edit a field while scripts load, the page keeps your edit.
Use the visible Save, Show or Apply button to submit a pending choice.
Loading a script never saves the change for you.

Each manual or scheduled run copies saved sources when it builds its runner.
Disabling a source preserves its articles and origins. A running job can still
use its original options and credentials. It never writes them back. The next
run picks up edits without a restart.

Web pages use one configuration read per GET or HEAD request, shared by
setup checks, filters and navigation. Static assets bypass it. Later requests
reload settings, POST handlers read fresh values and collection status stays
live. Only a POST with a valid CSRF token can remove a setup draft. Changes to a saved mailbox, including a credential change, invalidate
older forms for that source. Reload an open form after restarting Ziba.
Linkwarden errors show local guidance, omit remote diagnostics and leave secret inputs blank.

### Things worth knowing

- For RSS issues that list articles, enable roundup extraction. For feeds
  returning 403, try **Fetch this feed with Firefox**. The slower helper handles
  only feed XML. Go still fetches roundup and article pages. See
  [Firefox limits, recovery and probes](browser/README.md).
- Web collection rejects destinations and redirects if **any** address is
  loopback, private, link-local or otherwise non-public. This includes Firefox.
  The operator chooses trusted IMAP servers separately.
- Ziba reads a recent mail window regardless of read state. It skips completed
  extraction but still fetches the window. It keeps each email and links its
  inputs to articles, even across duplicates. Previews and roundups yield
  links, including short controls or images with nearby titles. Essays supply
  their own body and suppress citations. Uncertain mail goes to Reports.

## How articles are selected

The fast model assesses **relevance** (topic fit) and **reading value** (benefit
to the reader) independently. Reading priority is **70% value + 30% relevance**,
rounded to the nearest integer with halves up. The same minimum score applies
to all sources, but different views use different scores.

| View | What qualifies |
| --- | --- |
| Digest | Unread, analyzed articles collected in the last 24 hours that match an interest and meet the minimum **total priority** |
| Interest page | Unread, analyzed matches that meet the minimum **relevance**, ordered by priority with unknown totals last |
| Summary | Matches that meet the minimum **relevance**, subject to the text checks below |
| Archive and publication day | All matches for current interests, including read and below-threshold articles. Other articles stay stored |

The digest keeps its saved order. Progress counts assessed members at or
above the saved minimum, including those marked read. A new generation
starts from the qualifying unread articles. Changing the minimum affects
the next digest. Interest totals include all eligible unread matches,
even when a page holds only 50 articles.

Choose Ziba, Studio, Classic or Pixel M0 from the masthead or Appearance.
System, Light and Dark are independent choices stored in this browser.
The headline and **Open original** open a publisher in a new tab. Newsletter
essays without a public link expand inline with **Show newsletter**. Use
**Hide newsletter** above or below the text to close it. Older
`/article/{id}` links still open the stored reader. **Mark read** removes a story from the digest or
interest queue and offers inline Undo. Archive and By day keep the story
in place and offer **Mark unread**.

Your interests guide the assessment and decide which articles get a summary.
The second request asks for a neutral account of the findings and limitations.
It uses the title and permitted text, omits author, URL and source fields, and
filters recognizable links and email addresses. This filtering cannot
guarantee anonymity in free-form text. The first request still includes
the profile and article metadata. Keep newsletter essays, linked stories and
their summaries private. Existing summaries may be personalized and stay as saved.

Both AI stages use up to 64,000 Unicode characters. The reader shows the limit
and stored length when text is clipped. Stored text stays intact. Provider
context limits still apply and Ziba discards incomplete replies. Limited text
gets a labelled overview. A mismatched body stays hidden and only metadata can
support an overview. Empty or unavailable text gets no summary. Missing or
mismatched text leaves value and priority unknown, so it cannot enter the digest.
Only web articles offer **Open original**.

## Statistics

Compare the last 7 or 30 days. Published counts use publication dates.
High priority counts published articles matching current interests at the
current minimum total score. Marked read uses the date you marked each
article, including older stories. Marking it unread removes that count.
An article can appear under multiple interests while counting once overall.
Source details include all publications, even those outside current interests.
Explore ten summaries at a time. Open the original or use the stored reader
when no public link is available. Report and save actions remain in the
reader and browsing lists. System health and AI usage retain lifetime totals
and independent histories under Administration.

## Reports

When a report or Linkwarden save takes you back to an article, a brief
confirmation appears at the bottom of the screen. Without JavaScript, the
confirmation appears beside the article actions. Settings saves use the
same feedback. A signed temporary cookie carries the action and, when needed,
an item reference across the redirect. It expires after one minute or when
the destination page reads it. It contains no article text or credentials.

Choose **Report a problem** from the article menu or reader for text, summary, assigned interests
or another issue. Add an explanation if useful. In **Reports**, filter by status,
origin or source and inspect retained input, article text, summary and interests.
Diagnostic reasons omit addresses and credentials. Treat the underlying material
as private.

Automatic reports start at the first ingestion failure, including degraded
fallbacks and uncertain mail without an article. Repeats for the same source,
input and stage share a count and snapshots. Success records recovery. Closing
records review only. A recurrence preserves closure and history across restarts.
Neither action changes scoring, visibility or retries. Routine filtering, skips
and duplicates alone create no report. Logging a reporting error lets ingestion
continue. Historical failures are not backfilled.

A failed page fetch keeps the excerpt (possibly empty) and origin. Ziba tries
once per run, up to four attempts. Recovery updates the original fallback and
clears stale analysis if the text changed. Check **Statistics** for pending and
terminal work, source details and stored token counts by interest and analysis day.
Each history shows five of its last 30 active dates per page, even without
JavaScript. Totals exclude some failed attempts and do not calculate a bill.

### Debugging what the model was asked

Enable `ZIBA_MODEL_JOURNAL=true` and uncomment the journal volume in Compose.
Create the host `log/` directory and give the container user write access.

```sh
mkdir -p log
chown 65534:65534 log
```

An unwritable enabled journal stops startup. `log/modelJournal.txt` contains
requests and replies, including article text, without authentication headers.
Keep it private and turn it off after debugging. The file has no rotation.
Direct runs can change the directory with `ZIBA_LOG_DIR`.

## Local development and checks

Use the Go version in [go.mod](go.mod) and a development PostgreSQL database.
Local application recipes source a required `.env` file with `ZIBA_DATABASE_URL`.
The binary reads exported variables directly. For real models also set the
provider, key and both [model IDs](#models-and-upgrades).

```sh
make build
make serve ARGS="-addr 127.0.0.1:8080 -offline"
```

`-offline` replaces the analyzer with a simple keyword matcher for debugging.
Collection still contacts sources. Finish setup before using the manual commands.

| Command | Work |
| --- | --- |
| `make collect` | Collect sources, expand roundups and retrieve text. `ARGS=-no-fetch` stops after collection |
| `make process ARGS=-offline` | Analyze stored articles without retrieving pages |
| `make digest` | Replace the rolling digest using existing analysis |
| `make run-once ARGS=-offline` | Collect, drain work and refresh the digest |
| `make serve` | Serve the UI and scheduler. `ARGS=-no-schedule` serves only |

`-batch` limits each expansion/retrieval stage in `collect` (default 100)
and analyses in `process` (50). In `run` it sets the chunk size for draining
all eligible work (default 100, also the scheduled size).

Startup migrates once before reading configuration and logs each applied file.
`make migrate` prints applied filenames or `schema is up to date`. Migration,
schedule initialization and enabled-journal errors stop startup. Only `serve`
can keep the same setup after analyzer construction fails. Manual `process` and
`run` need a working analyzer or `-offline`.

### Verify changes

**Use disposable PostgreSQL only.** `make check` loads `.env` if present.
Check both database URLs first. SQL tests reset fixed databases and some
require a disposable superuser. Without database settings, SQL tests skip.
Follow [CI and local verification](docs/ci.md#reproduce-checks) for isolation,
tagged offline checks, race/coverage results, browser smoke and container builds.

```sh
make check
node --test browser/*.test.mjs
```

For [AI evaluation](docs/ai-evaluation.md), `make eval` runs offline without
`.env`. `make eval-live` makes paid calls. `make build-eval` builds the separate
development tool. Scenarios and scripted responses stay out of the deployed app.
