import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { root } from "../paths.ts";
import {
  ALL_THEMES,
  ALL_WIDTHS,
  CORE_VIEWS,
  VIEW_DEFS,
  parseCsvList,
  parseViews,
} from "./views.ts";

// `vp run` may forward a literal `--` before user args; strip it.
const rawArgs = process.argv.slice(2).filter((arg) => arg !== "--");

function usage(): string {
  return [
    "Usage: vp run shots <label> [options]",
    "",
    "Options:",
    "  --label=<name>        Output folder under .design/shots/<name>",
    "  --views=<spec>        core (default), all, or comma-separated view names",
    `  --themes=<list>       Comma-separated subset of ${ALL_THEMES.join(", ")}`,
    `  --widths=<list>       Comma-separated subset of ${ALL_WIDTHS.map((w) => w.name).join(", ")}`,
    "  --bin=<path>          Prebuilt server binary (repo-root relative; uses current tools/dev launcher)",
    "  --list                List available views and exit",
  ].join("\n");
}

function fail(msg: string): never {
  process.stderr.write(`${msg}\n`);
  process.exit(1);
}

let label = process.env.ZE_SHOTS_LABEL ?? "";
let viewsSpec = "core";
let themesSpec = ALL_THEMES.join(",");
let widthsSpec = ALL_WIDTHS.map((w) => w.name).join(",");
let binPath = process.env.ZE_SHOTS_SERVER_BIN ?? "";
let listOnly = false;

for (let i = 0; i < rawArgs.length; i++) {
  const arg = rawArgs[i]!;
  const takeValue = (name: string) => {
    const eq = arg.indexOf("=");
    if (eq >= 0) return arg.slice(eq + 1);
    const next = rawArgs[++i];
    if (!next) fail(`Missing value for ${name}\n${usage()}`);
    return next;
  };
  if (arg === "--list") {
    listOnly = true;
  } else if (arg === "--help" || arg === "-h") {
    process.stdout.write(`${usage()}\n`);
    process.exit(0);
  } else if (arg === "--label" || arg.startsWith("--label=")) {
    label = takeValue("--label");
  } else if (arg === "--views" || arg.startsWith("--views=")) {
    viewsSpec = takeValue("--views");
  } else if (arg === "--themes" || arg.startsWith("--themes=")) {
    themesSpec = takeValue("--themes");
  } else if (arg === "--widths" || arg.startsWith("--widths=")) {
    widthsSpec = takeValue("--widths");
  } else if (arg === "--bin" || arg.startsWith("--bin=")) {
    binPath = takeValue("--bin");
  } else if (arg.startsWith("-")) {
    fail(`Unknown option "${arg}"\n${usage()}`);
  } else if (!label) {
    label = arg;
  } else {
    fail(`Unexpected argument "${arg}"\n${usage()}`);
  }
}

if (listOnly) {
  for (const v of VIEW_DEFS) {
    const tag = v.core ? "core" : v.group;
    process.stdout.write(`${v.name.padEnd(26)} ${tag}\n`);
  }
  process.exit(0);
}

if (!label) {
  fail(usage());
}
if (!/^[A-Za-z0-9._-]+$/.test(label) || label === "." || label === "..") {
  fail(`Invalid label "${label}": use letters, digits, dots, hyphens, or underscores.`);
}

let views: string[];
let themes: string[];
let widths: string[];
try {
  views = parseViews(viewsSpec);
  themes = parseCsvList(themesSpec, ALL_THEMES, "theme");
  widths = parseCsvList(
    widthsSpec,
    ALL_WIDTHS.map((w) => w.name),
    "width",
  );
} catch (err) {
  fail(err instanceof Error ? err.message : String(err));
}

let resolvedBin = "";
if (binPath) {
  resolvedBin = resolve(root, binPath);
  if (!existsSync(resolvedBin)) {
    fail(`Server binary not found: ${resolvedBin}`);
  }
}

const relDir = `.design/shots/${label}`;
const outDir = resolve(root, relDir);
// Initialize output dir here so multiple Playwright test groups never wipe each other.
rmSync(outDir, { recursive: true, force: true });
mkdirSync(outDir, { recursive: true });

const env: NodeJS.ProcessEnv = {
  ...process.env,
  ZE_SHOTS_RUN: "1",
  ZE_SHOTS_LABEL: label,
  ZE_SHOTS_VIEWS: views.join(","),
  ZE_SHOTS_THEMES: themes.join(","),
  ZE_SHOTS_WIDTHS: widths.join(","),
};
if (resolvedBin) {
  env.ZE_SHOTS_SERVER_BIN = resolvedBin;
} else {
  delete env.ZE_SHOTS_SERVER_BIN;
}

const webDir = resolve(root, "web");
const cli = fileURLToPath(import.meta.resolve("@playwright/test/cli"));
const res = spawnSync(process.execPath, [cli, "test", "-c", "playwright.shots.config.ts"], {
  cwd: webDir,
  stdio: "inherit",
  env,
});

if (res.error) {
  fail(res.error.message);
}
if (res.status !== 0) {
  process.exit(res.status ?? 1);
}

const files = readdirSync(outDir)
  .filter((name) => name.endsWith(".png"))
  .sort();

let gitSha = "";
let gitDirty = false;
try {
  gitSha = execFileSync("git", ["rev-parse", "--short", "HEAD"], {
    cwd: root,
    encoding: "utf8",
  }).trim();
  gitDirty =
    execFileSync("git", ["status", "--porcelain"], {
      cwd: root,
      encoding: "utf8",
    }).trim().length > 0;
} catch {
  // Ignore git metadata errors outside a repo.
}

const widthMap = Object.fromEntries(
  widths.map((name) => {
    const w = ALL_WIDTHS.find((item) => item.name === name)!;
    return [name, { width: w.width, height: w.height }];
  }),
);

writeFileSync(
  resolve(outDir, "manifest.json"),
  JSON.stringify(
    {
      label,
      views,
      isCore: views.length === CORE_VIEWS.length && CORE_VIEWS.every((v, i) => views[i] === v),
      themes,
      widths: widthMap,
      gitSha,
      gitDirty,
      platform: process.platform,
      serverBin: resolvedBin || "built",
      capturedAt: new Date().toISOString(),
      files,
    },
    null,
    2,
  ) + "\n",
);

process.stdout.write(`${relDir} (${files.length} files)\n`);
