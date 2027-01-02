import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { browserReport } from './browser-smoke.fixture.mjs';
import { checkGoEvidence, checkEvaluationEvidence, checkBrowserEvidence } from './check-evidence.mjs';

const packages = ['store', 'job', 'evaluation'].map(name => `github.com/emaori/ziba/internal/${name}`);
packages.push('github.com/emaori/ziba/cmd/ziba', 'github.com/emaori/ziba/internal/integration',
  'github.com/emaori/ziba/internal/testdb');
const required = [
  [
    'TestDatabaseIsolation',
    'TestDatabaseIsolation/url',
    'TestDatabaseIsolation/postgresql_url',
    'TestDatabaseIsolation/dbname_override',
    'TestDatabaseIsolation/database_override',
    'TestDatabaseIsolation/both_overrides',
    'TestDatabaseIsolation/encoded_override',
    'TestDatabaseIsolation/keyword_dbname',
    'TestDatabaseIsolation/keyword_database',
    'TestDatabaseIsolation/keyword_both',
    'TestDatabaseIsolation/keyword_quoted',
    'TestTokenTallies',
    'TestNewsletterOriginsSurviveDeduplication',
    'TestInterestThresholdPersistence',
    'TestFinishSetupQueuesFirstCollectionOnce',
    'TestSourceCollectionFailures',
    'TestSourceCollectionFailures/selection',
    'TestSourceCollectionFailures/lifecycle',
    'TestReadingActivity',
    'TestReadingActivity/inactive',
    'TestReadingActivity/mark_dates',
    'TestReadingActivity/calendar_boundaries',
    'TestReadingActivity/overlap_and_visibility',
    'TestDraftAndDigestState',
    'TestDraftAndDigestState/draft_identity',
    'TestDraftAndDigestState/browser_source_conversion',
    'TestDraftAndDigestState/paused_and_completed',
    'TestDraftAndDigestState/snapshot_progress',
    'TestEligibilityUsesRelevanceAndOrderingUsesReadingValue',
    'TestInterestTotalIgnoresPagination',
    'TestDigestMembershipHasNoPageLimit',
    'TestDigestUsesTotalScoreThreshold',
    'TestLatestDigestRechecksStoredScoreThreshold',
    'TestDigestUsesTotalScoreThreshold/rss/threshold_0',
    'TestDigestUsesTotalScoreThreshold/rss/threshold_60',
    'TestDigestUsesTotalScoreThreshold/rss/threshold_90',
    'TestDigestUsesTotalScoreThreshold/rss/threshold_100',
    'TestDigestUsesTotalScoreThreshold/newsletter/threshold_0',
    'TestDigestUsesTotalScoreThreshold/newsletter/threshold_60',
    'TestDigestUsesTotalScoreThreshold/newsletter/threshold_90',
    'TestDigestUsesTotalScoreThreshold/newsletter/threshold_100',
    'TestConfigurationMigrationPreservesExistingData', 'TestScoreFeedbackRemovalMigration',
    'TestScoreFeedbackRemovalMigration/from_version_16', 'TestScoreFeedbackRemovalMigration/from_version_17',
    'TestRetiredSourceTypesMigration', 'TestNewsletterProvenanceMigrationPreservesContent',
    'TestArticleScoringMigrationPreservesArticles'],
  [
    'TestDatabaseIsolation',
    'TestDatabaseIsolation/url',
    'TestDatabaseIsolation/postgresql_url',
    'TestDatabaseIsolation/dbname_override',
    'TestDatabaseIsolation/database_override',
    'TestDatabaseIsolation/both_overrides',
    'TestDatabaseIsolation/encoded_override',
    'TestDatabaseIsolation/keyword_dbname',
    'TestDatabaseIsolation/keyword_database',
    'TestDatabaseIsolation/keyword_both',
    'TestDatabaseIsolation/keyword_quoted',
    'TestManualAndScheduledRunsShareTheDrainingWorkflow',
    'TestManualAndScheduledRunsShareTheDrainingWorkflow/manual',
    'TestManualAndScheduledRunsShareTheDrainingWorkflow/scheduled',
    'TestCollectUsesConfiguredBrowserSidecar',
    'TestNewsletterCollectionRetainsMessagesAndArticleOrigins',
    'TestCollectionReportsFirstFailureGroupsAndRecovers',
    'TestNewsletterUncertaintyReportsRetainedMessageWithoutArticle',
    'TestHydrateRecordsWhatBecameOfEachItem', 'TestRetrievalFailureRetainsFallbackAndRecovers'],
  ['TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips'],
  [
    'TestStartupDatabaseIsolation',
    'TestStartupDatabaseIsolation/url',
    'TestStartupDatabaseIsolation/postgresql_url',
    'TestStartupDatabaseIsolation/dbname_override',
    'TestStartupDatabaseIsolation/database_override',
    'TestStartupDatabaseIsolation/both_overrides',
    'TestStartupDatabaseIsolation/encoded_override',
    'TestStartupDatabaseIsolation/keyword_dbname',
    'TestStartupDatabaseIsolation/keyword_database',
    'TestStartupDatabaseIsolation/keyword_both',
    'TestStartupDatabaseIsolation/keyword_quoted',
    'TestCollectionSourceSnapshot',
    'TestCollectionSourceSnapshot/manual',
    'TestCollectionSourceSnapshot/scheduled',
    'TestStartupMigrations',
    'TestStartupMigrations/fresh_setup', 'TestStartupMigrations/up_to_date_setup',
    'TestStartupMigrations/incomplete_command', 'TestStartupMigrations/incomplete_run_offline',
    'TestStartupMigrations/configured_no_schedule',
    'TestStartupMigrations/configured_offline', 'TestStartupMigrations/missing_key_fallback',
    'TestStartupMigrations/analyzer_failure', 'TestStartupMigrations/journal_failure',
    'TestStartupMigrations/schedule_failure', 'TestStartupMigrations/migration_failure',
    'TestMigrateCommandReporting'],
  [
    'TestDatabaseIsolation',
    'TestDatabaseIsolation/url',
    'TestDatabaseIsolation/postgresql_url',
    'TestDatabaseIsolation/dbname_override',
    'TestDatabaseIsolation/database_override',
    'TestDatabaseIsolation/both_overrides',
    'TestDatabaseIsolation/encoded_override',
    'TestDatabaseIsolation/keyword_dbname',
    'TestDatabaseIsolation/keyword_database',
    'TestDatabaseIsolation/keyword_both',
    'TestDatabaseIsolation/keyword_quoted',
  ],
  ['TestAdminSnapshotDetectsNamespaceChanges',
    'TestAdminSnapshotDetectsNamespaceChanges/identity',
    'TestAdminSnapshotDetectsNamespaceChanges/owner',
    'TestAdminSnapshotDetectsNamespaceChanges/acl'],
];
const passing = packages.flatMap((Package, index) => [
  ...required[index].map(Test => ({ Package, Test, Action: 'pass' })),
  { Package, Action: 'pass' },
]);
const encode = events => events.map(event => JSON.stringify(event)).join('\n');

