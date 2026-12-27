import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import test from 'node:test';

test('live integration and disposable isolation tests have separate build selections', () => {
  const list = tags => execFileSync('go', ['test', `-tags=${tags}`, '-list', '^Test', './internal/integration'],
    { encoding: 'utf8' }).split('\n').filter(line => line.startsWith('Test'));
  const live = list('integration');
  assert.ok(live.includes('TestEverySourceIsRead'));
  assert.ok(!live.includes('TestDatabaseIsolation'), 'live suite contains the destructive isolation matrix');
  assert.deepEqual(list('integration,testdbisolation'), ['TestDatabaseIsolation'],
    'offline isolation selection includes live source/provider tests');
});
