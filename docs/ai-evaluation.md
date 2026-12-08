# AI evaluation

`ziba-eval` runs a versioned suite against the production OpenAI and Claude
adapters, their actual prompts/schemas, and the production pipeline. It bypasses
application setup and never reads the production database URL. No production
articles, summaries, scores or configuration are read or changed.

This is a separate development binary in `cmd/ziba-eval`. Its runner, scripted
provider transport, disposable SQL checks and embedded scenarios are excluded
from the production `ziba` binary and Docker image. `make build` builds the app;
`make build-eval` builds `bin/ziba-eval`. The examples below can also use that
binary in place of `go run ./cmd/ziba-eval`.

## Run offline

```sh
make eval ARGS="-out /tmp/ziba-offline-1"
make eval ARGS="-list"
make eval ARGS="-cases threshold-equal,threshold-below"
make eval ARGS="-tags semantic -split heldout -providers claude"
```

Every output directory must be new. Omitting `-out` creates a temporary directory.
Each run saves `report.json`, `report.md` and `feedback.json`. Reports include
NOT RUN rows for filtered cases and SKIP reasons for missing infrastructure.
The command fails on automatic failures, baseline regressions or no executed
cases. REVIEW is a successful automatic run still requiring semantic review.

`make eval` does not load `.env` and enforces offline mode, including when ARGS
contains a different mode. Use the standalone tool directly for replay, review
and comparison. Ordinary Go tests remain available through `make test`.

Offline uses invented responses through an intercepting transport. It never
forwards network requests, even if API keys, model names or production database
settings are present. It verifies decoding, clamping, rounding, classification
constraints, eligibility, summary gating, failure handling and token accounting.
Its classification and score metrics describe scripts, not model intelligence.
It does not use the keyword-based offline analyzer as a semantic oracle.

The embedded [suite](../internal/evaluation/scenarios.json) has 46 synthetic scenarios and
a rule-to-TEST-PLAN matrix. It includes semantic relationships, overlap,
off-topic and incidental mentions, partial matches, reader preferences, formats,
English/Italian, evidence availability, long inputs and protocol boundaries.
The historical 32-article review is optional; no production IDs are required.

## Add disposable PostgreSQL checks

```sh
docker run --rm --name ziba-evaluation -d -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=evaluation -e POSTGRES_PASSWORD=evaluation \
  -e POSTGRES_DB=ziba_eval_local postgres:17-alpine
go run ./cmd/ziba-eval \
  -test-database-url 'postgres://evaluation:evaluation@127.0.0.1:55432/ziba_eval_local?sslmode=disable' \
  -out /tmp/ziba-offline-sql-1
docker stop ziba-evaluation
```

Wait for `pg_isready` before running. For a CLI running in another container,
use the database service name on its Docker network instead of localhost.
The database name must start with `ziba_eval_`. Evaluation creates, migrates and
drops a random schema; it never truncates an existing schema or drops a database.
Connection, assertion and cleanup failures are FAIL, not SKIP. Without the
explicit URL, four SQL/retry groups report SKIP. The groups exercise generated
priority, eligibility, stable ordering/ties, NULL versus zero, bounded assessment,
retrieval and roundup retries, retained fallbacks and recovery identity.

`ZIBA_EVAL_TEST_DATABASE_URL` enables the evaluation package's SQL integration
test. The older store/job tests use `ZIBA_DATABASE_URL` to create their own named
test databases: point that variable only at disposable PostgreSQL when testing.

The offline GitHub Actions workflow runs tests and the whole scenario suite
against a disposable PostgreSQL service, with no provider credentials. JSON and
Markdown reports are uploaded as artifacts, including when evaluation fails.

## Run live explicitly

Set the chosen provider key (`OPENAI_API_KEY` or `ANTHROPIC_API_KEY`) and model
names available to your account. `claude` selects the Anthropic adapter.

```sh
go run ./cmd/ziba-eval -mode live -allow-live -providers openai \
  -fast-model "$ZIBA_FAST_MODEL" -capable-model "$ZIBA_CAPABLE_MODEL" \
  -cases direct-evidence,partial-high-value,direct-low-value,excellent-off-topic \
  -repeat 3 -max-requests 24 -max-tokens 250000 -max-output-tokens 1200 \
  -timeout 10m -out /tmp/ziba-live-candidate-1
```