test('SQL guard accepts complete Go evidence and rejects skipped, missing, failed or truncated evidence', () => {
  checkGoEvidence(encode(passing));
  for (const Action of ['skip', 'fail']) {
    for (const Package of packages) {
      assert.throws(() => checkGoEvidence(encode([...passing, { Package, Test: 'TestMigration', Action }])));
    }
  }
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => event.Package !== packages[0]))));
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => event.Test))));
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => !event.Test))));
  assert.throws(() => checkGoEvidence(''));
  assert.throws(() => checkGoEvidence('{bad json'));
});

test('SQL guard requires each named database case even when its package passes', () => {
  for (const record of passing.filter(event => event.Test)) {
    const without = passing.filter(event => event !== record);
    assert.throws(() => checkGoEvidence(encode(without)), /required SQL test did not pass/);
    for (const Action of ['skip', 'fail', 'NOT RUN']) {
      assert.throws(() => checkGoEvidence(encode([...without, { ...record, Action }])), /SQL package/);
    }
    assert.throws(() => checkGoEvidence(encode([...passing, record])), /did not pass exactly once/);
  }
  // Keep the store's real pure unit test and successful package completion.
  const unitOnly = passing.filter(event => event.Package !== packages[0] || !event.Test);
  unitOnly.push({ Package: packages[0], Test: 'TestStringSliceStoresOmittedValuesAsEmptyArray', Action: 'pass' });
  assert.throws(() => checkGoEvidence(encode(unitOnly)), /required SQL test did not pass/);
  const noMigrations = passing.filter(event => !event.Test?.includes('Migration'));
  assert.throws(() => checkGoEvidence(encode(noMigrations)), /required SQL test did not pass/);
});

