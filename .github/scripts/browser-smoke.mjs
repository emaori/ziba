import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { checkBrowserEvidence } from './check-evidence.mjs';

// Own the report outside the selectable Go wrapper. Even skipped/absent Go tests
// must produce fresh, complete browser evidence for the make target to pass.
const temporary = mkdtempSync(join(tmpdir(), 'ziba-browser-smoke-'));
try {
  const report = join(temporary, 'report.json');
  const result = spawnSync('go', ['test', '-tags=browsersmoke', '-run', '^TestBrowserSmoke$',
    '-count=1', '-v', '-timeout', '3m', './internal/web'], {
    env: { ...process.env, ZIBA_SMOKE_REPORT: report }, stdio: 'inherit',
  });
  if (result.error) throw result.error;
  let evidence;
  try {
    evidence = readFileSync(report, 'utf8');
  } catch (error) {
    throw new Error('browser smoke did not produce fresh Playwright evidence', { cause: error });
  }
  mkdirSync('ui/results', { recursive: true });
  writeFileSync('ui/results/report.json', evidence);
  if (result.status !== 0) throw new Error(`browser smoke runner failed: ${result.signal || result.status}`);
  checkBrowserEvidence(evidence);
  console.log('browser: fresh mandatory evidence passed');
} finally {
  rmSync(temporary, { recursive: true, force: true });
}
