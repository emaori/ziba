# CI and local verification

[Ziba CI](../.github/workflows/evaluation.yml) runs on every pull request, push
to main and manual dispatch. Independent jobs run in parallel:

| Check | Evidence |
| --- | --- |
| Formatting, tagged vet and builds | Read-only `make fmt-check`; vet for ordinary, integration, integration/testdbisolation, trace, dryrun, realrun, capture and browsersmoke builds; both binaries; production dependencies exclude evaluation code |
| Go suite | Every ordinary package with `-count=1 -race -coverprofile`, plus the offline tagged database isolation test; disposable PostgreSQL 17; combined JSON events and coverage artifact |
| Offline evaluation | Both production adapters with synthetic replies; all scenarios and four SQL checks; JSON/Markdown reports |
| Browser checks | All helper tests and SQL guard regressions; real Chromium against Go handlers/templates/CSS/JS with synthetic in-memory stores |
| Container builds | Application and Firefox helper, independently, Linux amd64, `push: false`; no registry login or deployment |
| CI evidence and timing | Fails if any prerequisite failed, was canceled or skipped; summarizes job durations and the observed feedback window |

SQL package skips, missing package completion, missing named SQL tests/subtests,
incomplete provider/case results or missing evaluation SQL checks fail the evidence guard. A successful `go test` or
evaluation exit alone is insufficient. The Go guard requires exactly one PASS for each test identity below; CI uses
`-count=1`:

| Package | Required SQL evidence |
| --- | --- |
| `internal/store` | `TestDatabaseIsolation` and the ten children below; `TestTokenTallies`; `TestNewsletterOriginsSurviveDeduplication`; `TestInterestThresholdPersistence`; `TestEligibilityUsesRelevanceAndOrderingUsesReadingValue`; `TestInterestTotalIgnoresPagination`; `TestDigestMembershipHasNoPageLimit`; `TestDigestUsesTotalScoreThreshold` plus `/rss/threshold_0`, `/rss/threshold_60`, `/rss/threshold_90`, `/rss/threshold_100`, `/newsletter/threshold_0`, `/newsletter/threshold_60`, `/newsletter/threshold_90`, `/newsletter/threshold_100`; `TestLatestDigestRechecksStoredScoreThreshold`; `TestConfigurationMigrationPreservesExistingData`; `TestScoreFeedbackRemovalMigration` plus `/from_version_16` and `/from_version_17`; `TestRetiredSourceTypesMigration`; `TestNewsletterProvenanceMigrationPreservesContent`; `TestArticleScoringMigrationPreservesArticles` |
| `internal/job` | `TestDatabaseIsolation` and the ten children below; `TestManualAndScheduledRunsShareTheDrainingWorkflow` plus `/manual` and `/scheduled`; `TestCollectUsesConfiguredBrowserSidecar`; `TestNewsletterCollectionRetainsMessagesAndArticleOrigins`; `TestCollectionReportsFirstFailureGroupsAndRecovers`; `TestNewsletterUncertaintyReportsRetainedMessageWithoutArticle`; `TestHydrateRecordsWhatBecameOfEachItem`; `TestRetrievalFailureRetainsFallbackAndRecovers` |
| `internal/evaluation` | `TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips` |
| `cmd/ziba` | `TestStartupDatabaseIsolation` and the ten children below; `TestCollectionSourceSnapshot` plus `/manual` and `/scheduled`; `TestStartupMigrations` plus `/fresh_setup`, `/up_to_date_setup`, `/incomplete_command`, `/incomplete_run_offline`, `/configured_no_schedule`, `/configured_offline`, `/missing_key_fallback`, `/analyzer_failure`, `/journal_failure`, `/schedule_failure`, `/migration_failure`; `TestMigrateCommandReporting` |
| `internal/integration` (tagged, offline selection) | `TestDatabaseIsolation` and the ten children below |
| `internal/testdb` | `TestAdminSnapshotDetectsNamespaceChanges` plus `/identity`, `/owner` and `/acl` |