test('manual and scheduled collection must each pass in both source snapshot and drain tests', () => {
  for (const parent of ['TestCollectionSourceSnapshot', 'TestManualAndScheduledRunsShareTheDrainingWorkflow']) {
    const children = [parent + '/manual', parent + '/scheduled'];
    const without = passing.filter(event => !children.includes(event.Test));
    assert.ok(without.some(event => event.Test === parent));
    assert.throws(() => checkGoEvidence(encode(without)), /did not pass exactly once/);
    for (const child of children) {
      const duplicate = passing.map(event => children.includes(event.Test) ? { ...event, Test: child } : event);
      assert.throws(() => checkGoEvidence(encode(duplicate)), /did not pass exactly once/);
    }
    checkGoEvidence(encode(passing));
  }
});

test('startup SQL identities cannot be replaced by green parents, duplicates or unrelated command tests', () => {
  const Package = 'github.com/emaori/ziba/cmd/ziba';
  const identities = ['TestStartupMigrations', 'TestMigrateCommandReporting', ...[
    'fresh_setup', 'up_to_date_setup', 'incomplete_command', 'incomplete_run_offline', 'configured_no_schedule',
    'configured_offline', 'missing_key_fallback', 'analyzer_failure', 'journal_failure',
    'schedule_failure', 'migration_failure',
  ].map(name => `TestStartupMigrations/${name}`)];
  const reject = (events, reason) => {
    assert.ok(events.some(event => event.Package === Package && !event.Test && event.Action === 'pass'));
    assert.throws(() => checkGoEvidence(encode(events)), reason);
    checkGoEvidence(encode(passing));
  };
  checkGoEvidence(encode(passing));
  for (const Test of identities) {
    const record = { Package, Test, Action: 'pass' };
    const without = passing.filter(event => event.Package !== Package || event.Test !== Test);
    reject(without, /required SQL test did not pass exactly once/);
    for (const Action of ['fail', 'skip', 'NOT RUN']) {
      reject([...without, { ...record, Action }], /SQL package/);
    }
    reject([...passing, record], /did not pass exactly once/);
    const substitute = identities.find(name => name !== Test);
    for (const replacement of [substitute, 'TestRun']) {
      const sameCount = passing.map(event => event.Package === Package && event.Test === Test
        ? { ...record, Test: replacement } : event);
      assert.equal(sameCount.length, passing.length);
      reject(sameCount, /did not pass exactly once/);
    }
  }
  const manualRuns = identities.filter(name => name.startsWith('TestStartupMigrations/incomplete_'));
  for (const omitted of [manualRuns, identities.filter(name => name.includes('/')), identities]) {
    reject(passing.filter(event => event.Package !== Package || !omitted.includes(event.Test)),
      /required SQL test did not pass exactly once/);
  }
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => event.Package !== Package))), /SQL package/);
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => event.Package !== Package || event.Test))), /SQL package/);
  checkGoEvidence(encode(passing));
});

test('digest parents and complete source/threshold matrix must pass exactly once', () => {
  const digest = required[0].filter(name => name.startsWith('TestDigestUsesTotalScoreThreshold') ||
    name === 'TestLatestDigestRechecksStoredScoreThreshold');
  checkGoEvidence(encode(passing));
  for (const Test of digest) {
    const without = passing.filter(event => event.Test !== Test);
    // Other children, the parent and package remain green when one is omitted.
    assert.throws(() => checkGoEvidence(encode(without)), /required SQL test did not pass exactly once/);
    for (const Action of ['skip', 'fail', 'NOT RUN']) {
      assert.throws(() => checkGoEvidence(encode([...without, { Package: packages[0], Test, Action }])), /SQL package/);
    }
    const duplicate = { Package: packages[0], Test, Action: 'pass' };
    assert.throws(() => checkGoEvidence(encode([...passing, duplicate])), /did not pass exactly once/);
    const another = digest.find(name => name !== Test);
    const sameCount = passing.map(event => event.Test === another ? duplicate : event);
    assert.equal(sameCount.length, passing.length);
    assert.throws(() => checkGoEvidence(encode(sameCount)), /did not pass exactly once/);
    checkGoEvidence(encode(passing));
  }
  for (const omitted of [
    digest.filter(name => name.includes('/rss/')),
    digest.filter(name => name.includes('/newsletter/')),
    digest.filter(name => name.includes('/')),
    digest,
  ]) {
    const events = passing.filter(event => !omitted.includes(event.Test));
    assert.throws(() => checkGoEvidence(encode(events)), /required SQL test did not pass exactly once/);
    checkGoEvidence(encode(passing));
  }
});

