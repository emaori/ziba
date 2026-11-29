import assert from "node:assert/strict";
import net from "node:net";
import test from "node:test";

import { createSafeProxy } from "./safe-proxy.mjs";

test("refuses a CONNECT tunnel to a private address", async (t) => {
  const proxy = await createSafeProxy();
  t.after(() => proxy.close());
  const endpoint = new URL(proxy.url);

  const response = await new Promise((resolve, reject) => {
    const socket = net.connect(Number(endpoint.port), endpoint.hostname);
    const chunks = [];
    socket.once("connect", () => {
      socket.write("CONNECT 127.0.0.1:80 HTTP/1.1\r\nHost: 127.0.0.1:80\r\n\r\n");
    });
    socket.on("data", (chunk) => chunks.push(chunk));
    socket.once("end", () => resolve(Buffer.concat(chunks).toString("utf8")));
    socket.once("error", reject);
  });

  assert.match(response, /^HTTP\/1\.1 403 Forbidden/);
  assert.match(response, /non-public address/);
});

// The test connector maps a validated public name to a local fixture. The
// production connector always dials the validated IP unchanged.
const lookup = async () => [{ address: "93.184.216.34", family: 4 }];
const dialLocal = (port) => () => net.connect({ host: "127.0.0.1", port });
async function tunnel(proxy, target = "example.com:443") {
  const endpoint = new URL(proxy.url);
  const socket = net.connect(Number(endpoint.port), endpoint.hostname);
  await new Promise((resolve, reject) => {
    socket.once("connect", () => socket.write(`CONNECT ${target} HTTP/1.1\r\nHost: ${target}\r\n\r\n`));
    socket.once("data", (chunk) => { assert.match(chunk.toString(), /200 Connection Established/); resolve(); });
    socket.once("error", reject);
  });
  return socket;
}

test("closing proxy destroys both ends of live CONNECT tunnels", async (t) => {
  let peer;
  const origin = net.createServer((socket) => { peer = socket; socket.on("error", () => {}); });
  await new Promise((resolve) => origin.listen(0, "127.0.0.1", resolve));
  t.after(() => origin.close());
  const proxy = await createSafeProxy({ lookup, dial: dialLocal(origin.address().port) });
  const socket = await tunnel(proxy);
  const closed = new Promise((resolve) => socket.once("close", resolve));
  await proxy.close();
  await closed;
  assert.equal(proxy.stats().sockets, 0);
  // Remote end observes FIN after the client is retired.
  await new Promise((resolve) => peer.destroyed ? resolve() : peer.once("close", resolve));
});

test("wire budget cuts off an unbounded tunnel and releases sockets", async (t) => {
  const origin = net.createServer((socket) => {
    socket.on("error", () => {});
    socket.on("data", () => socket.write(Buffer.alloc(4096)));
  });
  await new Promise((resolve) => origin.listen(0, "127.0.0.1", resolve));
  t.after(() => origin.close());
  let exceeded;
  const proxy = await createSafeProxy({
    lookup, dial: dialLocal(origin.address().port),
    config: { sockets: 2, wireBytes: 1024, fetchTimeout: 1000 },
    onLimit: (error) => { exceeded = error; },
  });
  t.after(() => proxy.close());
  const socket = await tunnel(proxy);
  const closed = new Promise((resolve) => socket.once("close", resolve));
  socket.write("send");
  await closed;
  assert.match(exceeded.message, /transfer budget/);
});

test("HTTP streaming enforces byte caps without Content-Length and rejects compression", { timeout: 2000 }, async (t) => {
  const http = await import("node:http");
  for (const compressed of [false, true]) {
    const origin = http.createServer((_request, response) => {
      response.writeHead(200, compressed ? { "content-encoding": "gzip" } : {});
      response.write(Buffer.alloc(8192));
      response.end();
    });
    await new Promise((resolve) => origin.listen(0, "127.0.0.1", resolve));
    t.after(() => origin.close());
    let exceeded;
    const proxy = await createSafeProxy({
      lookup,
      config: { sockets: 2, wireBytes: 1024, fetchTimeout: 1000 },
      httpRequest: (options, callback) => http.request({
        ...options, port: origin.address().port,
        lookup: (_host, options, done) => options.all
          ? done(null, [{ address: "127.0.0.1", family: 4 }])
          : done(null, "127.0.0.1", 4),
      }, callback),
      onLimit: (error) => { exceeded = error; },
    });
    t.after(() => proxy.close());
    await new Promise((resolve) => {
      const endpoint = new URL(proxy.url);
      const request = http.get({ host: endpoint.hostname, port: endpoint.port, path: "http://example.com/feed" }, (response) => {
        response.resume();
        response.once("end", resolve);
        response.once("error", resolve);
      });
      request.once("error", resolve);
    });
    assert.match(exceeded.message, compressed ? /compressed/ : /transfer budget/);
    await proxy.close();
    assert.equal(proxy.stats().sockets, 0);
  }
});
