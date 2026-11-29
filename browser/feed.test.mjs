import assert from "node:assert/strict";
import test from "node:test";
import { FeedFetcher } from "./feed.mjs";
import { limits } from "./limits.mjs";

function harness(overrides = {}) {
  let retired = 0;
  let closed = 0;
  let proxyClosed = 0;
  const generation = new AbortController();
  const context = { close: async () => { closed++; } };
  const browser = { newContext: async () => context };
  const manager = { get: () => ({ browser, signal: generation.signal }), retire: async () => { retired++; generation.abort(new Error("retired")); } };
  const proxy = { url: "http://proxy", close: async () => { proxyClosed++; }, stats: () => ({}) };
  const fetcher = new FeedFetcher(manager, {
    config: { ...limits, fetchTimeout: 40, cleanupTimeout: 10 },
    validate: async () => new URL("https://example.com/feed"),
    proxyFactory: async () => proxy, log: () => {}, ...overrides,
  });
  fetcher.retrieve = async () => ({ body: Buffer.from("<rss/>") });
  return { fetcher, browser, context, proxy, generation, stats: () => ({ retired, closed, proxyClosed }) };
}

test("success closes context and proxy and releases the slot", async () => {
  const h = harness();
  assert.equal((await h.fetcher.fetch("url")).body.toString(), "<rss/>");
  assert.deepEqual(h.stats(), { retired: 0, closed: 1, proxyClosed: 1 });
  assert.equal(h.fetcher.slots.active, 0);
});

test("failed context creation retires its generation and releases the slot", async () => {
  const h = harness();
  h.browser.newContext = async () => { throw new Error("creation failed"); };
  await assert.rejects(h.fetcher.fetch("url"), /creation failed/);
  assert.deepEqual(h.stats(), { retired: 1, closed: 0, proxyClosed: 1 });
  assert.equal(h.fetcher.slots.active, 0);
});

test("failed and hung context cleanup retire the generation and release the slot", async () => {
  for (const close of [async () => { throw new Error("closure failed"); }, () => new Promise(() => {})]) {
    const h = harness();
    h.context.close = close;
    await h.fetcher.fetch("url");
    assert.equal(h.stats().retired, 1);
    assert.equal(h.stats().proxyClosed, 1);
    assert.equal(h.fetcher.slots.active, 0);
  }
});

test("proxy closure failure still releases the slot", async () => {
  const h = harness();
  h.proxy.close = async () => { throw new Error("proxy close failed"); };
  await assert.rejects(h.fetcher.fetch("url"), /proxy close failed/);
  assert.equal(h.fetcher.slots.active, 0);
});

test("total deadline includes hung response body and DNS resolution", async () => {
  for (const stage of ["body", "dns", "creation"]) {
    const h = harness(stage === "dns" ? { validate: () => new Promise(() => {}) } : {});
    if (stage === "body") h.fetcher.retrieve = () => new Promise(() => {});
    if (stage === "creation") h.browser.newContext = () => new Promise(() => {});
    await assert.rejects(h.fetcher.fetch("url"), /deadline/);
    assert.equal(h.fetcher.slots.active, 0);
    if (stage === "creation") assert.equal(h.stats().retired, 1);
  }
});

test("browser disconnect and client cancellation interrupt active fetches", async () => {
  for (const kind of ["disconnect", "client"]) {
    const h = harness();
    let started;
    const running = new Promise((resolve) => { started = resolve; });
    h.fetcher.retrieve = () => { started(); return new Promise(() => {}); };
    const client = new AbortController();
    const result = h.fetcher.fetch("url", client.signal);
    await running;
    (kind === "disconnect" ? h.generation : client).abort(new Error(kind));
    await assert.rejects(result, new RegExp(kind));
    assert.equal(h.fetcher.slots.active, 0);
    assert.equal(h.stats().closed, 1);
  }
});
