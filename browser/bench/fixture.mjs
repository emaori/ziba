// Synthetic origins for the container resource/recovery probe. No external data.
import http from "node:http";
import { gzipSync } from "node:zlib";

http.createServer((request, response) => {
  const url = new URL(request.url, "http://fixture");
  if (url.pathname === "/slow") {
    response.writeHead(200, { "content-type": "application/xml" });
    response.write("<rss>");
    const timer = setInterval(() => response.write(" "), 1000);
    response.on("close", () => clearInterval(timer));
    return;
  }
  if (url.pathname === "/challenge") {
    response.setHeader("content-type", "text/html");
    response.end('<script>setTimeout(() => location.href="/feed", 500)</script>');
    return;
  }
  if (url.pathname === "/assets") {
    response.setHeader("content-type", "text/html");
    response.end(Array.from({ length: 24 }, (_, i) => `<img src="/image?${i}">`).join(""));
    return;
  }
  if (url.pathname === "/image") {
    response.setHeader("content-type", "image/svg+xml");
    response.end('<svg xmlns="http://www.w3.org/2000/svg" width="4096" height="4096"><rect width="4096" height="4096" fill="red"/></svg>');
    return;
  }
  // Many small XML nodes exercise Firefox's document parser, unlike a single
  // large text node. No Content-Length, as with chunked publisher responses.
  const size = Number(url.searchParams.get("mib") ?? 1) * 1024 * 1024;
  const item = "<item><title>Example</title><description>Content</description></item>";
  const body = Buffer.from(`<rss version="2.0"><channel><title>Fixture</title>${item.repeat(Math.ceil(size / item.length))}</channel></rss>`);
  response.setHeader("content-type", "application/xml");
  if (url.pathname === "/gzip") {
    response.setHeader("content-encoding", "gzip");
    response.write(gzipSync(body));
  } else {
    response.write(body);
  }
  response.end();
}).listen(8080, "0.0.0.0");
