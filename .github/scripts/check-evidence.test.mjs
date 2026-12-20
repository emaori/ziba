import assert from 'node:assert/strict';
import test from 'node:test';
import { checkGoEvidence, checkEvaluationEvidence } from './check-evidence.mjs';

const packages = ['store', 'job', 'evaluation'].map(name => `github.com/emaori/ziba/internal/${name}`);
const required = [
  ['TestEligibilityUsesRelevanceAndOrderingUsesReadingValue',
    'TestConfigurationMigrationPreservesExistingData', 'TestScoreFeedbackRemovalMigration',
    'TestRetiredSourceTypesMigration', 'TestNewsletterProvenanceMigrationPreservesContent',
    'TestArticleScoringMigrationPreservesArticles'],
  ['TestHydrateRecordsWhatBecameOfEachItem', 'TestRetrievalFailureRetainsFallbackAndRecovers'],
  ['TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips'],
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
    for (const Action of ['skip', 'fail']) {
      assert.throws(() => checkGoEvidence(encode([...without, { ...record, Action }])), /SQL package/);
    }
  }
  // Keep the store's real pure unit test and successful package completion.
  const unitOnly = passing.filter(event => event.Package !== packages[0] || !event.Test);
  unitOnly.push({ Package: packages[0], Test: 'TestStringSliceStoresOmittedValuesAsEmptyArray', Action: 'pass' });
  assert.throws(() => checkGoEvidence(encode(unitOnly)), /required SQL test did not pass/);
  const noMigrations = passing.filter(event => !event.Test?.includes('Migration'));
  assert.throws(() => checkGoEvidence(encode(noMigrations)), /required SQL test did not pass/);
});

test('SQL guard rejects missing, skipped or failing evaluation checks even if the CLI exits successfully', () => {
  const database = ['SQL priority/eligibility/order/ties', 'assessment bounded retries',
    'retrieval bounded retries and recovery', 'roundup bounded retries'].map(name => ({ name, status: 'PASS' }));
  const report = { mode: 'offline', database };
  checkEvaluationEvidence(JSON.stringify(report));
  for (const status of ['SKIP', 'FAIL', 'REVIEW', 'NOT RUN']) {
    assert.throws(() => checkEvaluationEvidence(JSON.stringify({ ...report, database: [{ ...database[0], status }, ...database.slice(1)] })));
  }
  for (const invalid of [{}, { ...report, mode: 'live' }, { ...report, database: database.slice(1) },
    { ...report, database: [...database, database[0]] }]) {
    assert.throws(() => checkEvaluationEvidence(JSON.stringify(invalid)));
  }
});
