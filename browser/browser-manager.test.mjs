import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import test from "node:test";
import { BrowserManager } from "./browser-manager.mjs";

function browser() {
  const result = new EventEmitter();
  result.connected = true;
  result.isConnected = () => result.connected;
  result.newContext = async () => ({ newPage: async () => ({}), close: async () => {} });
  result.close = async () => { result.connected = false; result.emit("disconnected"); };
  return result;
}
const options = { log: () => {}, backoff: [0, 0, 0], cleanupTimeout: 50 };
const tick = () => new Promise((resolve) => setImmediate(resolve));

test("disconnect makes health unavailable and serializes concurrent recovery", async () => {
  let launches = 0;
  let finish;
  const first = browser();
  const second = browser();
  const manager = new BrowserManager({ ...options, launch: async () => {
    if (++launches === 1) return first;
    await new Promise((resolve) => { finish = resolve; });
    return second;
  } });
  await manager.recover();
  const generation = manager.get().signal;
  first.connected = false;
  first.emit("disconnected");
  await tick();
  assert.equal(manager.ready(), false);
  assert.equal(generation.aborted, true);
  assert.throws(() => manager.get(), /recovering/);
  const recoveries = Array.from({ length: 20 }, () => manager.recover());
  assert.equal(launches, 2);
  finish();
  await Promise.all(recoveries);
  assert.equal(manager.get().browser, second);
  // An old request's failed cleanup must not recycle the replacement.
  await manager.retire(first, "stale cleanup");
  assert.equal(launches, 2);
  await manager.stop();
});

test("readiness requires a usable page and closes failed candidates", async () => {
  const failed = browser();
  failed.newContext = async () => { throw new Error("cannot create context"); };
  let launches = 0;
  const manager = new BrowserManager({ ...options, launch: async () => ++launches === 1 ? failed : browser() });
  await manager.recover();
  assert.equal(launches, 2);
  assert.equal(failed.connected, false);
  assert.equal(manager.ready(), true);
  await manager.stop();
});

test("exhausted launch retries call fatal once and leave health unavailable", async () => {
  let launches = 0;
  const fatal = [];
  const manager = new BrowserManager({ ...options, launch: async () => { launches++; throw new Error("launch failed"); }, fatal: (error) => fatal.push(error) });
  await manager.recover();
  await manager.recover();
  assert.equal(launches, 3);
  assert.equal(fatal.length, 1);
  assert.equal(manager.ready(), false);
});

test("failed or hung browser retirement cannot overlap replacement browsers", async () => {
  let launches = 0;
  let fatal = 0;
  const first = browser();
  const manager = new BrowserManager({ ...options, launch: async () => { launches++; return first; }, fatal: () => fatal++ });
  await manager.recover();
  first.close = () => new Promise(() => {});
  await manager.retire(first, "cleanup failure");
  assert.equal(launches, 1);
  assert.equal(fatal, 1);
  assert.equal(manager.ready(), false);
});

test("repeated immediate crashes exhaust the policy across successful launches", async () => {
  let fatal = 0;
  const manager = new BrowserManager({ ...options, launch: async () => browser(), fatal: () => fatal++ });
  await manager.recover();
  for (let i = 0; i < 3; i++) {
    const current = manager.get().browser;
    current.connected = false;
    current.emit("disconnected");
    await manager.recovery;
  }
  assert.equal(fatal, 1);
  assert.equal(manager.ready(), false);
});

test("shutdown during launch retires the late browser without recovery", async () => {
  let finish;
  const candidate = browser();
  const manager = new BrowserManager({ ...options, launch: () => new Promise((resolve) => { finish = resolve; }) });
  const recovering = manager.recover();
  await tick();
  const stopping = manager.stop();
  finish(candidate);
  await Promise.all([recovering, stopping]);
  assert.equal(candidate.connected, false);
  assert.equal(manager.ready(), false);
});

test("request retirement does not wait for replacement launch retries", async () => {
  const first = browser();
  let launches = 0;
  let finish;
  const manager = new BrowserManager({ ...options, launch: async () => {
    if (++launches === 1) return first;
    return new Promise((resolve) => { finish = resolve; });
  } });
  await manager.recover();
  await manager.retire(first, "request cleanup");
  assert.equal(first.connected, false);
  assert.equal(manager.ready(), false);
  finish(browser());
  await manager.recovery;
  await manager.stop();
});
