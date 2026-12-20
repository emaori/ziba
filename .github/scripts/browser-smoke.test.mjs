import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { browserReport } from './browser-smoke.fixture.mjs';

function fixture(t) {
  const cwd = mkdtempSync(join(tmpdir(), 'ziba-browser-wrapper-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  for (const file of ['Makefile', '.github/scripts/browser-smoke.mjs', '.github/scripts/check-evidence.mjs',
    'internal/evaluation/scenarios.json']) {
    mkdirSync(dirname(join(cwd, file)), { recursive: true });
    copyFileSync(new URL(`../../${file}`, import.meta.url), join(cwd, file));
  }
  mkdirSync(join(cwd, 'internal/web'), { recursive: true });
  mkdirSync(join(cwd, 'ui/results'), { recursive: true });
  writeFileSync(join(cwd, 'go.mod'), 'module smoke-control\n\ngo 1.26\n');
  return cwd;
}

function wrapper(cwd, body) {
  writeFileSync(join(cwd, 'internal/web/smoke_test.go'), `package web
import ("os"; "testing")
var _ = os.WriteFile
func TestBrowserSmoke(t *testing.T) { ${body} }
`);
}
function run(cwd, extra = {}) {
  return spawnSync('make', ['browser-smoke'], { cwd,
    env: { ...process.env, GOFLAGS: '', ...extra }, encoding: 'utf8' });
}

test('make browser-smoke rejects skipped/absent Go wrapper with clean or stale reports and accepts restored evidence', t => {
  const cwd = fixture(t);
  const report = JSON.stringify(browserReport());
  const passing = `if err := os.WriteFile(os.Getenv("ZIBA_SMOKE_REPORT"), []byte(\`${report}\`), 0600); err != nil { t.Fatal(err) }`;
  for (const stale of [false, true]) {
    const artifact = join(cwd, 'ui/results/report.json');
    for (const defect of ['goflags', 'skip', 'absent']) {
      if (stale) writeFileSync(artifact, report); else rmSync(artifact, { force: true });
      wrapper(cwd, defect === 'skip' ? 't.Skip("synthetic skipped wrapper")' : passing);
      if (defect === 'absent') {
        const path = join(cwd, 'internal/web/smoke_test.go');
        writeFileSync(path, readFileSync(path, 'utf8').replace('func TestBrowserSmoke(', 'func TestRenamedSmoke('));
      }
      const result = run(cwd, defect === 'goflags' ? { GOFLAGS: '-skip=TestBrowserSmoke' } : {});
      assert.notEqual(result.status, 0, `${stale}/${defect}: ${result.stdout}${result.stderr}`);
      assert.match(result.stderr, /did not produce fresh Playwright evidence/);
      if (stale) assert.equal(readFileSync(artifact, 'utf8'), report);
    }
  }
  wrapper(cwd, passing);
  const restored = run(cwd);
  assert.equal(restored.status, 0, restored.stdout + restored.stderr);
  assert.match(restored.stdout, /fresh mandatory evidence passed/);
  assert.deepEqual(JSON.parse(readFileSync(join(cwd, 'ui/results/report.json'))), browserReport());
  wrapper(cwd, 't.Fatal("synthetic wrapper failure")');
  const failed = run(cwd);
  assert.notEqual(failed.status, 0);
  assert.match(failed.stdout, /synthetic wrapper failure/);
  wrapper(cwd, passing);
  assert.equal(run(cwd).status, 0);
});
