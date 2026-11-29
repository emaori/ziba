import { readFileSync } from "node:fs";
import assert from "node:assert/strict";

const origin = process.env.FIXTURE_URL ?? "http://11.79.0.2:8080";
const read = (name) => readFileSync(`/sys/fs/cgroup/${name}`, "utf8").trim();
const memory = () => Number(read("memory.current"));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const strict = process.env.STRICT !== "0";
const kills = () => Number(read("memory.events").match(/^oom_kill (\d+)$/m)[1]);
const initialKills = kills();
let peak = 0;
const sampler = setInterval(() => { peak = Math.max(peak, memory()); }, 50);
async function fetchPath(path) {
  const start = Date.now();
  try {
    const response = await fetch("http://127.0.0.1:3000/fetch", {
      method: "POST", body: JSON.stringify({ url: origin + path }),
      signal: AbortSignal.timeout(75_000),
    });
    const body = await response.arrayBuffer();
    return { status: response.status, bytes: body.byteLength, ms: Date.now() - start };
  } catch (error) {
    return { error: error.message, ms: Date.now() - start };
  }
}
console.log(JSON.stringify({ phase: "baseline", current: memory(), events: read("memory.events") }));
for (let attempt = 0; attempt < 100; attempt++) {
  if ((await fetch("http://127.0.0.1:3000/health")).ok) break;
  await sleep(100);
}
for (const [path, count, rounds = 1] of JSON.parse(process.env.WORKLOAD ?? '[["/feed",4],["/feed?mib=7",2]]')) {
  peak = memory();
  const results = [];
  for (let round = 0; round < rounds; round++) {
    results.push(...await Promise.all(Array.from({ length: count }, () => fetchPath(path))));
  }
  const busyPeak = peak;
  await sleep(5000);
  console.log(JSON.stringify({ path, count, rounds, results, peak: Math.max(peak, busyPeak), idle: memory(), cgroupPeak: read("memory.peak"), events: read("memory.events") }));
  if (strict) {
    assert.equal(kills(), initialKills, "no new OOM kills");
    for (const result of results) {
      assert.ok(result.status, JSON.stringify(result));
      assert.ok(result.ms < 62_000, "bounded work and cleanup");
      const success = path.startsWith("/feed") && !path.includes("mib=10") || path === "/challenge";
      if (success && count <= 5) assert.equal(result.status, 200);
      else assert.notEqual(result.status, 200);
    }
  }
}
await sleep(30_000);
console.log(JSON.stringify({ phase: "settled", current: memory(), cgroupPeak: read("memory.peak"), events: read("memory.events") }));
clearInterval(sampler);
