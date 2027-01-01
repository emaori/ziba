# CI and local verification

[Ziba CI](../.github/workflows/evaluation.yml) runs on pull requests, pushes to
main and manual dispatch. Jobs check formatting, vet all build tags, build both
binaries, test Go with PostgreSQL and race detection, run offline evaluation,
exercise browser code and build both Linux amd64 images. CI checks that the
production binary excludes evaluation code. It uses no provider keys.

[Run locally](#reproduce-checks) · [Required SQL tests](#required-sql-tests) · [Evaluation](#offline-evaluation) · [Browser](#browser-checks) · [Artifacts](#timing-and-evidence)

## Reproduce checks

Use the version in [go.mod](../go.mod), Node 24 and **disposable PostgreSQL 17**.
The commands below assume a local Docker engine. Check `docker context show`
first. A remote engine publishes on its own loopback. Run tests there, use a
tunnel or run compiled test binaries inside the disposable container.

**Use a separate server for concurrent copies of a suite.** Tests create and
reset `ziba_store_test`, `ziba_job_test`, `ziba_startup_test` and the tagged
`ziba_integration`. Changing the database name in `ZIBA_DATABASE_URL` does
not isolate them. Startup tests install event triggers, so the complete suite
needs a disposable superuser. Application credentials need no extra privileges.

Use a free name and port. The connection matrix requires one TCP endpoint
without TLS or fallback hosts. Use `sslmode=disable` only on this isolated
test server. Keep the admin database separate from the `ziba_eval_*` database
(CI uses `postgres` and `ziba_eval_ci`). Evaluation creates and drops schemas
while Go tests check for changes to the admin database.

```sh
docker run -d --rm --name ziba-test-db \
  -e POSTGRES_USER=test -e POSTGRES_PASSWORD=test -e POSTGRES_DB=ziba_eval_local \
  -p 127.0.0.1:55432:5432 postgres:17-alpine
docker exec ziba-test-db pg_isready -h 127.0.0.1 -U test -d ziba_eval_local
```

Wait for `accepting connections`. Run from the repository root, stop on any
failure and use a fresh evaluation output directory. The CLI suffixes names on
collision, so an old `report.json` could otherwise be checked by mistake.

```sh
export ZIBA_DATABASE_URL='postgres://test:test@127.0.0.1:55432/postgres?sslmode=disable'
export ZIBA_EVAL_TEST_DATABASE_URL='postgres://test:test@127.0.0.1:55432/ziba_eval_local?sslmode=disable'
make fmt-check vet build build-eval
mkdir -p ci-results
go test -count=1 -json -race -coverprofile ci-results/coverage.out ./... > ci-results/go-tests.jsonl
go test -tags=integration,testdbisolation -run '^TestDatabaseIsolation$' -count=1 -json -race ./internal/integration >> ci-results/go-tests.jsonl
node .github/scripts/check-evidence.mjs go ci-results/go-tests.jsonl
make eval ARGS="-test-database-url $ZIBA_EVAL_TEST_DATABASE_URL -out ci-results/evaluation"
node .github/scripts/check-evidence.mjs evaluation ci-results/evaluation/report.json
node --test browser/*.test.mjs .github/scripts/*.test.mjs
npm ci --prefix ui --ignore-scripts
(cd ui && npx playwright install --with-deps chromium)
make browser-smoke
```

When all tests and manual checks have ended, stop only your disposable server.

```sh
docker stop ziba-test-db
```

CI never loads `.env`. Local `make check` runs formatting, vet and `make test`,
which sources `.env` if present. Check it cannot override the disposable URLs.
For a quick uncached ordinary run use `go test -count=1 ./...`.
Unset SQL settings allow local skips. A configured server must be reachable.

`make fmt-check` inspects tracked and new non-ignored Go files without changing
them. Git discovery and gofmt errors fail the check. Temporary-repository tests
cover ignored files, formatting failures and unusual filenames. Use `make fmt`
to format explicitly. Vet covers ordinary, integration, integration/testdbisolation,
trace, dryrun, realrun, capture and browsersmoke builds.

## Required SQL tests

The [evidence guard](../.github/scripts/check-evidence.mjs) reads **both** Go
runs from the same JSON log. Use `-count=1`. Each package below must finish
successfully without skips and each listed identity must pass exactly once.

### Tests by package

#### `internal/store`

- `TestDatabaseIsolation` and the [ten connection forms](#connection-forms)
- `TestTokenTallies`
- `TestNewsletterOriginsSurviveDeduplication`
- `TestInterestThresholdPersistence`
- `TestFinishSetupQueuesFirstCollectionOnce`
- `TestSourceCollectionFailures`
- `TestSourceCollectionFailures/selection`
- `TestSourceCollectionFailures/lifecycle`
- `TestReadingActivity`
- `TestReadingActivity/inactive`
- `TestReadingActivity/mark_dates`
- `TestReadingActivity/calendar_boundaries`
- `TestReadingActivity/overlap_and_visibility`
- `TestDraftAndDigestState`
- `TestDraftAndDigestState/draft_identity`
- `TestDraftAndDigestState/browser_source_conversion`
- `TestDraftAndDigestState/paused_and_completed`
- `TestDraftAndDigestState/snapshot_progress`
- `TestEligibilityUsesRelevanceAndOrderingUsesReadingValue`
- `TestInterestTotalIgnoresPagination`
- `TestDigestMembershipHasNoPageLimit`
- `TestDigestUsesTotalScoreThreshold` plus
  `/rss/threshold_0`, `/rss/threshold_60`, `/rss/threshold_90`, `/rss/threshold_100`,
  `/newsletter/threshold_0`, `/newsletter/threshold_60`, `/newsletter/threshold_90`, `/newsletter/threshold_100`
- `TestLatestDigestRechecksStoredScoreThreshold`
- `TestConfigurationMigrationPreservesExistingData`
- `TestScoreFeedbackRemovalMigration` plus `/from_version_16` and `/from_version_17`
- `TestRetiredSourceTypesMigration`
- `TestNewsletterProvenanceMigrationPreservesContent`
- `TestArticleScoringMigrationPreservesArticles`

#### `internal/job`

- `TestDatabaseIsolation` and the [ten connection forms](#connection-forms)
- `TestManualAndScheduledRunsShareTheDrainingWorkflow` plus `/manual` and `/scheduled`
- `TestCollectUsesConfiguredBrowserSidecar`
- `TestNewsletterCollectionRetainsMessagesAndArticleOrigins`
- `TestCollectionReportsFirstFailureGroupsAndRecovers`
- `TestNewsletterUncertaintyReportsRetainedMessageWithoutArticle`
- `TestHydrateRecordsWhatBecameOfEachItem`
- `TestRetrievalFailureRetainsFallbackAndRecovers`

#### `internal/evaluation`

- `TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips`

#### `cmd/ziba`

- `TestStartupDatabaseIsolation` and the [ten connection forms](#connection-forms)
- `TestCollectionSourceSnapshot` plus `/manual` and `/scheduled`
- `TestStartupMigrations` plus
  `/fresh_setup`, `/up_to_date_setup`,
  `/incomplete_command`, `/incomplete_run_offline`,
  `/configured_no_schedule`, `/configured_offline`, `/missing_key_fallback`,
  `/analyzer_failure`, `/journal_failure`, `/schedule_failure`, `/migration_failure`
- `TestMigrateCommandReporting`

#### `internal/integration` (tagged, offline selection)

- `TestDatabaseIsolation` and the [ten connection forms](#connection-forms)

#### `internal/testdb`

- `TestAdminSnapshotDetectsNamespaceChanges` plus `/identity`, `/owner` and `/acl`

### Connection forms

Each `TestDatabaseIsolation` or `TestStartupDatabaseIsolation` parent requires
`/url`, `/postgresql_url`, `/dbname_override`,
`/database_override`, `/both_overrides`, `/encoded_override`, `/keyword_dbname`,
`/keyword_database`, `/keyword_both`, and `/keyword_quoted` exactly once.

### What these tests protect

- **Target selection.** [The test helper](../internal/testdb/target.go)
  removes URL database overrides or appends a final keyword `dbname`. It checks
  the resulting `pgxpool.ParseConfig` database and tests check the actual pool
  or connection again before destructive SQL. Regular targets keep their
  transport settings. The matrix rejects TLS, sockets and fallback hosts
  before connecting or generating alternative connection strings.
  Pure tests cover escaped passwords, encoded aliases and invalid targets.
- **Isolation.** Each form runs real migration/reset code and checks
  `current_database()`, the original admin catalog, namespace identities,
  ownership, ACLs and marker rows. Recreating an empty `public` must be detected.
  The tagged offline selection seeds a synthetic mailbox via the integration
  helper, checks destination ID/time and keeps credentials in memory. It
  excludes live tests. The ordinary `integration` tag excludes the reset
  matrix. `TestMain` never starts collection, mail or model access eagerly.
- **Startup.** Event triggers count even no-op migrations. Check filenames
  before analyzer fallback or a later fatal error. Both `run` and `run -offline`
  must stop before collection on incomplete setup. Serving opens the wizard.
- **Sources.** Seed test sources in the destination with `internal/testdb.SeedSources`.
  Manual and scheduled runners built before a Settings edit must finish using
  their copies without changing saved values, row versions or old origins.
  A new runner uses the new list. Both workflows must drain multiple chunks.
- **Reading.** Check the default minimum of 60 and a saved zero, full interest
  totals and uncapped digest membership. Check generation counts and inserted
  IDs/ordinals before loading a saved digest. High-scoring read or unprocessed
  articles stay out. Test both ends of `(end - 24h, end]` and one microsecond
  after each. Removing either predicate or including the lower edge must fail.
  Check the saved digest denominator across mark, reload and regeneration.
  Exercise an empty draft, stable interest and unused source identities,
  retained timing while paused and exactly one requested first collection.
- **Reading activity.** Verify inactive dates, older marks and unread reversals,
  distinct publication dates, renamed sources, overlapping topics, ten-row
  pages and zero denominators. Unmatched publications appear in Statistics
  source details and remain absent from ordinary lists.

When changing SQL coverage, update the list, guard and
[guard regressions](../.github/scripts/check-evidence.test.mjs) together.
Omit a child or group while keeping the parent and package green. Also omit
a suite or package, mark FAIL/SKIP/NOT RUN, duplicate a PASS or swap identities
at the same count. Include both migration upgrade paths, all digest
sources and thresholds, both manual/scheduled paths and all isolation forms.
Also try removing every migration and leaving only a pure store test.
Reject each defect and accept restored evidence.

## Offline evaluation

Use the [versioned suite](../internal/evaluation/scenarios.json) to determine
the required cases independently of the report. Every case, including heldout,
needs exactly one trial-1 PASS for each adapter (`openai` and `claude`).
Reject omissions, unexpected or duplicate identities, same-count substitutions,
FAIL, SKIP and NOT RUN. All four SQL checks must pass exactly once.

- `SQL priority/eligibility/order/ties`
- `assessment bounded retries`
- `retrieval bounded retries and recovery`
- `roundup bounded retries`

Filtered runs such as `make eval ARGS="-split development"` are useful locally.
They cannot satisfy full CI. See [AI evaluation](ai-evaluation.md) for options.

## Browser checks

`make browser-smoke` uses the locked tools in `ui/` and Chromium against real Go
handlers and assets. Requests stay on loopback. Synthetic stores persist across
requests in the same process. SQL tests cover database persistence. Browser tools
stay out of Docker builds. Set `ZIBA_CHROMIUM_EXECUTABLE` to use installed Chromium.

| Project | Viewport | Scheme | Mobile and touch | Page JavaScript |
| --- | --- | --- | --- | --- |
| `desktop` | 1280×900 | light | no | on |
| `phone` | 390×844 | dark | yes | on |
| `phone-no-js` | 390×844 | light | yes | off |

Require one PASS per project for **each** journey in a fresh Playwright JSON
report. The [runner](../.github/scripts/browser-smoke.mjs) owns a unique temporary
report outside Go test selection. Verify these outcomes.

1. Read the introduction, toggle a suggestion back to an empty draft,
   add a topic and source, then complete setup without collecting.
2. Check direct original links, expandable summaries, inline mark and Undo,
   escaped reader content and persisted read state with keyboard navigation.
   Reload after marking read. From an expanded story or newsletter, check
   the More actions trigger and offset after Cancel and a confirmed save.
3. Check the empty digest, Settings navigation, quick edits and Discard
   as detailed below. At 390px return from Integrations to the Settings
   index and Tab to By day and Archive. Check both focus rings fit.
4. Explore Statistics and independent histories. Verify seven daily totals,
   six five-day groups, date selection, ten-article paging and the System
   health and AI usage display defaults and switches. Verify independent
   five-date paging in both directions across 30 dates, 20 distinct sources
   per collection date, selected-day labels and figures, interest-token rows,
   stable totals, keyboard fragment focus and Back. Require a readable
   Interests panel and unbroken sample labels on its list and detail pages.
   After two **Show 10 more** actions, follow a third-batch reader link and
   check that Back restores the expansion, focus and scroll position. Only
   one adjacent batch of ten summaries is needed to restore this position.
   Repeat narrow and enlarged.
5. Confirm prompt errors for missing articles and unavailable storage,
   including Statistics (404/500). Check the default magazine’s type, masthead
   divider, accent, progress, interest labels and story rules. Switch styles
   through the desktop menu or phone sheet. Verify the headline and paper
   colors of all four styles and the Pixel-only credit. Confirm hover on the
   desktop style picker before opening and after Escape.
   Reject a valid score write in the error fixture, then discard the attempted
   value and confirm the saved score returns. Block individual scripts and
   all scripts to check read toggles, native selectors, preference Undo and
   appearance submission. Verify each toggle sends one correct POST.
6. Check digest and interest totals above 50, pages of 50/50/1 cards and
   the empty page beyond the last result. Check middle and last pages at
   320px with normal and doubled text, including the Schedule link.
7. Check browsing feedback and reflow. With scripts, test tag entry and
   reject a read request on By day and Archive. Verify the error without
   success feedback, then retry and check both messages and toggle focus.
   On the scripted phone, mark read and resize without intervening input.
   Check the same focus target and its bounds before another click can
   scroll it into view.
   Repeat after a deliberate scroll. On phones also verify sparse dates
   and, without scripts, stable article anchors after read changes, report
   cancellation and Linkwarden cancellation.
8. Hold the first deferred script while editing native fields, then let
   initialization finish. Check Digest Save and Discard, paused timing,
   Integrations, source and priority changes, By day, Statistics and
   Appearance. Verify keyboard focus survives enhancement of the Reports
   origin and Statistics date controls and sorting of the interest list.
   Check one explicit submission per write. Wait for the redirected page
   to load and check its saved defaults before reloading to verify persistence.
   Exercise the same fields with JavaScript disabled.

All eight journeys are mandatory in each of the three profiles. Require
24 distinct passes. Each project must configure zero retries and 20,000ms.
Each test must retain that timeout and report one result with retry index
zero and a duration between 0 and 20,000ms inclusive.

On desktop and at 390 and 320px, check six distinct Settings labels and URLs
(Interests, Sources, Digest, Schedule, Appearance and Integrations). Check both
link and summary dimensions, each expected value and the text range of every
line against the viewport and all clipping ancestors after scrolling that
link into view. Require a 44px minimum link height. Traverse all six with
Tab and Shift+Tab. Enter must open each matching pane, update its current
selection and show the expected heading and usable controls. Check the
filter choices and matching counts after a source edit or cancellation.
With scripts active on phones check word-wise source search, disabled
empty results, chip focus,
Reset and Discard focus on the three explicit-save preferences. After
Discard, verify the label, first control and both focus outlines fit before
pressing Tab. Tab must reach the first control without moving the page. Follow
Settings back to the same visible, focused index link with and without scripts. Check the
Digest minimum and explanation and return to Sources for the capture.
In isolated controls, duplicate a destination, substitute a label, clip a
summary inside a nested wrapper, hide a heading or form, or block Enter. Each must fail its matching assertion and pass when
restored. Also collapse the Statistics Interests panel to zero width on the
list and detail pages. The explicit width assertion must catch the defect
even if the viewport itself has no horizontal overflow. Challenge the
magazine assertions by changing the default wordmark weight or removing
the progress rule. Restore each controlled change before retesting.

Document client width must match the configured
viewport and contain the scroll width. Mobile `innerWidth` can grow around
overflow. Check linked CSS rules and applied body/main styles.

### Challenge the browser evidence

- Check resolved browser, mobile and viewport fixtures and observe touch,
  color scheme and actual page scripting before every journey. A parser-inserted
  script detects disabled JavaScript even when automation can evaluate code.
  Reject missing annotations, duplicated profiles under different names and
  project or test overrides that change effective settings.
- Reject missing profiles, journeys or attempts, skips, expected failures,
  failures, interruptions, duplicates and retries. Keep only a passing
  second attempt, then separately try a longer project or test timeout,
  a 25-second pass and a project with retries enabled. Reject each altered
  report and verify the restored one. Try `GOFLAGS=-skip=TestBrowserSmoke`,
  a skipped Go wrapper and a renamed wrapper with clean and stale reports.
- Break wrapping, crop labels horizontally or vertically, block Enter or remove
  the stylesheet in isolation. Each defect must fail the intended check.
  Restore each control and verify it passes.

### Manual preview

The preview holds four loopback servers without launching Playwright. Keep the
URL file private. Open `/stats` on `populated`, `empty` or `error`, then stop
the Go test. The fixture uses no application configuration or external services.

```sh
ZIBA_SMOKE_PREVIEW=/tmp/ziba-preview.json go test -tags=browsersmoke \
  -run '^TestBrowserSmoke$' -count=1 -v -timeout=30m ./internal/web
```

Prefix the command with `TZ=America/New_York` to inspect dates west of UTC.
Collection should show 20 December 2026 and analysis 19 December 2026, matching
links and actions. Other event timestamps still use local time.

Statistics regressions also run in fresh UTC, Europe/Rome and America/New_York
processes. Only an explicit test flag selects child mode. Each child must emit
one completion with zone, offset and test identity, then finish with its own
named PASS. Reject missing, duplicate, skipped or mismatched evidence, including
late skips and cleanup failures.

## Timing and evidence

Check the latest commit and run link. Every prerequisite must pass. The final
job rejects failures, cancellations and skips. Job times include setup and
builds. The **300-second target** includes downstream waits from the first job
start and excludes the initial queue. Record cold and warm cache runs separately
and report overruns without dropping checks.

CI keeps artifacts for 14 days, including Go JSON and coverage, evaluation
JSON/Markdown and `ui/results/report.json` with setup, reader, source settings,
Statistics and article-count screenshots. Failures also retain traces and screenshots. These checks do not
establish accessibility, real-device behavior, live service quality or long-term
reliability. Record those separately when authorized.

PR builds use `push: false` without registry login, signing or deployment.
[Tagged releases](../.github/workflows/image.yml) cover amd64 and arm64 separately.
CI does not set branch protection or authorize a merge.
