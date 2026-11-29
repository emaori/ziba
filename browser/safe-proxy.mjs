import http from "node:http";
import net from "node:net";

import { requirePublicURL, resolvePublicHost } from "./public-url.mjs";
import { failure, limits } from "./limits.mjs";

function writeProxyError(socket, message) {
  if (!socket.destroyed) socket.end(
    `HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: ${Buffer.byteLength(message)}\r\n\r\n${message}`,
  );
}

// One proxy per fetch: its byte/socket budgets include every page and tunnel
// in the context. Closing it also closes upgraded CONNECT sockets.
export async function createSafeProxy({ config = limits, onLimit = () => {}, lookup, dial = net.connect, httpRequest = http.request } = {}) {
  const sockets = new Set();
  let bytes = 0;
  let closed = false;
  let exhausted = false;
  const destroyAll = () => { for (const socket of sockets) socket.destroy(); };
  const exceed = (message) => {
    if (exhausted || closed) return;
    exhausted = true;
    onLimit(failure(message));
    destroyAll();
  };
  const track = (socket) => {
    if (closed || exhausted) { socket.destroy(); return; }
    sockets.add(socket);
    socket.once("close", () => sockets.delete(socket));
    socket.on("error", () => {});
    socket.setTimeout(10_000, () => socket.destroy());
    if (sockets.size > config.sockets * 2) exceed("proxy socket budget exceeded");
  };
  const count = (chunk) => {
    bytes += chunk.length;
    if (bytes > config.wireBytes) exceed("fetch transfer budget exceeded");
  };
  const connect = async (hostname, port) => {
    const addresses = await resolvePublicHost(hostname, lookup);
    let lastError;
    for (const entry of addresses) {
      if (closed || exhausted) throw failure("proxy is closed");
      try {
        return await new Promise((resolve, reject) => {
          const socket = dial({ host: entry.address, family: entry.family, port });
          track(socket);
          socket.setTimeout(10_000, () => socket.destroy(failure("proxy connection timed out")));
          socket.once("connect", () => resolve(socket));
          socket.once("error", reject);
          socket.once("close", () => reject(failure("proxy connection closed")));
        });
      } catch (error) { lastError = error; }
    }
    throw lastError ?? failure("host has no reachable addresses");
  };

  const server = http.createServer((request, response) => {
    void (async () => {
      const target = await requirePublicURL(request.url, lookup);
      if (target.protocol !== "http:") throw failure("HTTPS proxy requests must use CONNECT");
      const addresses = await resolvePublicHost(target.hostname, lookup);
      if (closed || exhausted || response.destroyed) return;
      const pinned = addresses[0];
      const upstream = httpRequest({
        hostname: target.hostname, port: target.port || 80,
        path: `${target.pathname}${target.search}`, method: request.method,
        headers: { ...request.headers, host: target.host, "accept-encoding": "identity" },
        agent: false,
        lookup: (_hostname, options, callback) => options.all
          ? callback(null, [pinned])
          : callback(null, pinned.address, pinned.family),
      }, (incoming) => {
        incoming.on("error", () => response.destroy());
        // Refuse compression before forwarding bytes to Firefox's decoder.
        const encoding = incoming.headers["content-encoding"];
        if (encoding && encoding !== "identity") {
          exceed("compressed upstream responses are not supported");
          incoming.destroy();
          return;
        }
        response.writeHead(incoming.statusCode ?? 502, incoming.headers);
        incoming.on("data", count);
        incoming.pipe(response);
      });
      upstream.on("socket", track);
      upstream.once("error", () => response.destroy());
      response.once("close", () => upstream.destroy());
      request.on("data", count);
      request.pipe(upstream);
    })().catch((error) => {
      if (!response.headersSent) response.writeHead(403, { "Content-Type": "text/plain" });
      response.end(error.message);
    });
  });
  server.on("connection", track);
  server.on("connect", (request, client, head) => {
    void (async () => {
      const target = await requirePublicURL(`https://${request.url}/`, lookup);
      const upstream = await connect(target.hostname, Number(target.port || 443));
      if (closed || exhausted || client.destroyed) { upstream.destroy(); return; }
      client.write("HTTP/1.1 200 Connection Established\r\n\r\n");
      count(head);
      if (head.length) upstream.write(head);
      upstream.on("data", count);
      client.on("data", count);
      upstream.pipe(client);
      client.pipe(upstream);
      // FIN, reset and client cancellation must all retire the peer.
      upstream.once("close", () => client.destroy());
      client.once("close", () => upstream.destroy());
      upstream.once("error", () => client.destroy());
      client.once("error", () => upstream.destroy());
    })().catch((error) => writeProxyError(client, error.message));
  });
  server.maxConnections = config.sockets;
  server.headersTimeout = 5000;
  server.requestTimeout = config.fetchTimeout;
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    stats: () => ({ bytes, sockets: sockets.size }),
    close: () => {
      closed = true;
      const closing = [...sockets].map((socket) => new Promise((resolve) => socket.once("close", resolve)));
      destroyAll();
      return Promise.all([...closing, new Promise((resolve) => server.close(resolve))]).then(() => {});
    },
  };
}
