import { execSync, spawnSync } from "node:child_process";
import { devBin, root, serverBin } from "./paths.ts";

// Builds the UI, embeds it in the server binary, and builds the stack launcher.
// E2E_SKIP_BUILD=1 reuses bin/ (e.g. rerunning one journey without changes).
// ZE_SHOTS_SERVER_BIN reuses a separately built server binary, honoured only
// during `vp run shots` (ZE_SHOTS_RUN=1) so a stray env var never poisons `vp run check`.
export default function build() {
  if (process.env.E2E_SKIP_BUILD === "1") return;
  const customBin = process.env.ZE_SHOTS_RUN === "1" ? process.env.ZE_SHOTS_SERVER_BIN : "";
  const cmds = customBin
    ? [`go build -o "${devBin}" ./tools/dev`]
    : [
        "vp run build:web",
        `go build -o "${serverBin}" ./cmd/ze-search`,
        `go build -o "${devBin}" ./tools/dev`,
      ];
  for (const cmd of cmds) {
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
  const bins = customBin ? [customBin, devBin] : [serverBin, devBin];
  for (const bin of bins) spawnSync(bin, ["version"], { stdio: "ignore" });
}
