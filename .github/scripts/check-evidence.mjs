import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const sqlPackages = ['internal/store', 'internal/job', 'internal/evaluation']
  .map(name => `github.com/emaori/ziba/${name}`);
const sqlChecks = ['SQL priority/eligibility/order/ties', 'assessment bounded retries',
  'retrieval bounded retries and recovery', 'roundup bounded retries'];

export function checkGoEvidence(text) {
  const events = text.trim().split('\n').map(line => JSON.parse(line));
  for (const pkg of sqlPackages) {
    const records = events.filter(event => event.Package === pkg);
    if (!records.some(event => !event.Test && event.Action === 'pass') ||
        !records.some(event => event.Test && event.Action === 'pass') ||
        records.some(event => event.Action === 'skip' || event.Action === 'fail')) {
      throw new Error(`required SQL package failed, skipped or absent: ${pkg}`);
    }
  }
  const sqlTest = events.find(event => event.Package === sqlPackages[2] &&
    event.Test === 'TestDatabaseEvaluationUsesOwnedSchemaOrExplicitlySkips' && event.Action === 'pass');
  if (!sqlTest) throw new Error('required SQL evaluation test did not pass');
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