// These identities come from the article-total acceptance checks, independently
// of the guard's required list and its passing fixture above.
test('article-count SQL cases must each pass exactly once despite green package totals', () => {
  const counts = ['TestInterestTotalIgnoresPagination', 'TestDigestMembershipHasNoPageLimit'];
  const record = Test => ({ Package: packages[0], Test, Action: 'pass' });
  const reject = (events, reason) => {
    assert.ok(events.some(event => event.Package === packages[0] && !event.Test && event.Action === 'pass'));
    assert.throws(() => checkGoEvidence(encode(events)), reason);
    checkGoEvidence(encode(passing));
  };
  checkGoEvidence(encode(passing));
  for (const Test of counts) {
    const without = passing.filter(event => event.Test !== Test);
    reject(without, /required SQL test did not pass exactly once/);
    for (const Action of ['fail', 'skip', 'NOT RUN']) {
      reject([...without, { ...record(Test), Action }], /SQL package/);
    }
    reject([...passing, record(Test)], /did not pass exactly once/);
    const substitute = counts.find(name => name !== Test);
    const sameCount = passing.map(event => event.Test === Test ? record(substitute) : event);
    assert.equal(sameCount.length, passing.length);
    reject(sameCount, /did not pass exactly once/);
    const unrelated = passing.map(event => event.Test === Test ? record('TestUnrelatedCount') : event);
    assert.equal(unrelated.length, passing.length);
    reject(unrelated, /required SQL test did not pass exactly once/);
  }
  reject(passing.filter(event => !counts.includes(event.Test)), /required SQL test did not pass exactly once/);
});

test('SQL guard rejects missing, skipped or failing evaluation checks even if the CLI exits successfully', () => {
  const database = ['SQL priority/eligibility/order/ties', 'assessment bounded retries',
    'retrieval bounded retries and recovery', 'roundup bounded retries'].map(name => ({ name, status: 'PASS' }));
  const report = { mode: 'offline', database, results: evaluationResults() };
  checkEvaluationEvidence(JSON.stringify(report));
  for (const status of ['SKIP', 'FAIL', 'REVIEW', 'NOT RUN']) {
    assert.throws(() => checkEvaluationEvidence(JSON.stringify({ ...report, database: [{ ...database[0], status }, ...database.slice(1)] })));
  }
  for (const invalid of [{}, { ...report, mode: 'live' }, { ...report, database: database.slice(1) },
    { ...report, database: [...database, database[0]] }]) {
    assert.throws(() => checkEvaluationEvidence(JSON.stringify(invalid)));
  }
});

const versionedSuite = JSON.parse(readFileSync(new URL('../../internal/evaluation/scenarios.json', import.meta.url), 'utf8'));
function evaluationResults() {
  return versionedSuite.cases.flatMap(item => ['openai', 'claude'].map(provider => ({
    case_id: item.id, provider, trial: 1, status: 'PASS',
  })));
}
function evaluationReport() {
  return { mode: 'offline', results: evaluationResults(), database: [
    'SQL priority/eligibility/order/ties', 'assessment bounded retries',
    'retrieval bounded retries and recovery', 'roundup bounded retries',
  ].map(name => ({ name, status: 'PASS' })) };
}

test('migration parent and package PASS cannot replace either or both nested upgrade paths', () => {
  const children = required[0].filter(name => name.includes('/from_version_'));
  for (const omitted of [[children[0]], [children[1]], children]) {
    const events = passing.filter(event => !omitted.includes(event.Test));
    assert.throws(() => checkGoEvidence(encode(events)), /required SQL test did not pass/);
    checkGoEvidence(encode(passing));
  }
});

