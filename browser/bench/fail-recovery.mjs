// Container-only fault injection; never copied into the production image.
// /tmp is writable container storage in this test (not a tmpfs), so the marker
// survives Docker's restart and allows the second boot to recover normally.
import { existsSync, writeFileSync } from "node:fs";
import { firefox } from "playwright";
const marker = "/tmp/zsy79-launch-fault-used";
const inject = !existsSync(marker);
if (inject) writeFileSync(marker, "used");
const launch = firefox.launch.bind(firefox);
let calls = 0;
firefox.launch = (options) => {
  if (inject && ++calls > 1) throw new Error("injected browser launch failure");
  return launch(options);
};
await import("../server.mjs");
