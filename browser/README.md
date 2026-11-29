# Firefox feed helper

This service fetches RSS/Atom only for sources with `browser_fetch` enabled.
Firefox still handles publisher TLS, cookies, JavaScript challenges and
redirects. Each fetch uses a fresh context and a private forwarding proxy;
all destinations and redirects must resolve exclusively to public addresses.

## Resource budget

Use the Compose settings: **1536 MiB memory, 128 MiB shared memory, one active
fetch**. `/tmp` is a 512 MiB tmpfs and the browser home is a 64 MiB tmpfs; these
are ceilings, charged to the same container memory budget. The process limit
remains 256. Keep swap disabled when reproducing measurements.

`limits.mjs` defines these fixed workload bounds:

| Resource | Limit |
|---|---|
| Active contexts | 1 |
| Waiting requests | 4; at most 10 seconds in the context queue |
| HTTP work deadline | 55 seconds, including body upload and queueing; at most 6 further seconds for failed context/browser cleanup |
| Context/browser cleanup | 3 seconds per closure |
| Navigation / challenge | 45 seconds / up to 10 seconds, within the total deadline |
| JSON request body | 16 KiB |
| Returned feed | 8 MiB |
| Total proxy transfer per context | 10 MiB, including all resources and TLS overhead |
| Browser requests per context | 64 |
| Proxy connections | 8 incoming, 16 sockets including upstream peers |

Images, fonts, media, sockets and other unnecessary resource types are blocked.
Documents, challenge scripts, stylesheets, fetch and XHR remain available.
Service workers and WebRTC are disabled. The proxy streams with backpressure,
pins validated DNS answers, and destroys both ends of tunnels on cancellation.
A missing or false Content-Length cannot evade the aggregate transfer cap.
Only the latest main-frame response is retained and read into Node.

Firefox requests identity encoding. Unexpected compressed responses are
rejected: the encrypted CONNECT proxy cannot bound decompressed bytes, and
Playwright's response API buffers the complete decoded body. This makes the
transport budget meaningful even for a compressed bomb. Publishers that ignore
identity encoding need investigation rather than a higher byte limit. The
live CACM AI feed continued to return XML with this policy during validation.

