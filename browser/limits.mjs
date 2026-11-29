export const limits = Object.freeze({
  concurrency: 1,
  queue: 4,
  queueWait: 10_000,
  fetchTimeout: 55_000,
  cleanupTimeout: 3_000,
  requestBody: 16 * 1024,
  feedBody: 8 * 1024 * 1024,
  wireBytes: 10 * 1024 * 1024,
  requests: 64,
  sockets: 8,
});

export function failure(message, status = 502) {
  return Object.assign(new Error(message), { status });
}

// Race I/O against cancellation without leaving a listener on a long-lived signal.
export function cancellable(operation, signal) {
  return new Promise((resolve, reject) => {
    const abort = () => reject(signal.reason);
    signal.addEventListener("abort", abort, { once: true });
    if (signal.aborted) abort();
    Promise.resolve(operation).then(resolve, reject).finally(() => {
      signal.removeEventListener("abort", abort);
    });
  });
}

export async function bounded(operation, timeout, message) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(failure(message)), timeout);
  try {
    return await cancellable(operation, controller.signal);
  } finally {
    clearTimeout(timer);
  }
}

export class Slots {
  constructor(config = limits) {
    this.config = config;
    this.active = 0;
    this.waiters = [];
  }

  async acquire(signal) {
    signal.throwIfAborted();
    if (this.active < this.config.concurrency) {
      this.active++;
    } else {
      if (this.waiters.length >= this.config.queue) throw failure("fetch queue is full", 503);
      await new Promise((resolve, reject) => {
        const waiter = { resolve: () => { clean(); resolve(); } };
        const cancel = (error) => {
          this.waiters = this.waiters.filter((item) => item !== waiter);
          clean();
          reject(error);
        };
        const abort = () => cancel(signal.reason);
        const timer = setTimeout(() => cancel(failure("fetch queue wait expired", 503)), this.config.queueWait);
        const clean = () => {
          clearTimeout(timer);
          signal.removeEventListener("abort", abort);
        };
        signal.addEventListener("abort", abort, { once: true });
        this.waiters.push(waiter);
      });
    }
    let released = false;
    return () => {
      if (released) return;
      released = true;
      const next = this.waiters.shift();
      if (next) next.resolve();
      else this.active--;
    };
  }
}
