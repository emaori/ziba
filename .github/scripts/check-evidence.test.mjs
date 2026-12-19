import assert from 'node:assert/strict';
import test from 'node:test';
import { checkGoEvidence, checkEvaluationEvidence } from './check-evidence.mjs';

const packages = ['store', 'job', 'evaluation'].map(name => `github.com/emaori/ziba/internal/${name}`);
const passing = packages.flatMap(Package => [
  { Package, Test: Package.endsWith('/evaluation') ? 'TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips' : 'TestSQL', Action: 'pass' },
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
  assert.throws(() => checkGoEvidence(encode(passing.slice(2))));
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => event.Test))));
  assert.throws(() => checkGoEvidence(encode(passing.filter(event => !event.Test))));
  assert.throws(() => checkGoEvidence(''));
  assert.throws(() => checkGoEvidence('{bad json'));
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
