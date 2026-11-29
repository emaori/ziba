import { setTimeout as delay } from "node:timers/promises";
import { bounded, failure, limits } from "./limits.mjs";

export const launchOptions = {
  headless: true,
  timeout: 10_000,
  firefoxUserPrefs: {
    // The XML viewer builds an expensive second DOM. We only need the bytes.
    "layout.xml.prettyprint": false,
    "network.http.accept-encoding": "",
    "network.http.accept-encoding.secure": "",
    "dom.serviceWorkers.enabled": false,
    "media.peerconnection.enabled": false,
  },
};

export class BrowserManager {
  constructor({ launch, log = console.log, fatal = () => process.exit(1), backoff = [0, 500, 2000], cleanupTimeout = limits.cleanupTimeout }) {
    Object.assign(this, { launch, log, fatal, backoff, cleanupTimeout });
    this.browser = null;
    this.recovery = null;
    this.stopped = false;
    this.crashes = [];
    this.generation = new AbortController();
  }

  ready() { return !this.stopped && Boolean(this.browser?.isConnected()); }

  get() {
    if (!this.ready()) throw failure("browser is recovering", 503);
    return { browser: this.browser, signal: this.generation.signal };
  }

  recover(reason = "startup") {
    if (this.stopped) return Promise.resolve();
    if (this.recovery) return this.recovery;
    this.recovery = this.replace(reason).finally(() => {
      this.recovery = null;
      if (!this.stopped && !this.ready()) void this.recover("disconnected during recovery");
    });
    return this.recovery;
  }

  retire(browser, reason) {
    if (this.browser && this.browser !== browser) return Promise.resolve();
    void this.recover(reason);
    // Request cleanup only waits for the old process, not replacement launch
    // retries. Readiness gates requests while those retries run independently.
    return this.retirement?.catch(() => {}) ?? Promise.resolve();
  }

  async closeBrowser(browser) {
    if (!browser) return;
    await bounded(browser.close(), this.cleanupTimeout, "browser closure timed out");
  }

  terminal(error) {
    this.stopped = true;
    this.browser = null;
    this.generation.abort(error);
    this.log("browser recovery exhausted", { error: error.message });
    this.fatal(error);
  }

  async replace(reason) {
    const previous = this.browser;
    this.browser = null;
    this.generation.abort(failure(`browser unavailable: ${reason}`, 503));
    this.log("browser unavailable", { reason });
    try {
      this.retirement = this.closeBrowser(previous);
      await this.retirement;
    } catch (error) {
      // Never overlap a replacement with a process we cannot retire.
      this.terminal(error);
      return;
    }
    for (const [attempt, wait] of this.backoff.entries()) {
      if (this.stopped) return;
      if (wait) await delay(wait);
      if (this.stopped) return;
      this.log("browser recovery attempt", { attempt: attempt + 1 });
      let candidate;
      try {
        candidate = await this.launch(launchOptions);
        // Connected alone is insufficient: prove context/page creation works.
        await bounded((async () => {
          const context = await candidate.newContext();
          try { await context.newPage(); } finally { await context.close(); }
        })(), this.cleanupTimeout, "browser readiness probe timed out");
        if (!candidate.isConnected()) throw failure("browser disconnected during readiness probe");
        if (this.stopped) { await this.closeBrowser(candidate); return; }
        this.generation = new AbortController();
        this.browser = candidate;
        candidate.once("disconnected", () => {
          if (this.stopped || this.browser !== candidate) return;
          this.log("browser disconnected");
          this.crashes = this.crashes.filter((time) => Date.now() - time < 60_000);
          this.crashes.push(Date.now());
          if (this.crashes.length >= 3) this.terminal(failure("browser crashed three times in one minute"));
          else void this.recover("unexpected disconnect");
        });
        this.log("browser ready", { attempt: attempt + 1 });
        return;
      } catch (error) {
        this.log("browser launch failed", { attempt: attempt + 1, error: error.message });
        try { await this.closeBrowser(candidate); } catch (closeError) { this.terminal(closeError); return; }
        if (attempt === this.backoff.length - 1) this.terminal(error);
      }
    }
  }

  async stop() {
    this.stopped = true;
    this.generation.abort(failure("service is stopping", 503));
    const browser = this.browser;
    this.browser = null;
    await this.closeBrowser(browser);
    await this.recovery;
  }
}
