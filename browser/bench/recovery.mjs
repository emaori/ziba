import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const post = (path) => fetch("http://127.0.0.1:3000/fetch", {
  method: "POST", body: JSON.stringify({ url: `http://11.79.0.2:8080${path}` }),
  signal: AbortSignal.timeout(65_000),
}).then(async (response) => ({ status: response.status, bytes: (await response.arrayBuffer()).byteLength }));

assert.equal((await fetch("http://127.0.0.1:3000/health")).status, 200);
const interrupted = post("/slow");
await sleep(200);
const firefox = readdirSync("/proc").filter((entry) => /^\d+$/.test(entry)).find((entry) => {
  try { return readFileSync(`/proc/${entry}/cmdline`, "utf8").includes("firefox\0-no-remote"); }
  catch { return false; }
});
assert.ok(firefox, "Firefox parent is running");
process.kill(Number(firefox), "SIGKILL");
const concurrent = Promise.all(Array.from({ length: 6 }, () => post("/feed")));
const health = [];
for (let i = 0; i < 400; i++) {
  health.push((await fetch("http://127.0.0.1:3000/health")).status);
  if (health.includes(503) && health.at(-1) === 200) break;
  await sleep(25);
}
assert.ok(health.includes(503), "health is unavailable during recovery");
assert.equal(health.at(-1), 200);
assert.notEqual((await interrupted).status, 200);
assert.equal((await post("/feed")).status, 200);
console.log(JSON.stringify({ killedFirefox: firefox, health, concurrent: await concurrent, subsequentFetch: "ok" }));