Each `TestDatabaseIsolation` or `TestStartupDatabaseIsolation` parent requires
`/url`, `/postgresql_url`, `/dbname_override`,
`/database_override`, `/both_overrides`, `/encoded_override`, `/keyword_dbname`,
`/keyword_database`, `/keyword_both`, and `/keyword_quoted` exactly once.
Each invokes the suite's real migration/reset helper, checks `current_database()`
and compares the original admin schema/catalog snapshot and marker rows before
and after. Namespace OIDs, ownership and ACLs are included, so dropping and
recreating an empty `public` schema cannot pass as unchanged. The shared `internal/testdb` builder checks the exact DSN through
`pgxpool.ParseConfig`; actual pool/connection configurations are checked again
before destructive SQL. The pure parser regressions also cover escaped passwords,
encoded query aliases and invalid targets without opening PostgreSQL.
The matrix generates alternative DSN forms only for a single disposable TCP
endpoint whose effective configuration has TLS disabled and no fallback hosts.
Other transports are refused before connecting or constructing probe DSNs.
The ordinary target builder preserves TLS and the original connection settings.
The tagged isolation test prepares the database and seeds a synthetic mailbox.
It checks that the fixture gets the destination ID and creation time and that
credentials stay in memory. It never opens a mailbox. The separate
`integration,testdbisolation` build selection excludes all live integration test
functions; the ordinary `integration` selection excludes the destructive matrix.
`TestMain` runs selected tests without eager collection, mailbox or provider setup.

These cases use PostgreSQL helpers; a pure store unit test cannot substitute for
them. Keep the guard and its regressions updated when renaming required tests or
adding database coverage. Guard regressions omit, skip, fail and mark NOT RUN
for required digest identities while retaining green parent/package results.
They reject either missing source group, the whole digest matrix, duplicate PASS
records and same-count identity substitutions. Both digest parents and all eight
source/threshold children must pass; a parent or result count cannot replace a
child. The tests also reject evidence with all migrations removed or only the
pure store unit test left. Both score-feedback upgrade subtests must pass even
when their parent and package remain green.

Isolation evidence regressions omit each child, all children, each entire suite
and each package; mark FAIL/SKIP/NOT RUN; duplicate records or substitute names
at the same total while retaining green parent/package results. Every invalid
record set is rejected, and restored complete evidence passes.

The source snapshot tests build manual and scheduled runners before a Settings
save, use a loopback feed fixture and verify both stored values and PostgreSQL
row versions after collection. A fresh runner must use the new sources.
Both children of each snapshot and drain test must pass even if the parent is
green. Tests that supply their own sources must seed rows in the destination
database before collection. `internal/testdb.SeedSources` returns the assigned
IDs and creation times without saving newsletter credentials.

The interest settings test checks the database default of 60 and verifies that
a saved minimum score of 0 survives a configuration reload.

Article-total SQL evidence also requires both complete-interest-count and
uncapped-Digest test identities. Guard regressions keep package success while
omitting either or both, marking FAIL/SKIP/NOT RUN, duplicating a PASS, or
substituting identities at an unchanged total. Restored evidence must pass.

Startup SQL tests count migrator entries, including no-ops, with a database event
trigger in the dedicated `ziba_startup_test` database. They require a disposable
PostgreSQL superuser, as supplied by the CI service, and verify migration reporting
before later fatal errors or analyzer fallback. On fresh databases, `run` and
`run -offline` must each return the setup guidance before collection or analysis
starts. Serving still allows the setup wizard. All eleven startup children and the
explicit migration-command test must pass exactly once. Guard regressions reject
missing children or groups, FAIL/SKIP/NOT RUN, duplicates and same-count identity
substitutions while keeping parent/package results green; restored evidence passes.

