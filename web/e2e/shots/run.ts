import { spawnSync } from "node:child_process";
import { readdirSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { root } from "../paths.ts";

// `vp run` may forward a literal `--` before user args; strip it.
const args = process.argv.slice(2).filter((arg) => arg !== "--");
const label = args[0] ?? process.env.ZE_SHOTS_LABEL ?? "";

if (!label || args.length > 1) {
  process.stderr.write("Usage: vp run shots <label>\n");
  process.exit(1);
}

if (!/^[A-Za-z0-9._-]+$/.test(label) || label === "." || label === "..") {
  process.stderr.write(
    `Invalid label "${label}": use letters, digits, dots, hyphens, or underscores.\n`,
  );
  process.exit(1);
}

const webDir = resolve(root, "web");
const cli = fileURLToPath(import.meta.resolve("@playwright/test/cli"));
const res = spawnSync(process.execPath, [cli, "test", "-c", "playwright.shots.config.ts"], {
  cwd: webDir,
  stdio: "inherit",
  env: { ...process.env, ZE_SHOTS_LABEL: label },
});

if (res.error) {
  process.stderr.write(`${res.error.message}\n`);
  process.exit(1);
}
if (res.status !== 0) {
  process.exit(res.status ?? 1);
}

const relDir = `.design/shots/${label}`;
const outDir = resolve(root, relDir);
const count = readdirSync(outDir).filter((name) => name.endsWith(".png")).length;
process.stdout.write(`${relDir} (${count} files)\n`);