test('full evaluation requires each versioned case for each provider, independently of selection or report suite', () => {
  const control = evaluationReport();
  checkEvaluationEvidence(JSON.stringify(control));
  for (let index = 0; index < control.results.length; index++) {
    const without = control.results.filter((_, n) => n !== index);
    const altered = { ...control, results: without };
    assert.throws(() => checkEvaluationEvidence(JSON.stringify(altered)), /required evaluation case is absent/);
    for (const status of ['FAIL', 'SKIP', 'NOT RUN', 'REVIEW']) {
      altered.results = control.results.map((result, n) => n === index ? { ...result, status } : result);
      assert.throws(() => checkEvaluationEvidence(JSON.stringify(altered)), /must pass exactly once/);
    }
    // Duplicate substitution keeps the passing total unchanged.
    altered.results = [...without, without[0]];
    assert.throws(() => checkEvaluationEvidence(JSON.stringify(altered)), /must pass exactly once/);
    checkEvaluationEvidence(JSON.stringify(control));
  }
  const heldout = new Set(versionedSuite.cases.filter(item => item.split === 'heldout').map(item => item.id));
  for (const results of [control.results.filter(result => !heldout.has(result.case_id)),
    control.results.filter(result => result.provider !== 'claude'), []]) {
    const filtered = { ...control, results, selection: { split: 'development', providers: ['openai'] },
      suite: { cases: versionedSuite.cases.filter(item => !heldout.has(item.id)) } };
    assert.throws(() => checkEvaluationEvidence(JSON.stringify(filtered)), /required evaluation case is absent/);
  }
  for (const change of [{ provider: 'unknown' }, { case_id: 'invented' }, { trial: 2 }]) {
    assert.throws(() => checkEvaluationEvidence(JSON.stringify({ ...control,
      results: [{ ...control.results[0], ...change }, ...control.results.slice(1)] })), /must pass exactly once/);
  }
  checkEvaluationEvidence(JSON.stringify(control));
});

// Contract from the required journeys, not Playwright's discovered/filtered tests.
const journeys = [
  'complete the setup journey without collection',
  'read escaped content and persist read state with keyboard navigation',
  'empty digest and configuration remain usable',
  'missing article and unavailable storage show errors promptly',
  'page through article counts and keep reading controls visible after reflow',
  'keep reading focus and feedback across browsing and narrow reflow',
  'explore reading statistics and independent histories',
  'preserve edits made before scripts initialize or without scripting',
];

test('browser guard requires every profile/journey PASS and rejects omissions, skips, failures and duplicate substitutions', () => {
  const control = browserReport();
  assert.deepEqual(control.suites[0].specs.map(spec => spec.title), journeys);
  checkBrowserEvidence(JSON.stringify(control));
  for (let journey = 0; journey < journeys.length; journey++) {
    for (let profile = 0; profile < 3; profile++) {
      const probe = mutate => {
        const report = browserReport();
        mutate(report.suites[0].specs[journey], profile);
        assert.throws(() => checkBrowserEvidence(JSON.stringify(report)), /browser journey/);
        checkBrowserEvidence(JSON.stringify(control));
      };
      probe((spec, n) => spec.tests.splice(n, 1));
      for (const status of ['failed', 'skipped', 'interrupted', 'timedOut', 'NOT RUN']) {
        probe((spec, n) => { spec.tests[n].results[0].status = status; });
      }
      probe((spec, n) => { spec.tests[n].results = []; });
      probe((spec, n) => { spec.tests[n].results.push({ status: 'passed' }); });
      for (const retry of [1, '0', undefined]) {
        probe((spec, n) => { spec.tests[n].results[0].retry = retry; });
      }
      for (const duration of [20_001, -1, '100', undefined]) {
        probe((spec, n) => { spec.tests[n].results[0].duration = duration; });
      }
      probe((spec, n) => { spec.tests[n].timeout = 35_000; });
      probe((spec, n) => { spec.tests[n].timeout = 35_000; spec.tests[n].results[0].duration = 25_000; });
      probe((spec, n) => { spec.tests.push(spec.tests[n]); });
      probe((spec, n) => { spec.tests[n] = spec.tests[(n + 1) % 3]; });
      // An expected failure is not passing smoke evidence.
      probe((spec, n) => { spec.tests[n].expectedStatus = 'failed'; spec.tests[n].results[0].status = 'failed'; });
    }
    const omittedJourney = browserReport();
    omittedJourney.suites[0].specs.splice(journey, 1);
    assert.throws(() => checkBrowserEvidence(JSON.stringify(omittedJourney)), /required browser journey is absent/);
  }
  for (const profile of ['desktop', 'phone', 'phone-no-js']) {
    const missingProfile = browserReport();
    for (const spec of missingProfile.suites[0].specs) spec.tests = spec.tests.filter(test => test.projectName !== profile);
    assert.throws(() => checkBrowserEvidence(JSON.stringify(missingProfile)), /required browser journey is absent/);
  }
  for (const report of [{}, { ...control, errors: [{ message: 'runner error' }] }, { ...control, suites: [] }]) {
    assert.throws(() => checkBrowserEvidence(JSON.stringify(report)));
  }
  checkBrowserEvidence(JSON.stringify(control));
});