Digest generation fixtures check returned counts and the raw inserted membership
before saved-digest reads can mask selection errors. Matching high-total fixtures
include read and unprocessed articles, the exact lower edge of the rolling window,
one microsecond inside it, the inclusive end and one microsecond after it. Isolated
removals of generation's unread/processed predicates and an inclusive lower edge
must fail; restored controls pass.

The full CI evaluation guard reads case identities from the versioned
`internal/evaluation/scenarios.json`, independently of report selection/results.
Every case, including heldout cases, must have exactly one PASS for `openai` and
one for `claude` at trial 1. Missing cases/providers, duplicates (including
same-total substitutions), unexpected identities, FAIL, SKIP and NOT RUN are
rejected; all four SQL checks remain mandatory. No fixed result total is used.
Intentional partial runs through `make eval ARGS="-split development"` or case,
tag and provider filters remain available locally; they cannot satisfy this full
CI guard.

CI has no provider keys and uses job-local PostgreSQL services
with permission to create the fixed store/job/startup test databases. Each job has its
own instance; do not run concurrent copies of a package suite on one instance.
Within the Go job, `ZIBA_DATABASE_URL` uses the separate `postgres` admin database
while `ZIBA_EVAL_TEST_DATABASE_URL` uses `ziba_eval_ci`. Evaluation creates and
drops owned schemas concurrently; sharing its database with admin preservation
snapshots would make unrelated changes fail isolation checks.

`image.yml` remains the separate semver-tag release path. PR builds cannot
publish images, sign releases or deploy. Release validation still covers both
amd64 and arm64; PR container checks cover amd64.

## Reproduce checks

Use the Go version in `go.mod`, Node 24, and an isolated PostgreSQL 17 instance
owned by this test run. The two URLs below must point at that disposable server.
The evaluation database name must begin with `ziba_eval_` and differ from the
admin database. The connection-form matrices require a single TCP endpoint with
`sslmode=disable`; use that setting only on the dedicated disposable server.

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

Use a fresh evaluation output directory when running the guard: the CLI preserves
earlier reports by suffixing new names. `make check` also works locally, but its
test wrapper loads `.env` if present; never let that override the disposable URL.
`make fmt` is the explicit command to fix formatting. `make fmt-check` checks
tracked and untracked non-ignored Go files, preserves filenames with whitespace
or glob characters, and fails on Git discovery or gofmt errors. Its isolated
temporary-repository regressions cover formatted passes, tracked/new formatting
failures, unusual filenames, ignored files and discovery failures. CI never
loads `.env`.

Browser tools in `ui/` are development dependencies and excluded from the Docker
context. Smoke tests run desktop 1280×900 light, phone 390×844 dark/touch, and
phone with JavaScript disabled. They complete setup without collection, read
escaped content, toggle/persist read state, navigate configuration, and check
empty/404/500 states, keyboard focus and horizontal overflow. The existing
empty/configuration journey also checks 30-date Statistics histories with twenty
sources per collection date: independent five-date paging, source disclosure,
preserved totals, keyboard fragment focus and Back, 320px wrapping and enlarged
text. Date-specific source labels and figures catch disclosure of another day’s
rows; both paging directions and the actual interest-token table are checked.
The reader journey also checks complete interest/Digest totals above 50,
50/50/1-card interest paging and read-state totals on reload. Middle and last
interest pages are checked at 320px with normal and doubled text; the global
collection-status row wraps its Schedule link within the available width.
Stats calendar dates are verified in fresh UTC, Europe/Rome and America/New_York
processes. An explicit test flag selects child mode; ambient variables cannot
bypass the parent matrix. Each child must provide exactly one completion with
its observed zone, offset and test identity, plus its final named PASS outcome.
Missing, skipped, duplicate or mismatched evidence fails, including late skips
and cleanup failures after the completion was emitted. Empty and unavailable
Stats use separate safe fixture states. Layout checks
require the document client width to equal the configured viewport and reject
scroll width beyond that client width independently; mobile `innerWidth` can
expand with overflow. They also require the linked stylesheet's rules and
applied body/main styles. Settings links wrap on narrow screens. Sources checks
at 390 and 320 pixels require every Settings link to fit inside the navigation
and viewport with a 44-pixel minimum height. Each link's internal scroll width
and height must also fit its client dimensions so hidden overflow cannot crop
the label. The keyboard journey opens Interests, verifies its URL, selected link
and content, traverses all four links with Tab/Shift+Tab, then presses Enter on
Sources and verifies the changed URL, selected link and source content. Isolated
horizontal/vertical label cropping and blocked Enter controls must fail.
All HTTP browser requests are limited to loopback fixture servers; no feeds,
mailbox or external providers are contacted. Persistence here means the
in-memory store across requests; database persistence is covered separately by
SQL regressions.

