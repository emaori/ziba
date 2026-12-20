import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

// These tests call the database helpers, which skip when SQL is unavailable.
// Package success or a pure unit test alone cannot establish SQL coverage.
const requiredGoTests = {
  store: [
    'TestEligibilityUsesRelevanceAndOrderingUsesReadingValue',
    'TestConfigurationMigrationPreservesExistingData',
    'TestScoreFeedbackRemovalMigration',
    'TestRetiredSourceTypesMigration',
    'TestNewsletterProvenanceMigrationPreservesContent',
    'TestArticleScoringMigrationPreservesArticles',
  ],
  job: ['TestHydrateRecordsWhatBecameOfEachItem', 'TestRetrievalFailureRetainsFallbackAndRecovers'],
  evaluation: ['TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips'],
};
const sqlChecks = ['SQL priority/eligibility/order/ties', 'assessment bounded retries',
  'retrieval bounded retries and recovery', 'roundup bounded retries'];

export function checkGoEvidence(text) {
  const events = text.trim().split('\n').map(line => JSON.parse(line));
  for (const [name, tests] of Object.entries(requiredGoTests)) {
    const pkg = `github.com/emaori/ziba/internal/${name}`;
    const records = events.filter(event => event.Package === pkg);
    if (!records.some(event => !event.Test && event.Action === 'pass') ||
        records.some(event => event.Action === 'skip' || event.Action === 'fail')) {
      throw new Error(`required SQL package failed, skipped or absent: ${pkg}`);
    }
    for (const test of tests) {
      if (!records.some(event => event.Test === test && event.Action === 'pass')) {
        throw new Error(`required SQL test did not pass: ${pkg}/${test}`);
      }
    }
  }
  if (events.some(event => event.Action === 'fail')) throw new Error('Go tests failed');
}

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
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [mode, file] = process.argv.slice(2);
  const check = { go: checkGoEvidence, evaluation: checkEvaluationEvidence }[mode];
  if (!check || !file) throw new Error('usage: node check-evidence.mjs go|evaluation FILE');
  check(readFileSync(file, 'utf8'));
  console.log(`${mode}: required SQL evidence passed`);
}