test('browser guard requires the fixed project budget even when every reported attempt was fast', () => {
  for (const project of [0, 1, 2]) {
    for (const override of [{ retries: 1 }, { retries: undefined }, { timeout: 0 }, { timeout: 35_000 },
      { timeout: undefined }, { name: 'other' }]) {
      const report = browserReport();
      Object.assign(report.config.projects[project], override);
      assert.throws(() => checkBrowserEvidence(JSON.stringify(report)), /browser projects/);
    }
  }
  const report = browserReport();
  report.suites[0].specs[0].tests[0].results[0].duration = 20_000;
  checkBrowserEvidence(JSON.stringify(report));
  delete report.config;
  assert.throws(() => checkBrowserEvidence(JSON.stringify(report)), /browser projects/);
});

test('browser guard requires effective profile evidence, not only project names', () => {
  const control = browserReport();
  checkBrowserEvidence(JSON.stringify(control));
  for (let profile = 0; profile < 3; profile++) {
    for (const change of [ { viewport: { width: 1280, height: 844 } }, { hasTouch: 'wrong' },
      { isMobile: 'wrong' }, { javaScriptEnabled: 'wrong' }, { colorScheme: 'wrong' }, { browserName: 'firefox' } ]) {
      const report = browserReport();
      const annotation = report.suites[0].specs[0].tests[profile].annotations[0];
      annotation.description = JSON.stringify({ ...JSON.parse(annotation.description), ...change });
      assert.throws(() => checkBrowserEvidence(JSON.stringify(report)), /browser profile does not match/);
    }
    for (const annotations of [[], [control.suites[0].specs[0].tests[profile].annotations[0], control.suites[0].specs[0].tests[profile].annotations[0]]]) {
      const report = browserReport(); report.suites[0].specs[0].tests[profile].annotations = annotations;
      assert.throws(() => checkBrowserEvidence(JSON.stringify(report)), /browser profile evidence/);
    }
  }
  const duplicatePhone = browserReport();
  duplicatePhone.suites[0].specs[0].tests[2].annotations = control.suites[0].specs[0].tests[1].annotations;
  assert.throws(() => checkBrowserEvidence(JSON.stringify(duplicatePhone)), /browser profile does not match/);
  checkBrowserEvidence(JSON.stringify(control));
});