For local runs, `make eval-live` supplies live opt-in and bounded defaults, loads
`.env` when present, and otherwise uses exported settings. It selects
`ZIBA_AI_PROVIDER` (OpenAI when unset); `anthropic` maps to the Claude adapter.
Override it with `EVAL_PROVIDER=openai` or `EVAL_PROVIDER=claude`. Model names and
the matching API key must be configured; they have no invented defaults.

```sh
make eval-live ARGS="-cases direct-evidence,partial-high-value -out /tmp/ziba-live-1"
make eval-live EVAL_PROVIDER=claude EVAL_MAX_REQUESTS=24 \
  ARGS="-split heldout -repeat 3 -out /tmp/ziba-heldout-1"
```

Defaults are `EVAL_MAX_REQUESTS=40`, `EVAL_MAX_TOKENS=250000` and
`EVAL_MAX_OUTPUT_TOKENS=1200`. Override those Make variables or pass the matching
CLI flags in ARGS. ARGS also supports selection, trials, models, effort, prices
and output paths. The target enforces live mode and opt-in; `make eval` enforces
offline mode. Large selections/repeats may exhaust the chosen budgets and must
be reviewed with the reported SKIP/FAIL reasons. Running `ziba-eval` directly
never loads `.env` automatically.

All three positive limits and `-allow-live` are required. No model defaults are
invented. OpenAI reasoning effort can be supplied with `-fast-effort` and
`-capable-effort`; Claude uses its production adapter settings. The report saves
effective request bodies, fingerprints, provider/model/settings, per-exchange
and per-case latency, usage and repetition spans. It never saves credentials or
headers. Treat reports as private when using custom article content.

The request budget counts every actual HTTP attempt, including SDK retries.
Before each call the token budget reserves serialized request bytes plus 4096
tokens of overhead and the output limit; reported usage replaces that reserve.
Missing usage retains the conservative reservation and is explicitly counted.
No call is started without room for that reservation. This is a conservative
client-side control, not a provider billing guarantee. Reasoning tokens consume
the output limit; set it high enough for your model to finish. Budget exhaustion
partway through a case is FAIL; later cases SKIP. Entirely unstarted cases SKIP.

The transport changes only the requested output cap. Prompts, schema, production
tuning and all actual requests remain in the report. An incomplete reply is a
failure, never a partial successful judgment. Currency estimates are omitted
unless both `-input-price` and `-output-price` are supplied (currency units per
million tokens), and every exchange reports usage. These simple estimates do
not model provider cache discounts, service tiers or other billing adjustments.

Protocol-injection cases SKIP in live mode; they belong to offline testing.
For generalization, run `-split heldout` after tuning on development cases. The
heldout label is a workflow convention, not a security barrier: once used to
tune a prompt, rotate/add genuinely unseen scenarios before claiming generality.

## Review quality and the initial weights

Automatic semantic criteria use exact subject labels and broad 0–100 bands.
Full factual support, important omissions and clarity require reading the frozen
input, gold facts and rubric in the report. Summary wording is never an exact
match assertion. Automatic success in live/replay mode is REVIEW until those
dimensions are reviewed. Some plausible category/score judgments may need a
product decision; document the ambiguity before changing the expectation.

Edit `feedback.json`: use true/false for agreement with classification,
relevance and reading-value judgments, then summary factual support, coverage
and clarity where a summary exists. Keep null for unreviewed dimensions. Use
`worth_reading` for your independent judgment of the article's usefulness and
`notes` for reasons. A correct low score can have `reading_value: true` and
`worth_reading: false`; these answer different questions.

```sh
go run ./cmd/ziba-eval review \
  -report /tmp/ziba-live-candidate-1/report.json \
  -feedback /tmp/ziba-live-candidate-1/feedback.json \
  -out /tmp/ziba-live-reviewed-1
```

This writes a separate annotated report. Complete positive rubric ratings make
the case PASS; a negative rating makes it FAIL; missing ratings remain REVIEW.
No summary means summary ratings are not required. Automated failures stay FAIL.
Offline PASS still establishes mechanics only, regardless of annotations.

