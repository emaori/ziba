# Ziba

[![Docker build](https://github.com/emaori/ziba/actions/workflows/image.yml/badge.svg)](https://github.com/emaori/ziba/actions/workflows/image.yml)
[![Latest release](https://img.shields.io/github/v/release/emaori/ziba?sort=semver)](https://github.com/emaori/ziba/releases)
[![License: MIT](https://img.shields.io/github/license/emaori/ziba)](LICENSE)
[![ghcr.io](https://img.shields.io/badge/ghcr.io-ziba-blue?logo=docker)](https://github.com/emaori/ziba/pkgs/container/ziba)

Ziba is a self-hosted personal content aggregator. It collects articles from
configured sources, processes them with AI, and presents them as a personalized
magazine.

Sources and interests are configured through the setup wizard and Settings and
stored in PostgreSQL. Each article is assessed against the reader's global
interests. It appears in the last-24-hours digest only if it matches an interest
and its total reading priority meets the configured minimum score. Reading priority
is **70% reading value + 30% relevance**, rounded to the nearest integer (halves up).
The digest excludes unknown totals and orders qualifying articles by this score.
Interest pages and summarization continue to use the relevance component against
the same configured threshold; usable text is also required for summarization.

The supported source types are:

- RSS feeds
- Email newsletters

In the web interface, articles are grouped by interest and ordered by reading priority.
Interest headers show the full eligible unread total across all 50-card pages;
the digest count matches every visible article in its stored selection, without
a page-size cap. Counts refresh when the page loads.

Scoring and summarization use models chosen by the operator: a fast one to
analyze and score each article, and a more capable one to write the summary.
Models from OpenAI and Anthropic are supported.

Each article goes through two stages. **Assessment** says what the article is
about and independently estimates relevance and reading value, in one fast-model
call. Relevance measures topic fit; reading value measures the benefit of reading
the piece. Low reading value can exclude an article from the digest while it
remains eligible for its interest page and summary.
**Summarization** writes a summary aimed at those interests on the capable model,
subject to the minimum relevance and content-quality rules above.

Both stages receive up to 64,000 Unicode characters of stored article text.
Longer inputs are marked limited, and the reader shows an explicit AI text-limit
notice with the stored and permitted character counts. The stored text is kept
intact. Provider context limits still apply; incomplete model replies are not
saved as assessments or summaries. Reading value remains unknown for missing or
mismatched article text; those articles have no numeric priority and sort last.

Migration 0022 retains existing articles, bodies, summaries, read state and digest
membership. Their old mixed-meaning scores become unknown components/priority;
existing articles are not automatically re-assessed or charged for a bulk run.

Articles below the digest threshold keep their score and stay browsable in the
archive and day view when they match an interest. Summarization requires minimum
relevance, independently of digest selection. Saved digests recheck current totals
against their recorded threshold and omit read or no-longer-assessed articles.
Changing the threshold affects the digest at its next generation.
The archive and day view include read and below-threshold articles that match a
configured interest. Articles matching no current interest remain stored and
are excluded from those lists.

Failed full-text requests retain the available excerpt and article origin while
remaining queued for a later run. Retrieval is attempted once per run and stops
after the initial attempt and three retries. Recovery refreshes the original
fallback article and clears an assessment based on changed text, so the complete
body can be assessed normally. No article is deleted by this recovery.

An offline analyzer is also available. It only matches against the configured
interest vocabulary, so it is crude — it exists for
debugging, not for daily use.


## Deploy

Use the [compose.yaml](compose.yaml) file in the repository. Set the database
password in both `POSTGRES_PASSWORD` and `ZIBA_DATABASE_URL` and supply your
OpenAI key. Compose selects GPT-6 Luna for assessment and GPT-6.1 Terra for
summaries. To use different models, set both model variables in the shell or
Compose `.env` file. To use Anthropic, also select it in Compose and provide
its API key.

When upgrading an existing deployment, pull a released Ziba image with GPT-6
reasoning support before applying the new model settings. Remove old model
overrides to inherit the defaults, or set both variables to the new model IDs.
Then start the stack:

```sh
docker compose up -d --wait
```

Open `http://localhost:8080`. The supplied Compose file publishes the application
on port 8080 and PostgreSQL on `127.0.0.1:5432`. Edit the application port mapping
if access should go through a local reverse proxy or VPN. Compose does not
include Caddy or another reverse proxy.

Compose pulls [`ghcr.io/emaori/ziba`](https://github.com/emaori/ziba/pkgs/container/ziba)
for the application and `ghcr.io/emaori/ziba-browser` for the Firefox feed
helper. The third service is Postgres. The browser has no published port and is
used only by RSS sources that explicitly opt in.

Settings are documented in this table and in the Compose file itself. Direct
Compose deployment does not require a `.env` file.

| Setting | What it decides | What to put |
|---|---|---|
| `POSTGRES_PASSWORD` | the database password | **change it** — anything |
| `ZIBA_DATABASE_URL` | how Ziba reaches the database | the same password, after `ziba:` — it ships blank |
| `ZIBA_BROWSER_URL` | how Ziba reaches the Firefox feed helper | keep the Compose value `http://ziba-browser:3000` |
| `ZIBA_AI_PROVIDER` | which company answers | `openai` or `anthropic` |
| `OPENAI_API_KEY` | pays for it | **your key** — or `ANTHROPIC_API_KEY`, uncommented, if you chose anthropic |
| `ZIBA_FAST_MODEL` | assesses every article | Compose defaults to `gpt-6-luna`. Set explicitly for direct CLI runs or when using a different model. |
| `ZIBA_CAPABLE_MODEL` | writes the summaries | Compose defaults to `gpt-6.1-terra`. Set explicitly for direct CLI runs or when using a different model. |
| `ZIBA_FAST_EFFORT` | reasoning effort for supported OpenAI model families | optional; Compose sets `low`; ignored by the Anthropic adapter |
| `ZIBA_CAPABLE_EFFORT` | the same, for summaries | optional; Compose sets `low` |
| `TZ` | which local clock the schedule follows | your zone, e.g. `Europe/Rome`; otherwise UTC |


On the first launch, open Ziba in a
browser. The setup wizard has three steps: interests, sources, then the
collection schedule. Add or edit one item on its
own page. You can also add a preconfigured
interest or RSS source, then edit it if needed. The Schedule step proposes the
defaults `6h` and `04:00`:
- **Run every** is the interval between runs
- **Start the daily cycle at** anchors those runs to the local time set by `TZ`.
For example, `6h` starting at `04:00` runs at 04:00, 10:00, 16:00,
and 22:00. Enter `0` as the interval to stop scheduled collection. Changes take
effect without restarting Ziba.

It also proposes starting the first collection as
soon as setup finishes; clear that checkbox to wait for the next scheduled time.
Collection does not start until setup is complete.

Newsletter credentials can be entered or changed in Settings. Stored usernames
and passwords are never displayed again.

Each manual or scheduled run takes a snapshot of the saved sources when it
builds its runner. A run already in progress can finish collecting from a
source you just disabled. The next run uses your edits, including new sources
and replacement credentials. Collection never writes the snapshot back to
Settings. Disabling a source keeps its existing articles and their origins.

Newsletter emails are retained separately from article processing inputs. Ziba
records which emails supplied each collected link and which article each input
became, including when another source already stored that article. Essays retain
their email and become one article themselves. Completed email extraction is
skipped on later collection runs; the IMAP window is still fetched.

Historical email-to-article associations are not reconstructed during upgrade.

Newsletter classification uses the original email structure, without model
calls. A single-article preview retrieves its linked article; a roundup yields
its independent reading entries, including when it has a curator introduction.
A complete article in the email yields its own body and suppresses citations.
Short reading buttons and linked images can borrow a title from their article
section. Uncertain messages remain retained without article candidates;
Reports retains their classification reasons and structural evidence for review,
even without an article.
Completed messages are not reclassified automatically after an upgrade.

An RSS source that receives 403 responses from an ordinary HTTP client can
enable **Fetch this feed with Firefox**. Use it only for affected feeds: it is
slower and requires the browser service. Firefox downloads the feed XML only;
article and roundup pages continue through Ziba's ordinary HTTP client.

The Firefox helper uses one active fetch and a bounded queue. Compose allocates
1536 MiB memory and 128 MiB shared memory, based on container measurements for
feeds near its 8 MiB response limit. It recovers a crashed browser automatically
and exits after exhausted recovery attempts so Docker can restart it. See
[browser operations and reproduction](browser/README.md) for the measured
resource budget, request limits, recovery tests and troubleshooting.

### Things worth knowing

**There is no login.** Ziba is single-user by design and has no accounts, no
password and no session. Whoever can reach the port can read articles and change
Settings, including sources, interests, collection timing and integrations.

**AI analysis incurs provider charges.** Assessment uses the fast model;
eligible summaries use the capable model. Minimum relevance limits summarization
for every source. Model choice and OpenAI reasoning
effort also affect usage. Statistics reports stored input/output token counts,
including breakdowns by interest and analysis day. Daily histories show five
active dates per page, with collection source detail available on request; all
30 recent active dates in each history remain reachable without JavaScript.
Statistics does not calculate a
currency bill or include every unsuccessful provider attempt.

The same page shows whether retrieval or analysis is falling behind. Temporary
processing failures retry automatically; repeatedly failing items are reported
there instead of blocking newer work.

**The server runs without a key.** `serve` continues collecting and retrieving
when the analyzer cannot be constructed, and skips analysis. New unanalyzed
articles do not populate interest lists or the digest. The explicit `-offline`
flag uses the deterministic analyzer instead. Manual `process` and `run`
commands require a working analyzer or `-offline`.

**Stored text can be incomplete.** A failed article fetch retains the feed
excerpt, which may be empty. Assessment records content quality; limited
overviews are labelled, and mismatched or unavailable text is hidden in the
reader. HTTP/HTTPS articles retain an original link; email essays have none.

**Newsletter credentials are write-only in Settings.** Ziba never displays a
stored username or password. Leave those fields blank while editing to keep the
stored values. With Gmail, use an App Password and paste it without spaces.

For each GET or HEAD request, the setup gate loads configuration once and keeps
it in the request context. Read handlers, interest filtering and page navigation
reuse that value until the response ends. Static assets bypass this load.
Every later request reloads saved settings; POST handlers retain their fresh
configuration reads. Live collection status is read separately, and stored
newsletter credentials and Linkwarden secrets remain excluded from responses.
Setup removal confirmations are read-only for GET/HEAD; only a CSRF-valid POST
removes a draft. Linkwarden failures show local guidance instead of remote
diagnostics, and error forms keep password/token fields blank.

**Web collection only connects to public addresses.** RSS feeds, roundup pages,
article pages, browser-fetched feeds and every redirect are refused if their hostname resolves to a
loopback, private, link-local or otherwise non-public address. This prevents an
external feed or newsletter from using Ziba to reach services on the machine or
home network. IMAP servers are explicitly configured by the operator and are
not subject to this restriction.

### Debugging what the model was asked

Set `ZIBA_MODEL_JOURNAL=true` and every request to a model, with its reply, is
appended to `log/modelJournal.txt`, which can be bind-mounted so it can be read
from the host. Uncomment both the switch and the journal volume in
`compose.yaml`.

Headers are never recorded, so the API key never reaches the file.

The container runs as `nobody`, uid 65534, so the `log/` directory on the host
has to belong to it. Docker creates that directory as root on the first `up`,
and root's is not writable by `nobody`:

```sh
chown 65534:65534 log
```

Without it, startup fails with a message. It only matters while the journal is switched on — nothing
writes there otherwise.

## Reports

Use **Report a problem** in the article reader to record a text, summary,
assigned-interest or other content problem, with an optional explanation.
**Reports** in the main navigation lists user submissions and automatic ingestion
diagnostics. Filter by status, origin and source, then inspect retained email/raw
text, article text, summary and interests, including snapshots from each failure.

Automatic reports start at the first failed attempt, including excerpt and
missing-summary fallbacks and uncertain newsletter classifications. Repeated
failures for the same source/input and stage share a count and diagnostic history.
A later successful attempt records recovery; closing is a separate review action.
Closed reports remain available across restarts. A recurring failure updates its
group without reopening it or erasing earlier recovery events.

Reporting and closure leave content, scoring and reading visibility unchanged.
Existing automatic retries continue. Routine filtering, duplicates and deliberate
non-article skips alone create no report. Previously committed mail and historical
failures are not backfilled. Diagnostic reasons omit addresses and credentials;
source text stays available for inspection. Recording errors are logged without
blocking other ingestion work.

## Local development and checks

Use `make eval` for rule-driven offline AI evaluation and `make eval-live` for
budgeted runs against the configured real AI provider. The separate `ziba-eval`
development binary shares production adapters and pipeline rules; its runner,
scripted responses and scenarios are excluded from the deployed `ziba` binary.
Build it with `make build-eval`. See the [evaluation guide](docs/ai-evaluation.md)
for selection, provider setup, replay, review, baseline comparison and CI.

Use Go matching [go.mod](go.mod) and PostgreSQL. The Make targets for local
application commands require a `.env` file; the file is sourced by the recipes,
while the binary itself reads process environment variables. `make eval` needs
no `.env`; `make eval-live` loads it when present or uses exported settings.
Set `ZIBA_DATABASE_URL` to
your development database. For real analysis also set `ZIBA_AI_PROVIDER`, the
matching API key, `ZIBA_FAST_MODEL` and `ZIBA_CAPABLE_MODEL`.

```sh
make build
make serve ARGS="-addr 127.0.0.1:8080 -offline"
```

Finish the setup wizard before collecting. The command boundaries are:

| Command | Work performed |
|---|---|
| `make collect` | Collect sources, expand roundups, retrieve article text; `ARGS=-no-fetch` stops after collection |
| `make process ARGS=-offline` | Analyze already stored articles with the deterministic analyzer; does not retrieve text |
| `make digest` | Replace the stored rolling 24-hour digest using existing analysis |
| `make run-once ARGS=-offline` | Collect, drain retrieval and analysis queues, refresh the digest |
| `make serve` | Serve the UI and run the scheduler; `ARGS=-no-schedule` serves only |

Commands that open the application setup apply pending migrations once, before
reading stored configuration, and log each applied filename. `serve` keeps that
same setup when a missing key or invalid analyzer configuration makes it continue
without analysis. Migration, schedule-initialization and enabled-journal errors
remain fatal. The explicit `migrate` command prints applied filenames, or
`schema is up to date` when there is nothing to apply.

For `collect` and `process`, `-batch` is a total limit for that command (100 per
retrieval/expansion stage and 50 analyses by default). For `run`, it is a chunk
size: the command drains all eligible work. Scheduled runs use chunks of 100.

Run the existing checks from this repository:

```sh
make check
node --test browser/*.test.mjs
```

`make check` rejects unformatted tracked and new non-ignored Go files without
changing them, and fails if Git cannot discover the files. PR CI also runs the
full suite with SQL, race detection and coverage, offline evaluation, desktop
and phone browser smoke checks, and both container builds without publishing.
See [CI and local verification](docs/ci.md) for reproduction and evidence.

Database-backed Go tests skip when `ZIBA_DATABASE_URL` is unset; configured SQL
targets must be reachable. They
create and reset the fixed databases `ziba_store_test`, `ziba_job_test`,
`ziba_startup_test`, and (with the integration tag) `ziba_integration`. Their shared
target builder handles PostgreSQL URLs and keyword DSNs, removes URL database
overrides and checks the effective pgx database before migrations or resets.
These guards do not isolate concurrent copies of a suite: give each copy a
separate disposable PostgreSQL instance. The `integration,testdbisolation` build selection in the CI guide runs without
collecting sources or calling providers and excludes the live integration tests.
Its generated connection-form probes require one disposable TCP endpoint with
TLS disabled; TLS-enabled or fallback configurations are refused before alternative
connection strings are generated or opened. Ordinary suite target construction
preserves the original transport settings.
Startup migration tests also install
event triggers, so the complete suite requires a disposable PostgreSQL superuser;
application credentials need no additional permissions. See the companion
[test plan](https://github.com/emaori/ziba-docs/blob/main/TEST-PLAN.md) for database
isolation, tagged live tests and manual acceptance checks. Browser resource and
recovery checks are documented in [browser/README.md](browser/README.md).