`make browser-smoke` also checks the fresh machine-readable Playwright JSON
report against an independent mandatory profile × journey contract. Each of
`desktop`, `phone` and `phone-no-js` must pass setup, reader/read-state,
empty/configuration and missing-article/storage-error journeys exactly once.
A green runner exit or a passing total cannot replace an omitted profile or
journey. Skips, expected failures, failed/interrupted attempts, missing results,
duplicates and retries are rejected. The JSON report is retained as
`ui/results/report.json`. The make-level runner owns a unique temporary report
outside Go test selection. `GOFLAGS=-skip=TestBrowserSmoke`, a skipped or renamed
Go wrapper, or an old successful artifact cannot satisfy a new run. Regression
controls exercise these cases with both clean and stale reports.

Each journey also records its effective profile settings. Before the journey,
resolved Playwright fixtures establish browser/mobile/viewport settings; browser
observations verify touch, color scheme and actual page-script execution (a
parser-inserted script, since automation evaluation still works with JS off).
The guard requires this profile evidence per journey against fixed expectations:
desktop Chromium 1280×900/light/no touch; phone Chromium 390×844/dark/mobile/touch
with JS; phone-no-JS Chromium 390×844/light/mobile/touch without JS. A retained
profile name cannot substitute a duplicate actual configuration. Config and
resolved test-level overrides, missing annotations, omitted/skipped execution and
restored controls are covered.

Screenshots are retained for setup, reader and source settings in every profile;
failures also retain traces and screenshots under `ui/results`. These are smoke
checks, not a complete accessibility, real-device or visual design assessment.
To use an installed Chromium, set `ZIBA_CHROMIUM_EXECUTABLE` to its executable.

## Timing and evidence

The last CI job records each completed job's seconds including tool setup and
builds, and elapsed time from the first job start through the summary. Initial
runner queue time is excluded; downstream waits are included. The target is
300 seconds. A slow run remains fully checked and reports the overrun; do not
remove tests or silently skip SQL to reach the target. Go/module, npm and image
layer caches reduce repeat feedback time; record cold and warm runs separately.

Artifacts are retained for 14 days. The summary and the exact commit/run link
are the evidence for a PR. Confirm every named job and the final gate passed on
the latest revision; the workflow file alone does not configure branch protection
or grant merge permission. Live model quality, real mailboxes/publishers,
cross-browser/device accessibility and long-running behavior need separate
explicitly authorized checks.


For manual UI inspection, the development-only browser fixture can hold its four
loopback servers without launching Playwright. Write URLs to a private temporary
file, then open the `populated` URL with `/stats` (or `empty`/`error` for those
states). Stop the Go test when finished; it never uses application configuration,
PostgreSQL or external services:

```sh
ZIBA_SMOKE_PREVIEW=/tmp/ziba-preview.json go test -tags=browsersmoke \
  -run '^TestBrowserSmoke$' -count=1 -v -timeout=30m ./internal/web
```

To inspect Stats in a server timezone west of UTC, prefix the preview command
with `TZ=America/New_York`. The synthetic UTC-midnight calendar dates must still
show 20 December 2026 for collection and 19 December 2026 for analysis, matching
their action labels and date links. Stats formats these database calendar dates
directly; local formatting of article and other event timestamps is unchanged.
