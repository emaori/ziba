# AI evaluation

`ziba-eval` tests how Ziba selects, scores and summarizes articles using sample
articles and interests instead of your real data. Each saved example is a
**test case**; the collection of cases is a **suite**.

## Start here

From the repository folder, use Go 1.26.2 or newer (see [go.mod](../go.mod)).
If an older installation reports `GOTOOLCHAIN=local`, first run
`export GOTOOLCHAIN=auto`.

```sh
make eval ARGS="-list"                    # List test cases
make eval ARGS="-out /tmp/ziba-before"     # Run all cases offline
make eval ARGS="-cases threshold-equal,threshold-below"  # Run selected cases
```

Offline tests use prewritten AI answers to check the application code. They need
no keys, `.env` or database and make no AI calls. They do not measure model quality.

`-list` groups cases under Development and Heldout, with counts, descriptions,
rules and tags. Cases marked `[offline only]` skip live runs. It lists the whole
suite without running tests, even when filters are supplied.

`-out DIR` writes files directly into a new or existing directory. If any
report filename is in use, the new files get a shared suffix, for example
`report-2026-12-13T19-30-00Z.md`. The command prints the Markdown path.
Omit `-out` to create a temporary directory.

During a run, each case shows a live bar per provider/trial, the current step
(assessment, summary or checks), elapsed time and final status. An overall bar
tracks completed tests. The original totals line still appears at the end.
Progress goes to stderr; reports and totals go to stdout.

Use `-progress plain` for static text or `-progress off` for the original summary
only. Auto mode uses plain text in CI, when stderr is redirected, and in very
narrow or `TERM=dumb` terminals.
`NO_COLOR=1` disables colors. Offline runs can finish too quickly to see animation.

## Choose a command

| Goal | Command |
| --- | --- |
| Check application logic with known answers | `make eval` |
| Check real model answers; costs money | `make eval-live` |
| Run changed code using saved answers | `bin/ziba-eval -mode replay -replay FILE` |
| Save your human ratings | `bin/ziba-eval review` |
| Find differences between saved reports | `bin/ziba-eval compare` |

## Test a real model

In `.env` or your shell, set `ZIBA_FAST_MODEL` (classifies and scores articles),
`ZIBA_CAPABLE_MODEL` (summaries) and `OPENAI_API_KEY` or `ANTHROPIC_API_KEY`.
`make eval-live` loads `.env` when present.

```sh
make eval-live ARGS="-cases direct-evidence,partial-high-value -out /tmp/ziba-live"
```

The provider comes from `ZIBA_AI_PROVIDER`, defaulting to `openai`.
Override it with `EVAL_PROVIDER=claude`; this Make target also accepts `anthropic`.
Default limits are 40 HTTP attempts, 250000 tokens total and 1200 output tokens
per call, including reasoning. Exhausting a budget can fail or skip cases.

Tests with deliberately broken replies, such as invalid JSON, run only offline.
Live runs skip them.

Tune prompts using `-split development`. Then check them with `-split heldout`:
examples set aside from tuning. Once you tune against those examples, use fresh
ones for the next independent check.

## Read and rate results

| File | Purpose |
| --- | --- |
| `report.md` | Read results and failure reasons. |
| `report.json` | Saved inputs, AI exchanges and results for replay/comparison. |
| `feedback.json` | Enter your ratings of real AI answers. |

For a suffixed report, use the JSON and feedback files with the same suffix.

**PASS**: checks passed. **REVIEW**: needs human ratings. **FAIL**: a check failed.
**SKIP**: could not run; read the reason. **NOT RUN**: filtered out or not started
before the deadline. Failures, regressions (explained below) or zero executed cases make
the command fail. REVIEW alone does not.

For live results, read the sample article and review checklist, then edit
`feedback.json`: `true`/`false` means agreement/disagreement; `null` means unreviewed.
`reading_value` rates agreement with the score. Judge the benefit of the
article assuming its subject interests the reader, even when relevance is zero.
`worth_reading` separately rates whether the article is worth the reader's time.
Summary ratings apply only when a summary exists. Check the main findings and
limitations against the permitted evidence. Flag unsupported claims, advice or
personal framing, including in limited overviews.