// All four suites must prove the same supported DSN forms, including the
// explicitly selected offline tagged integration test. Parent success is not
// evidence that each migration/reset path ran.
test('database isolation requires every suite and DSN child exactly once', () => {
  const cases = ['url', 'postgresql_url', 'dbname_override', 'database_override',
    'both_overrides', 'encoded_override', 'keyword_dbname', 'keyword_database',
    'keyword_both', 'keyword_quoted'];
  const suites = [
    ['internal/store', 'TestDatabaseIsolation'],
    ['internal/job', 'TestDatabaseIsolation'],
    ['cmd/ziba', 'TestStartupDatabaseIsolation'],
    ['internal/integration', 'TestDatabaseIsolation'],
  ];
  const reject = events => {
    assert.throws(() => checkGoEvidence(encode(events)), /SQL/);
    checkGoEvidence(encode(passing));
  };
  checkGoEvidence(encode(passing));
  for (const [pkg, parent] of suites) {
    const Package = `github.com/emaori/ziba/${pkg}`;
    const identities = [parent, ...cases.map(name => `${parent}/${name}`)];
    for (const Test of identities) {
      const without = passing.filter(event => event.Package !== Package || event.Test !== Test);
      assert.ok(without.some(event => event.Package === Package && !event.Test && event.Action === 'pass'));
      if (Test.includes('/')) assert.ok(without.some(event => event.Package === Package && event.Test === parent));
      reject(without);
      for (const Action of ['fail', 'skip', 'NOT RUN']) reject([...without, { Package, Test, Action }]);
      reject([...passing, { Package, Test, Action: 'pass' }]);
      const substitute = identities.find(name => name !== Test);
      const sameCount = passing.map(event => event.Package === Package && event.Test === Test
        ? { ...event, Test: substitute } : event);
      assert.equal(sameCount.length, passing.length);
      reject(sameCount);
    }
    for (const group of [cases.map(name => `${parent}/${name}`), identities]) {
      reject(passing.filter(event => event.Package !== Package || !group.includes(event.Test)));
    }
    reject(passing.filter(event => event.Package !== Package));
  }
});


test('namespace identity, ownership and ACL evidence cannot be replaced by a green parent', () => {
  const Package = 'github.com/emaori/ziba/internal/testdb';
  const parent = 'TestAdminSnapshotDetectsNamespaceChanges';
  const identities = [parent, ...['identity', 'owner', 'acl'].map(name => `${parent}/${name}`)];
  const reject = events => {
    assert.throws(() => checkGoEvidence(encode(events)), /SQL/);
    checkGoEvidence(encode(passing));
  };
  for (const Test of identities) {
    const without = passing.filter(event => event.Package !== Package || event.Test !== Test);
    assert.ok(without.some(event => event.Package === Package && !event.Test && event.Action === 'pass'));
    if (Test.includes('/')) assert.ok(without.some(event => event.Package === Package && event.Test === parent));
    reject(without);
    for (const Action of ['fail', 'skip', 'NOT RUN']) reject([...without, { Package, Test, Action }]);
    reject([...passing, { Package, Test, Action: 'pass' }]);
    const substitute = identities.find(name => name !== Test);
    const sameCount = passing.map(event => event.Package === Package && event.Test === Test
      ? { ...event, Test: substitute } : event);
    assert.equal(sameCount.length, passing.length);
    reject(sameCount);
  }
  reject(passing.filter(event => event.Package !== Package || event.Test === parent || !event.Test));
  reject(passing.filter(event => event.Package !== Package));
});

test('source reports, reading activity and setup SQL cases retain both parent and child evidence', () => {
  const groups = {
    TestSourceCollectionFailures: ['selection', 'lifecycle'],
    TestReadingActivity: ['inactive', 'mark_dates', 'calendar_boundaries', 'overlap_and_visibility'],
    TestDraftAndDigestState: ['draft_identity', 'browser_source_conversion', 'paused_and_completed', 'snapshot_progress'],
  };
  const names = ['TestInterestThresholdPersistence', 'TestFinishSetupQueuesFirstCollectionOnce'];
  for (const [parent, children] of Object.entries(groups)) {
    names.push(parent, ...children.map(child => parent + '/' + child));
  }
  const Package = packages[0];
  const reject = events => {
    assert.ok(events.some(e => e.Package === Package && !e.Test && e.Action === 'pass'));
    assert.throws(() => checkGoEvidence(encode(events)), /required SQL/);
    checkGoEvidence(encode(passing));
  };
  for (const Test of names) {
    const rest = passing.filter(e => e.Package !== Package || e.Test !== Test);
    if (Test.includes('/')) assert.ok(rest.some(e => e.Test === Test.split('/')[0] && e.Action === 'pass'));
    reject(rest);
    for (const Action of ['skip', 'fail', 'NOT RUN']) reject([...rest, {Package, Test, Action}]);
    reject([...passing, {Package, Test, Action:'pass'}]);
    reject([...rest, {Package, Test:'TestUnrelatedReading', Action:'pass'}]);
  }
  for (const parent of Object.keys(groups)) {
    reject(passing.filter(e => !e.Test?.startsWith(parent + '/')));
  }
});
