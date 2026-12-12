# AI evaluation

`ziba-eval` checks the production AI adapters and pipeline using a versioned
[scenario suite](../internal/evaluation/scenarios.json). Offline runs use scripted
replies; live runs call a real provider and cost money. The tool does not read or
change the application database and is excluded from the deployed binary.

## Setup

Run commands from the repository root with the Go version required by
[go.mod](../go.mod) (currently **1.26.2 or newer**). If an older Go installation
fails with `GOTOOLCHAIN=local`, allow Go to download the required toolchain:

```sh
export GOTOOLCHAIN=auto
```

Use the Make targets below, or build the standalone CLI for all commands:

```sh
make build-eval
bin/ziba-eval -h          # All run flags and defaults
bin/ziba-eval review -h   # Review flags
bin/ziba-eval compare -h  # Comparison flags
bin/ziba-eval version    # Build version
```

`go run ./cmd/ziba-eval` can replace `bin/ziba-eval` in any example.

## List and run offline

```sh
make eval ARGS="-list"
make eval
make eval ARGS="-cases threshold-equal,threshold-below -out /tmp/ziba-offline-1"
make eval ARGS="-tags semantic -split heldout -providers claude"
```

`-list` prints **case ID, split, rule IDs and description**, then exits without
running cases or writing reports. It lists the whole suite, including a custom
`-suite`; selection filters do not narrow the listing. Tags are in the suite JSON.

`make eval` enforces offline mode, does not load `.env` and makes no provider
requests. It checks pipeline mechanics, not the quality of a real model.

| Run flag | Meaning / default |
| --- | --- |
| `-h` | Show help and exit. |
| `-list` | List scenarios and exit. |
| `-mode MODE` | `offline` (default), `live` or `replay`. Use the standalone CLI for replay. |
| `-suite FILE` | Custom version-1 JSON suite; default is embedded. |
| `-cases ID,ID` | Run only these case IDs; default all. |
| `-tags TAG,TAG` | Match any listed tag; default all. |
| `-split NAME` | `development` or `heldout`; default both. |
| `-providers openai,claude` | Default both; live requires exactly one. |
| `-repeat N` | Trials per case/provider; default `1`, allowed `1–100`. |
| `-out DIR` | Create a **new** directory; default a temporary directory. |
| `-timeout 10m` | Whole-run deadline; must be positive. |
| `-baseline FILE` | Compare the run with an existing `report.json`. |
| `-replay FILE` | Saved `report.json`; requires `-mode replay`. |
| `-test-database-url URL` | Optional disposable PostgreSQL checks; see below. |
| `-code-version TEXT` | Override the recorded build/revision identity. |

Case, tag and split filters combine: a case must satisfy each supplied filter.

## Run live

Configure the provider key (`OPENAI_API_KEY` or `ANTHROPIC_API_KEY`),
`ZIBA_FAST_MODEL` for assessment and `ZIBA_CAPABLE_MODEL` for summaries.
`make eval-live` loads `.env` when present, otherwise uses exported variables.

```sh
make eval-live ARGS="-cases direct-evidence,partial-high-value -out /tmp/ziba-live-1"
make eval-live EVAL_PROVIDER=claude EVAL_MAX_REQUESTS=24 \
  ARGS="-split heldout -repeat 3 -out /tmp/ziba-heldout-1"
```

The provider defaults to `ZIBA_AI_PROVIDER`, or `openai` when unset;
`anthropic` maps to `claude`. `EVAL_PROVIDER` overrides it.

| Live flag | Make default / behavior |
| --- | --- |
| `-allow-live` | Required opt-in; `make eval-live` supplies it and `-mode live`. |
| `-max-requests N` | `EVAL_MAX_REQUESTS=40`; counts HTTP attempts, including retries. |
| `-max-tokens N` | `EVAL_MAX_TOKENS=250000`; cumulative budget with conservative reservation. |
| `-max-output-tokens N` | `EVAL_MAX_OUTPUT_TOKENS=1200`; per call, including reasoning tokens. |
| `-fast-model NAME`, `-capable-model NAME` | Override `ZIBA_FAST_MODEL` / `ZIBA_CAPABLE_MODEL`; both required. |
| `-fast-effort LEVEL`, `-capable-effort LEVEL` | OpenAI reasoning effort; defaults from `ZIBA_FAST_EFFORT` / `ZIBA_CAPABLE_EFFORT`. |
| `-input-price N`, `-output-price N` | Supply both nonnegative rates per million tokens to estimate cost. |

