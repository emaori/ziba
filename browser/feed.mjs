import { setTimeout as delay } from "node:timers/promises";
import { requirePublicURL } from "./public-url.mjs";
import { createSafeProxy } from "./safe-proxy.mjs";
import { bounded, cancellable, failure, limits, Slots } from "./limits.mjs";

export function isFeed(body) {
  const head = body.subarray(0, 8192).toString("utf8");
  return /<rss(?:\s|>)/i.test(head) || /<feed(?:\s|>)/i.test(head);
}

export class FeedFetcher {
  constructor(manager, { config = limits, validate = requirePublicURL, proxyFactory = createSafeProxy, log = console.log } = {}) {
    Object.assign(this, { manager, config, validate, proxyFactory, log });
    this.slots = new Slots(config);
    this.active = new Set();
  }

  cancelAll(error) { for (const controller of this.active) controller.abort(error); }

  async fetch(rawURL, clientSignal = new AbortController().signal) {
    // The HTTP layer also limits admitted clients, including slow body uploads.
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, clientSignal]);
    const timer = setTimeout(() => controller.abort(failure("total fetch deadline exceeded", 504)), this.config.fetchTimeout);
    let release;
    let context;
    let proxy;
    let browser;
    const start = Date.now();
    this.active.add(controller);
    try {
      this.manager.get();
      release = await this.slots.acquire(signal);
      signal.throwIfAborted();
      const current = this.manager.get();
      browser = current.browser;
      const workSignal = AbortSignal.any([signal, current.signal]);
      const target = await cancellable(this.validate(rawURL), workSignal);
      proxy = await this.proxyFactory({ config: this.config, onLimit: (error) => controller.abort(error) });
      const creating = browser.newContext({ locale: "en-US", proxy: { server: proxy.url }, serviceWorkers: "block", extraHTTPHeaders: { "Accept-Encoding": "identity" } });
      // A context returned after cancellation is still owned by this request.
      creating.then((created) => { context = created; }, () => {});
      context = await cancellable(creating, workSignal);
      return await cancellable(this.retrieve(context, target, controller, workSignal), workSignal);
    } finally {
      try {
        if (context) {
          try {
            await bounded(context.close(), this.config.cleanupTimeout, "context closure timed out");
          } catch (error) {
            this.log("context cleanup failed", { error: error.message });
            // Retire the entire generation before allowing another fetch.
            await this.manager.retire(browser, "context cleanup failed");
          }
        } else if (browser) {
          // Context creation may still be in flight. Closing its browser makes
          // it impossible for a late context to survive the released slot.
          await this.manager.retire(browser, "context creation failed or cancelled");
        }
      } finally {
        try {
          if (proxy) await proxy.close();
        } finally {
          release?.();
          clearTimeout(timer);
          this.active.delete(controller);
          this.log("feed fetch finished", { ms: Date.now() - start, ...proxy?.stats(), active: this.slots.active, queued: this.slots.waiters.length });
        }
      }
    }
  }

  async retrieve(context, target, controller, signal) {
    let count = 0;
    await context.route("**/*", async (route) => {
      try {
        signal.throwIfAborted();
        if (++count > this.config.requests) {
          controller.abort(failure("fetch request budget exceeded"));
          await route.abort("blockedbyclient");
          return;
        }
        const request = route.request();
        if (!["document", "script", "xhr", "fetch", "stylesheet"].includes(request.resourceType())) {
          await route.abort("blockedbyclient");
          return;
        }
        await cancellable(this.validate(request.url()), signal);
        await route.continue();
      } catch {
        await route.abort("blockedbyclient").catch(() => {});
      }
    });
    const page = await context.newPage();
    context.on("page", (other) => { if (other !== page) controller.abort(failure("unexpected popup")); });
    let latest;
    page.on("crash", () => controller.abort(failure("browser page crashed")));
    page.on("response", (response) => {
      const headers = response.headers();
      if (Number(headers["content-length"]) > this.config.feedBody) {
        controller.abort(failure("upstream response exceeds feed byte limit"));
      }
      if (headers["content-encoding"] && headers["content-encoding"] !== "identity") {
        controller.abort(failure("compressed upstream responses are not supported"));
      }
      const request = response.request();
      if (request.isNavigationRequest() && request.frame() === page.mainFrame()) latest = response;
    });
    try {
      await page.goto(target.href, { waitUntil: "domcontentloaded", timeout: 45_000 });
    } catch (error) {
      // Firefox exposes RSS MIME types as downloads, with a captured response.
      if (!String(error.message).includes("Download is starting")) throw error;
    }
    if (!latest) throw failure("browser captured no navigation response");
    let response = latest;
    let body = await response.body();
    if (response.status() !== 200 || !isFeed(body)) {
      // Managed challenges may execute scripts and navigate to the real feed.
      const until = Date.now() + 10_000;
      while (Date.now() < until) {
        await delay(100, undefined, { signal });
        if (latest !== response) {
          response = latest;
          body = await response.body();
          if (response.status() === 200 && isFeed(body)) break;
        }
      }
    }
    signal.throwIfAborted();
    if (body.length > this.config.feedBody) throw failure(`feed exceeds ${this.config.feedBody} bytes`);
    if (response.status() !== 200) throw failure(`upstream returned ${response.status()} ${response.statusText()}`);
    if (!isFeed(body)) throw failure("upstream response is not an RSS or Atom feed");
    return { body, contentType: response.headers()["content-type"] ?? "application/xml", finalURL: response.url() };
  }
}
