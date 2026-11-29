import assert from "node:assert/strict";
import test from "node:test";
import { Slots } from "./limits.mjs";

const signal = () => new AbortController().signal;
test("bounds queue length, times out waiters, and preserves slots", async () => {
  const slots = new Slots({ concurrency: 1, queue: 1, queueWait: 10 });
  const release = await slots.acquire(signal());
  const waiting = slots.acquire(signal());
  await assert.rejects(slots.acquire(signal()), /queue is full/);
  await assert.rejects(waiting, /wait expired/);
  assert.equal(slots.waiters.length, 0);
  release(); release();
  assert.equal(slots.active, 0);
  (await slots.acquire(signal()))();
});

test("client cancellation removes a queued waiter without taking a slot", async () => {
  const slots = new Slots({ concurrency: 1, queue: 2, queueWait: 1000 });
  const release = await slots.acquire(signal());
  const controller = new AbortController();
  const waiting = slots.acquire(controller.signal);
  controller.abort(new Error("gone"));
  await assert.rejects(waiting, /gone/);
  release();
  assert.equal(slots.active, 0);
  assert.equal(slots.waiters.length, 0);
});