Effort levels are `none`, `minimal`, `low`, `medium`, `high`, `xhigh` and `max`,
subject to model support. Unset effort uses the provider default.

Override limits with Make variables or flags in `ARGS`. The standalone CLI never
loads `.env` and requires explicit opt-in and all three positive limits.
Budget exhaustion can fail an active case and skip later cases. Missing usage
retains the reservation and suppresses cost estimates. Protocol fixtures skip
in live mode. Use heldout cases for validation before using them to tune prompts.

## Read and review results

Runs print their output path and save `report.md`, `report.json` and editable
`feedback.json`. Reports include inputs, request/response bodies, settings,
usage, latency and metrics. Keep reports containing private content private;
credentials and headers are excluded.

| Status | Meaning |
| --- | --- |
| PASS | Checks passed; offline results establish mechanics only. |
| FAIL | A check or required rubric rating failed. |
| REVIEW | Automatic checks passed; human ratings are incomplete. |
| SKIP | A case/check could not run; inspect its reason. |
| NOT RUN | Filtered out or not started before the deadline. |

Failures, baseline regressions or zero executed cases return a nonzero exit
status. REVIEW alone does not fail the command.

For live results, read the frozen input, gold facts and rubric, then edit
`feedback.json`: rate `classification`, `relevance`, `reading_value`,
`summary_supported`, `summary_coverage` and `summary_clear` with `true`/`false`;
leave unreviewed fields `null`.
`worth_reading` separately rates usefulness; `notes` records your reasoning.

```sh
bin/ziba-eval review -report /tmp/ziba-live-1/report.json \
  -feedback /tmp/ziba-live-1/feedback.json -out /tmp/ziba-reviewed-1
```

Review writes a separate report. All required positive ratings yield PASS;
negative rubric ratings yield FAIL; missing ratings retain REVIEW. Summary
ratings are required only when a summary exists. Automatic failures remain FAIL.

## Replay and compare

```sh
bin/ziba-eval -mode replay -replay /tmp/ziba-offline-1/report.json \
  -out /tmp/ziba-replay-1
bin/ziba-eval compare -baseline /tmp/ziba-offline-1/report.json \
  -candidate /tmp/ziba-replay-1/report.json -out /tmp/ziba-comparison-1
```

Replay runs saved responses through current code without provider calls. It uses
the saved suite (so `-suite` is invalid) and inherits selection, repeats, models,
efforts and output limit unless overridden. New prompts/models need live runs
and human review to establish semantic quality.

Comparison aligns provider/case/trial. New failures, negative human ratings and
lost execution coverage are regressions. Changed inputs, scripts, expectations
or rubrics require baseline review; score movement within bands and changed
summary wording are observations. Compare matching selections and review the
differences before retaining a report as the next baseline. Neither command
overwrites the original reports. `review` also accepts `-baseline FILE`.

## Add PostgreSQL checks

Optional SQL checks require an explicit disposable database named `ziba_eval_*`:

```sh
docker run --rm --name ziba-evaluation -d -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=evaluation -e POSTGRES_PASSWORD=evaluation \
  -e POSTGRES_DB=ziba_eval_local postgres:17-alpine
docker exec ziba-evaluation pg_isready -U evaluation -d ziba_eval_local
# Once pg_isready succeeds:
make eval ARGS="-test-database-url postgres://evaluation:evaluation@127.0.0.1:55432/ziba_eval_local?sslmode=disable"
docker stop ziba-evaluation
```

Checks create, migrate and drop an owned random schema. Omitting the URL yields
SKIP; connection, assertion or cleanup errors yield FAIL. Application database
settings are ignored. `ZIBA_EVAL_TEST_DATABASE_URL` enables the evaluation
package's SQL integration test; it does not configure the CLI.

## Add scenarios

Copy the [suite JSON](../internal/evaluation/scenarios.json), change its name
for a new revision and keep `version: 1` (the file format). Add unique case IDs,
frozen inputs/interests, rule and TEST-PLAN references, tags, split, independent
expectations, gold facts and a review rubric. Supply an invented reply `script`;
use `offline_expected` for exact scripted checks and `offline_only` for protocol
fixtures. Optional relations compare paired cases. Validate with:

```sh
make eval ARGS="-suite path/to/suite.json"
```

Do not derive expectations from current model output. Offline success verifies
mechanics; new semantic claims need live review. The
[CI workflow](../.github/workflows/evaluation.yml) runs offline tests and SQL checks
and uploads reports. See the [evaluation policy](https://github.com/emaori/ziba-docs/blob/main/EVALUATION.md)
for acceptance criteria and interpretation of metrics and ranking weights.
