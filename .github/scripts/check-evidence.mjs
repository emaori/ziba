import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

// These tests call the database helpers, which skip when SQL is unavailable.
// Package success or a pure unit test alone cannot establish SQL coverage.
const requiredGoTests = {
  'internal/store': [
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
    'TestConfigurationMigrationPreservesExistingData',
    'TestScoreFeedbackRemovalMigration',
    'TestScoreFeedbackRemovalMigration/from_version_16',
    'TestScoreFeedbackRemovalMigration/from_version_17',
    'TestRetiredSourceTypesMigration',
    'TestNewsletterProvenanceMigrationPreservesContent',
    'TestArticleScoringMigrationPreservesArticles',
  ],
  'internal/job': [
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
    'TestHydrateRecordsWhatBecameOfEachItem', 'TestRetrievalFailureRetainsFallbackAndRecovers',
  ],
  'internal/integration': [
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
  'internal/evaluation': ['TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips'],
  'internal/testdb': [
    'TestAdminSnapshotDetectsNamespaceChanges',
    'TestAdminSnapshotDetectsNamespaceChanges/identity',
    'TestAdminSnapshotDetectsNamespaceChanges/owner',
    'TestAdminSnapshotDetectsNamespaceChanges/acl',
  ],
  'cmd/ziba': [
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
    'TestStartupMigrations/fresh_setup',
    'TestStartupMigrations/up_to_date_setup',
    'TestStartupMigrations/incomplete_command',
    'TestStartupMigrations/incomplete_run_offline',
    'TestStartupMigrations/configured_no_schedule',
    'TestStartupMigrations/configured_offline',
    'TestStartupMigrations/missing_key_fallback',
    'TestStartupMigrations/analyzer_failure',
    'TestStartupMigrations/journal_failure',
    'TestStartupMigrations/schedule_failure',
    'TestStartupMigrations/migration_failure',
    'TestMigrateCommandReporting',
  ],
};
const sqlChecks = ['SQL priority/eligibility/order/ties', 'assessment bounded retries',
  'retrieval bounded retries and recovery', 'roundup bounded retries'];

export function checkGoEvidence(text) {
  const events = text.trim().split('\n').map(line => JSON.parse(line));
  for (const [name, tests] of Object.entries(requiredGoTests)) {
    const pkg = `github.com/emaori/ziba/${name}`;
    const records = events.filter(event => event.Package === pkg);
    if (!records.some(event => !event.Test && event.Action === 'pass') ||
        records.some(event => ['skip', 'fail', 'NOT RUN'].includes(event.Action))) {
      throw new Error(`required SQL package failed, skipped or absent: ${pkg}`);
    }
    for (const test of tests) {
      if (records.filter(event => event.Test === test && event.Action === 'pass').length !== 1) {
        throw new Error(`required SQL test did not pass exactly once: ${pkg}/${test}`);
      }
    }
  }
  if (events.some(event => event.Action === 'fail')) throw new Error('Go tests failed');
}

// Full CI expectations come from the versioned input, never a filtered report.
const suite = JSON.parse(readFileSync(new URL('../../internal/evaluation/scenarios.json', import.meta.url), 'utf8'));
const caseIDs = suite.cases.map(item => item.id);
if (!caseIDs.length || caseIDs.some(id => typeof id !== 'string' || !id) || new Set(caseIDs).size !== caseIDs.length) {
  throw new Error('versioned evaluation suite has invalid or duplicate case identities');
}
const providers = ['openai', 'claude'];

export function checkEvaluationEvidence(text) {
  const report = JSON.parse(text);
  if (report.mode !== 'offline' || !Array.isArray(report.database)) {
    throw new Error('offline evaluation SQL evidence is absent');
  }
  for (const name of sqlChecks) {
    const matches = report.database.filter(check => check.name === name);
    if (matches.length !== 1 || matches[0].status !== 'PASS') {
      throw new Error(`required SQL evaluation failed, skipped or absent: ${name}`);
    }
  }
  if (report.database.some(check => check.status !== 'PASS')) {
    throw new Error('SQL evaluation contains non-passing checks');
  }
  if (!Array.isArray(report.results)) throw new Error('evaluation case results are absent');
  const expected = new Set(caseIDs.flatMap(id => providers.map(provider => JSON.stringify([id, provider]))));
  const seen = new Set();
  for (const result of report.results) {
    const key = JSON.stringify([result.case_id, result.provider]);
    if (!expected.has(key) || seen.has(key) || result.trial !== 1 || result.status !== 'PASS') {
      throw new Error(`evaluation case must pass exactly once: ${result.case_id}/${result.provider}`);
    }
    seen.add(key);
  }
  for (const key of expected) {
    if (!seen.has(key)) throw new Error(`required evaluation case is absent: ${key}`);
  }
}

// Fixed requirements, independent of Playwright project discovery/configuration.
const smokeProfiles = {
  desktop: { browserName: 'chromium', viewport: { width: 1280, height: 900 }, isMobile: false,
    hasTouch: false, colorScheme: 'light', javaScriptEnabled: true },
  phone: { browserName: 'chromium', viewport: { width: 390, height: 844 }, isMobile: true,
    hasTouch: true, colorScheme: 'dark', javaScriptEnabled: true },
  'phone-no-js': { browserName: 'chromium', viewport: { width: 390, height: 844 }, isMobile: true,
    hasTouch: true, colorScheme: 'light', javaScriptEnabled: false },
};

export function checkSmokeProfile(name, profile) {
  if (!Object.hasOwn(smokeProfiles, name) || !isDeepStrictEqual(profile, smokeProfiles[name])) {
    throw new Error(`browser profile does not match required settings: ${name}`);
  }
}
const smokeJourneys = [
  'complete the setup journey without collection',
  'read escaped content and persist read state with keyboard navigation',
  'empty digest and configuration remain usable',
  'missing article and unavailable storage show errors promptly',
  'page through article counts and keep reading controls visible after reflow',
  'keep reading focus and feedback across browsing and narrow reflow',
  'explore reading statistics and independent histories',
  'preserve edits made before scripts initialize or without scripting',
];

export function checkBrowserEvidence(text) {
  const report = JSON.parse(text);
  if (!Array.isArray(report.suites) || !Array.isArray(report.errors) || report.errors.length) {
    throw new Error('browser evidence is absent or contains runner errors');
  }
  const budget = 20_000;
  const projects = report.config?.projects;
  if (!Array.isArray(projects) || projects.length !== Object.keys(smokeProfiles).length ||
      new Set(projects.map(p => p.name)).size !== projects.length ||
      projects.some(p => !Object.hasOwn(smokeProfiles, p.name) || p.id !== p.name ||
        p.retries !== 0 || p.timeout !== budget)) {
    throw new Error('browser projects must use the required profiles, zero retries and a 20-second timeout');
  }
  const expected = new Set(Object.keys(smokeProfiles).flatMap(profile => smokeJourneys.map(journey => JSON.stringify([profile, journey]))));
  const seen = new Set();
  function visit(suite) {
    for (const spec of suite.specs || []) {
      for (const test of spec.tests || []) {
        const key = JSON.stringify([test.projectName, spec.title]);
        if (!expected.has(key) || seen.has(key) || !spec.ok || test.expectedStatus !== 'passed' ||
            test.status !== 'expected' || !Array.isArray(test.results) || test.results.length !== 1 ||
            test.results[0].status !== 'passed') {
          throw new Error(`browser journey must pass exactly once: ${test.projectName}/${spec.title}`);
        }
        const result = test.results[0];
        if (test.projectId !== test.projectName || test.timeout !== budget || result.retry !== 0 ||
            !Number.isSafeInteger(result.duration) || result.duration < 0 || result.duration > budget) {
          throw new Error(`browser journey must pass on attempt zero within 20 seconds: ${test.projectName}/${spec.title}`);
        }
        const profiles = (test.annotations || []).filter(annotation => annotation.type === 'ziba-profile');
        if (profiles.length !== 1) throw new Error(`browser profile evidence is absent or duplicated: ${test.projectName}`);
        checkSmokeProfile(test.projectName, JSON.parse(profiles[0].description));
        seen.add(key);
      }
    }
    for (const child of suite.suites || []) visit(child);
  }
  for (const suite of report.suites) visit(suite);
  for (const key of expected) {
    if (!seen.has(key)) throw new Error(`required browser journey is absent: ${key}`);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [mode, file] = process.argv.slice(2);
  const check = { go: checkGoEvidence, evaluation: checkEvaluationEvidence, browser: checkBrowserEvidence }[mode];
  if (!check || !file) throw new Error('usage: node check-evidence.mjs go|evaluation|browser FILE');
  check(readFileSync(file, 'utf8'));
  console.log(`${mode}: required evidence passed`);
}
