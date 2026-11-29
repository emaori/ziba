import http from "node:http";
import { readFileSync } from "node:fs";
import { firefox } from "playwright";
import { BrowserManager } from "./browser-manager.mjs";
import { FeedFetcher } from "./feed.mjs";
import { cancellable, failure, limits } from "./limits.mjs";

const log = (event, fields = {}) => console.log(JSON.stringify({ event, ...fields }));
const manager = new BrowserManager({ launch: (options) => firefox.launch(options), log });
const fetcher = new FeedFetcher(manager, { log });
let clients = 0;
let stopping = false;

function json(response, status, value) {
  if (response.destroyed) return;
  const body = Buffer.from(JSON.stringify(value));
  response.writeHead(status, { "Content-Type": "application/json; charset=utf-8", "Content-Length": body.length });
  response.end(body);
}

async function readJSON(request, signal) {
  const reading = (async () => {
    const chunks = [];
    let size = 0;
    for await (const chunk of request) {
      size += chunk.length;
      if (size > limits.requestBody) throw failure("request body is too large", 413);
      chunks.push(chunk);
    }
    try { return JSON.parse(Buffer.concat(chunks).toString("utf8")); }
    catch { throw failure("invalid JSON request", 400); }
  })();
  return cancellable(reading, signal);
}

async function handle(request, response) {
  if (request.method === "GET" && request.url === "/health") {
    const ready = manager.ready() && !stopping;
    json(response, ready ? 200 : 503, { status: ready ? "ok" : "unavailable" });
    return;
  }
  if (request.method !== "POST" || request.url !== "/fetch") {
    json(response, 404, { error: "not found" });
    return;
  }
  if (stopping || !manager.ready() || clients >= limits.concurrency + limits.queue) {
    response.setHeader("Connection", "close");
    json(response, 503, { error: "browser unavailable or fetch queue is full" });
    return;
  }
  clients++;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(failure("total request deadline exceeded", 504)), limits.fetchTimeout);
  const disconnected = () => { if (!response.writableFinished) controller.abort(failure("client disconnected")); };
  response.once("close", disconnected);
  try {
    const input = await readJSON(request, controller.signal);
    if (typeof input?.url !== "string" || !input.url.trim()) throw failure("url is required", 400);
    const result = await fetcher.fetch(input.url, controller.signal);
    if (response.destroyed) return;
    response.writeHead(200, { "Content-Type": result.contentType, "Content-Length": result.body.length, "X-Ziba-Final-URL": result.finalURL });
    response.end(result.body);
  } catch (error) {
    log("feed fetch failed", { error: error.message, status: error.status ?? 502 });
    response.setHeader("Connection", "close");
    json(response, error.status ?? 502, { error: error.message });
  } finally {
    clearTimeout(timer);
    response.removeListener("close", disconnected);
    clients--;
    if (!request.complete) request.destroy();
  }
}

const server = http.createServer((request, response) => {
  handle(request, response).catch((error) => {
    log("request failed", { error: error.message });
    if (!response.headersSent) json(response, 500, { error: "internal error" });
    else response.destroy();
  });
});
server.headersTimeout = 5000;
server.requestTimeout = limits.fetchTimeout;
server.keepAliveTimeout = 5000;
server.maxConnections = 32;

// Account for Firefox subprocesses and tmpfs, not just Node's heap. The main
// prevention is the XML viewer fix and workload budgets; this is an emergency
// cancellation guard for unusually expensive publisher scripts/documents.
let memoryLimit;
try {
  const value = readFileSync("/sys/fs/cgroup/memory.max", "utf8").trim();
  if (value !== "max") memoryLimit = Number(value);
} catch {}
let peak = 0;
let sample = 0;
const monitor = setInterval(() => {
  if (!memoryLimit) return;
  try {
    const current = Number(readFileSync("/sys/fs/cgroup/memory.current", "utf8"));
    peak = Math.max(peak, current);
    if (current > memoryLimit - 256 * 1024 * 1024) {
      log("container memory pressure", { current, limit: memoryLimit, peak });
      fetcher.cancelAll(failure("container memory budget exceeded", 503));
    }
    if (++sample % 60 === 0) log("container resources", { current, limit: memoryLimit, peak, active: fetcher.slots.active, queued: fetcher.slots.waiters.length });
  } catch (error) { log("memory sampling failed", { error: error.message }); }
}, 250);
monitor.unref();

server.listen(3000, "0.0.0.0", () => log("ziba browser listening", { port: 3000, limits, memoryLimit }));
void manager.recover();

async function shutdown() {
  if (stopping) return;
  stopping = true;
  clearInterval(monitor);
  server.close();
  const forced = setTimeout(() => process.exit(1), 15_000);
  try {
    fetcher.cancelAll(failure("service is stopping", 503));
    await manager.stop();
    server.closeAllConnections();
    clearTimeout(forced);
  } catch (error) { log("shutdown failed", { error: error.message }); process.exit(1); }
}
process.on("SIGTERM", shutdown);
process.on("SIGINT", shutdown);