Compare `direct-evidence` with `priority-preference` in the offline report.
Within each provider, changing priorities changes the assessment request.
The summary request stays identical for the same evidence and coverage.
Compare the recorded requests, since independent model replies can differ.
The prompt fingerprint covers the personal assessment and both neutral
summary modes together. Keep reports private because they include profiles,
article inputs and provider replies.

```sh
make build-eval
bin/ziba-eval review -report /tmp/ziba-live/report.json \
  -feedback /tmp/ziba-live/feedback.json -out /tmp/ziba-reviewed
```

This saves a new report. Complete positive ratings give PASS; negative required
ratings give FAIL. Existing failures stay FAIL. Keep private article text private;
credentials and request headers are excluded.

## Replay and compare

**Replay** runs today's code using recorded AI answers and creates a new report.
Use it after code changes. New prompts or models need live tests to judge their
answers.

**Compare** reads two existing reports without rerunning tests. The earlier
reference report is the **baseline**. A previously passing check that now fails,
or a previously tested case that no longer runs, is a **regression**.

```sh
make build-eval  # Rebuild after changing code
bin/ziba-eval -mode replay -replay /tmp/ziba-before/report.json \
  -out /tmp/ziba-after
bin/ziba-eval compare -baseline /tmp/ziba-before/report.json \
  -candidate /tmp/ziba-after/report.json -out /tmp/ziba-comparison
```

Neither makes AI calls or overwrites old reports. Replay inherits the saved suite,
selection and model settings; `-suite` cannot be used with it. Add `-baseline FILE`
to a run or `review` to compare in the same command.
Use the standalone tool: `make eval` always forces offline mode.

## More options

`go run ./cmd/ziba-eval` can replace `bin/ziba-eval`.
Use `-h`, `review -h` or `compare -h` for help; `version` prints the build version.

<details>
<summary>Additional flags</summary>

| Flag | Meaning / default |
| --- | --- |
| `-mode MODE` | `offline` (default), `live` or `replay`. |
| `-progress MODE` | `auto` (default), `plain` or `off`. |
| `-suite FILE` | Custom suite JSON; default built-in. |
| `-tags TAG,TAG` | Match any tag shown by `-list`. |
| `-providers openai,claude` | Default both; live requires one. |
| `-repeat N` | Runs per case/provider; default `1`, allowed `1–100`. |
| `-timeout DURATION` | Run deadline; default `10m`. |
| `-code-version TEXT` | Override the recorded code version. |
| `-fast-model NAME`, `-capable-model NAME` | Override the model environment variables. |
| `-fast-effort LEVEL`, `-capable-effort LEVEL` | OpenAI reasoning effort; defaults from `ZIBA_FAST_EFFORT` / `ZIBA_CAPABLE_EFFORT`. |
| `-max-requests N` | HTTP attempts, including retries; Make default `40`. |
| `-max-tokens N` | Total token budget; Make default `250000`. |
| `-max-output-tokens N` | Output/reasoning tokens per call; Make default `1200`. |
| `-input-price N`, `-output-price N` | Both nonnegative rates per million tokens, for cost estimates. |

Case, tag and group filters combine. Both groups run unless `-split` is supplied.
Effort accepts `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, where
supported by the model; unset uses its default.

Make limit variables: `EVAL_MAX_REQUESTS`, `EVAL_MAX_TOKENS`,
`EVAL_MAX_OUTPUT_TOKENS`. Flags in `ARGS` override them too. The standalone tool
never loads `.env`; live runs require `-mode live -allow-live`, one provider,
both models, a key and three positive limits.

</details>

<details>
<summary>Database checks and custom cases</summary>

`-test-database-url URL` enables extra checks against a disposable PostgreSQL
database named `ziba_eval_*`. Checks create and remove their own schema. No URL
means SKIP; connection or check errors mean FAIL. `ZIBA_EVAL_TEST_DATABASE_URL`
enables these checks in Go tests, not in this CLI.

For custom cases, copy the [suite JSON](../internal/evaluation/scenarios.json),
keep `version: 1` and add unique IDs, inputs, independent expectations, review
checklists and prewritten replies. Run with `-suite path/to/suite.json`.

</details>

See [CI and local verification](ci.md#offline-evaluation) for the full suite and required SQL evidence.

The scenario `eligible` field checks the relevance policy used by summarization
and interest pages. Digest selection separately requires a known total reading
priority at or above the configured threshold. The SQL ranking check covers
this distinction, including high-total articles below minimum relevance and
low/unknown totals that must stay out of the digest.