Firefox's XML pretty printer is disabled. Its extra transformed DOM caused the
reproduced OOM, despite the XML body being much smaller than the nominal 8 MiB
limit. See [Mozilla's investigation](https://bugzilla.mozilla.org/show_bug.cgi?id=1921956).
The source XML DOM still costs memory; serializing large feeds and allocating
headroom are both necessary. The memory allocation is based on the measurements
below.

A cgroup v2 monitor samples total container memory every 250 ms, logs usage and
peak every 15 seconds, and cancels active/queued work within 256 MiB of the
container limit. This is an emergency guard; it does not reserve memory against
arbitrarily fast allocations in untrusted scripts. On hosts without a finite
cgroup v2 `memory.max`, the monitor is unavailable; run the measured Docker
configuration. Do not raise concurrency without repeating the probe.

## Browser lifecycle

`GET /health` is 503 during startup or recovery. It becomes 200 only after the
replacement can create and close a context containing a page. Fetches during
recovery fail with 503. A disconnect invalidates the old generation and aborts
its work. Recovery has one shared promise, so concurrent callers cannot launch
multiple browsers. Context creation and context closure failures release their
slot; uncertain cleanup retires the generation before another fetch runs.

Launch attempts have a 10 second timeout and delays of 0, 500 and 2000 ms.
After three failures, failed browser retirement, or three unexpected disconnects
in one minute, Node exits with code 1. Compose's `unless-stopped` policy then
restarts the container. A Docker health failure alone does not restart it.
Normal SIGTERM/SIGINT closes Firefox and sockets, with a 15 second shutdown cap.
No periodic restart is used for memory management.

## Validation and reproduction

Run unit regressions without installing a browser:

```sh
node --test browser/*.test.mjs
```

Build and run the isolated container probe (Docker on Linux, cgroup v2):

```sh
docker build -t ziba-browser:zsy79 browser
browser/bench/run.sh > /tmp/zsy79-after.jsonl
```

The probe uses an internal Docker network in `11.79.0.0/24`, with synthetic
origins and no external routing, so production URL validation remains enabled.
Use a host where that subnet is unused. Names contain the shell PID; cleanup
removes only the probe's containers and network. The probe process itself is
included in container memory measurements. It records `memory.current`,
`memory.peak` and `memory.events`, not just Node's RSS. Work includes 64 small
and 64 near-limit feeds in batches of four, challenge redirects, decorative
assets, missing-length oversized XML, compressed XML, a stalled response and
queue overload. The final phase waits 30 seconds for memory to settle. A second
probe kills the Firefox parent during a stalled fetch, submits concurrent
requests, observes 503 then 200, and requires a successful subsequent feed.

For the pre-fix image, capture only the failing workload:

```sh
BROWSER_IMAGE=ghcr.io/emaori/ziba-browser:latest-dev MEMORY_MIB=768 RECOVERY=0 STRICT=0 \
  WORKLOAD='[["/feed",4]]' browser/bench/run.sh > /tmp/zsy79-before.jsonl
```

Use an immutable pre-fix image digest when comparing releases. The measured
pre-fix image was `sha256:a5fa95e3fca2a8fb051c1456ae60c3e63e90d25ea8d19ea70c6209279d75e04f`.

For exhausted-retry/container-restart validation, build the test-only image:

```sh
docker build -t ziba-browser:zsy79-fault -f browser/bench/Dockerfile browser/bench
```

Run that image in a disposable container with `--init --restart unless-stopped`
and the same memory/shm budget, but a writable `/tmp` on the container layer.
After startup, kill only its Firefox parent (`firefox -no-remote`). The bootstrap
allows the first launch, then injects failures into all three replacements.
Logs must show three failed attempts and terminal exhaustion, Docker's restart
count must increment, and health and a feed fetch must succeed after restart.
The bootstrap's marker survives in the writable layer and disables injection
on the next boot. Fault code is excluded from the production image; there is no
production fault-injection endpoint or environment flag.

## Troubleshooting

Inspect `browser disconnected`, `browser recovery attempt`, `browser launch
failed`, `browser recovery exhausted`, `context cleanup failed`, `container
resources` and `container memory pressure` JSON events. Fetch completion logs
include duration, proxy bytes/sockets and active/queued counts, without URLs,
credentials or feed bodies. An idle request should report zero proxy sockets.
Compare cgroup `oom_kill` deltas with peaks and Docker's restart count; a healthy
Node process alone does not prove the browser survived.

A 503 can mean recovery, queue saturation, queue expiry or memory pressure;
a 504 is the total deadline. A 502 describes publisher/navigation/resource
failure. When a source fails, ordinary Go-fetched sources continue as before.

## Measurements (2026-11-29, Linux amd64, Playwright 1.62.0)

The fixture emits many short XML elements with `application/xml` and no
Content-Length. This exercises the XML viewer rather than a single text node. Summary data is recorded in
[`bench/measurements.json`](bench/measurements.json).
The pre-fix image at 768 MiB reached the cgroup limit with four requests for
1,048,659-byte XML (two active). All failed; `oom_kill` increased by three and
Node remained alive with a disconnected browser. Disabling only pretty printing
made all four succeed, but two concurrent 7 MiB feeds still caused an OOM kill.
This separates the viewer cost from retained-resource leaks and proves that
8 MiB feeds also need a lower concurrency and a measured memory allocation.

Initial updated-container results:

| Workload | Total peak | Idle after 5 s | OOM kills |
|---|---:|---:|---:|
| Four concurrent 1 MiB requests, one active | 529 MiB | 436 MiB | 0 |
| Four concurrent 7.95 MiB requests, one active | 1002 MiB | 500 MiB | 0 |
| Six stalled requests | 534 MiB | 479 MiB | 0 |

The initial near-limit workload leaves about 534 MiB (35%) below the 1536 MiB limit.
The first version's peak was 768 MiB with OOM, so those figures are censored by
its old limit; they are not its true unconstrained requirement. These synthetic
measurements identify a reproducible cause, not the exact PID/allocation killed
in the historical November 25 production incident. Live publisher/challenge
behavior can vary; repeat the probe after changing Firefox or resource limits.

A sustained run of 64 small feeds, 64 feeds of 8,378,253 bytes, eight challenge
redirects and oversized/compressed failure paths completed with **zero OOM
kills**. All 136 supported fetches succeeded. The cgroup high-water mark was
1,233,920,000 bytes (**1177 MiB**), leaving **359 MiB / 23%** below the limit.
Idle memory after the heavy phase was 480 MiB and settled to 418 MiB after the
failure phases and a 30-second wait, rather than growing with each batch.
The earlier stalled-response run rejected excess work immediately, expired
four queued requests at 10 seconds and stopped active navigation at 45 seconds;
four subsequent feeds succeeded. Killing Firefox during a stalled fetch gave
health 503 then 200 in about half a second, rejected all six concurrent callers
and allowed a subsequent feed. The test-only launch fault exhausted exactly
three attempts, exited, and Docker `unless-stopped` restarted the container
once; health and a feed fetch then both returned 200.
