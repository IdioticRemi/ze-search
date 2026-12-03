import { execSync, spawnSync } from "node:child_process";
import { devBin, root, serverBin } from "./paths.ts";

// Builds the UI, embeds it in the server binary, and builds the stack launcher.
// E2E_SKIP_BUILD=1 reuses bin/ (e.g. rerunning one journey without changes).
export default function build() {
  if (process.env.E2E_SKIP_BUILD === "1") return;
  for (const cmd of [
    "vp run build:web",
    `go build -o "${serverBin}" ./cmd/ze-search`,
    `go build -o "${devBin}" ./tools/dev`,
  ]) {
    try {
      execSync(cmd, { cwd: root, stdio: "pipe" });
    } catch (e) {
      const err = e as { stdout?: Buffer; stderr?: Buffer };
      process.stderr.write(`${cmd} failed:\n${String(err.stdout)}${String(err.stderr)}`);
      throw new Error(`e2e build failed: ${cmd}`, { cause: e });
    }
  }
  // The first start of a fresh executable can be slow (antivirus scans on
  // Windows); pay it once here, not in every worker's stack timeout.
  for (const bin of [serverBin, devBin]) spawnSync(bin, ["version"], { stdio: "ignore" });
}
