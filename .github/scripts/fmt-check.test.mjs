import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';

const formatted = 'package fixture\n\nfunc example() {}\n';
const unformatted = 'package fixture\nfunc example( ){ }\n';

function fixture(t, initialize = true) {
  const cwd = mkdtempSync(join(tmpdir(), 'ziba-fmt-check-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  mkdirSync(join(cwd, '.github/scripts'), { recursive: true });
  for (const file of ['Makefile', '.github/scripts/fmt-check.sh']) {
    copyFileSync(new URL(`../../${file}`, import.meta.url), join(cwd, file));
  }
  if (initialize) {
    execFileSync('git', ['init', '-q', cwd]);
    writeFileSync(join(cwd, 'tracked.go'), formatted);
    execFileSync('git', ['add', 'tracked.go'], { cwd });
  }
  return cwd;
}

function check(cwd, env = process.env) {
  return spawnSync('make', ['fmt-check'], { cwd, env, encoding: 'utf8' });
}

test('fmt-check accepts formatted tracked/new files and excludes ignored files', t => {
  const cwd = fixture(t);
  writeFileSync(join(cwd, 'new.go'), formatted);
  writeFileSync(join(cwd, '.gitignore'), 'ignored.go\n');
  writeFileSync(join(cwd, 'ignored.go'), unformatted);
  assert.equal(check(cwd).status, 0);
});

test('fmt-check rejects tracked and untracked formatting without changing files, safely handling names', t => {
  for (const name of ['tracked.go', 'new.go', 'nested dir/spaces and\nnewline*.go', '-flag.go']) {
    const cwd = fixture(t);
    const file = join(cwd, name);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, unformatted);
    const result = check(cwd);
    assert.notEqual(result.status, 0, `${name}: ${result.stdout}${result.stderr}`);
    assert.ok(result.stdout.includes(name));
    assert.equal(readFileSync(file, 'utf8'), unformatted);
    writeFileSync(file, formatted);
    assert.equal(check(cwd).status, 0, name);
  }
});

test('fmt-check rejects Git discovery errors and invalid Go syntax', t => {
  const outside = fixture(t, false);
  assert.notEqual(check(outside).status, 0);
  const cwd = fixture(t);
  const stub = join(cwd, 'stub');
  mkdirSync(stub);
  writeFileSync(join(stub, 'git'), '#!/bin/sh\necho "isolated discovery failure" >&2\nexit 42\n', { mode: 0o755 });
  const failed = check(cwd, { ...process.env, PATH: `${stub}:${process.env.PATH}` });
  assert.notEqual(failed.status, 0);
  assert.match(failed.stderr, /isolated discovery failure/);
  writeFileSync(join(cwd, 'new.go'), 'package { invalid');
  assert.notEqual(check(cwd).status, 0);
});