Metrics include aggregate and per-provider category micro precision/recall,
band agreement, unwanted/missed inclusion counts, expected ranking-pair
agreement, reviewed summary support/coverage/clarity, and reviewed top-5
usefulness. Null means no denominator; top-5 usefulness reports how many selected
items were actually reviewed. Repeats report score spans and category variants,
not an unsupported statistical confidence claim. Filtering changes denominators
and the top-5 population; compare like selections.

The 70/30 weights are an initial policy. Arithmetic PASS does not prove a good
reading order. Review conflicting-component pairs and top-5 usefulness on live
and heldout cases, including ordering inside a similar value band. Record
undesirable relationships and alternatives in notes; agree a policy change
before changing weights or expectations. This tool does not fit weights
automatically or bulk re-assess the existing archive.

## Replay and compare

```sh
go run ./cmd/ziba-eval -mode replay \
  -replay /tmp/ziba-offline-1/report.json -out /tmp/ziba-replay-1
go run ./cmd/ziba-eval compare \
  -baseline /tmp/ziba-offline-1/report.json \
  -candidate /tmp/ziba-replay-1/report.json -out /tmp/ziba-comparison-1
```

A run may also take `-baseline path/report.json`. Replay uses the saved suite and
provider response bodies through current adapters/pipeline, without network.
Replay inherits the original selection, repeats, models, efforts and output
limit unless explicitly overridden. Schema/prompt fingerprints are recorded
separately, and changed request fingerprints appear in comparisons.
Replay of recorded replies cannot validate the semantic quality of a new prompt
or model. Use live trials and human review for that claim.

Comparison aligns provider/case/trial. New failed checks or negative human
ratings and removed execution coverage are regressions. Numeric movement inside
bands and changed summary prose are visible differences for review, not automatic
regressions. Changed input, script, expectations or rubric hashes are explicitly
noncomparable and require baseline review. A historical failed check is still a
failure even if it is not newly introduced. Review output shows baseline and
candidate differences; neither file is silently rewritten.

To accept a new baseline, inspect all failures, REVIEW/SKIP/NOT RUN reasons,
per-provider metrics and differences; record why each expectation/rubric change
is correct; then deliberately retain the reviewed report as a new baseline in
your chosen private artifact store or fixture location. Re-run the same heldout
selection after a change. Never regenerate expected values from the current
model output simply to make the suite pass.

## Add a regression scenario

1. Copy the suite into a version-controlled JSON file, bump its name/versioned
   revision, and add a unique case ID. Version 1 is the file format; the name and
   content hash identify successive corpus revisions.
2. Freeze title, URL, text, interests/priorities/notes and provenance. Use
   synthetic or permitted content. Add rules, TEST-PLAN references, tags and a
   development/heldout split. `repeat`/`suffix` on input can generate long text;
   reports save the expanded content.
3. Write independent expected labels, meaningful bands, eligibility and content
   quality, plus gold facts and review rubric. Do not copy a model's answer as
   the gold standard. Use `offline_expected` for exact injected components,
   call counts, priority, body limits and usage, leaving semantic bands useful
   across real model variation. `offline_only` marks protocol fixtures.
4. Add an invented `script` assessment and optional summary. `result` is an
   assessment object or a JSON string containing reply text; strings can model
   malformed JSON. `stop` accepts `incomplete`/`refusal`; `status` can inject a
   nonretryable HTTP failure. Specify provider-reported input/output tokens.
5. Add controlled relations (`priority_above`, `categories_equal`,
   `relevance_within`, `value_within`, `value_not_higher`) with explicit tolerances.
   A missing filtered counterpart reports SKIP.
6. Run `go run ./cmd/ziba-eval -suite path.json`, review changes, and use
   live review where new semantic behavior is claimed. Keep a newly discovered
   case outside the tuning set until the first validation run.

The JSON decoder rejects unknown fields, broken rule/case references, invalid
bands, duplicate IDs and excessive fixture sizes before execution. The default
suite and CLI controls have tests in `internal/evaluation` and `cmd/ziba-eval`.
