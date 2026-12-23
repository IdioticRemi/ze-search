import { execFile, spawn } from "node:child_process";
import { writeFile } from "node:fs/promises";
import { createInterface } from "node:readline";
import { promisify } from "node:util";
import { test as base, expect, type BrowserContext, type Page } from "@playwright/test";
import { devBin, root, serverBin } from "./paths.ts";

export { expect };

export type StackOptions = {
  /** ZE_AUTH; "" lets the setup wizard ask. */
  auth: "none" | "key" | "";
  /** Walk the first-run wizard instead of skipping it. */
  setup: boolean;
};

/** One throwaway ze-search: fresh data dir, loopback ports, stubbed upstreams. */
export type Stack = {
  url: string;
  /** SearXNG + AI (/v1) + offline fetch stub. Queries with zz-empty, zz-down or zz-hang pick a failure mode. */
  stub: string;
  env: Record<string, string>;
  /** One-time links the server printed: `claim` (key mode), `setup` (setup mode). */
  links: { claim?: string; setup?: string };
  /** Runs `ze-search <args>` against this stack's data dir and returns stdout. */
  cli: (...args: string[]) => Promise<string>;
  /** Answers pending zz-hang searches, and every later one at once. */
  release: () => Promise<void>;
};

type Fixtures = {
  stackOptions: StackOptions;
  stack: Stack;
  /** Non-loopback URLs the browser tried to load (all blocked). Must be empty at the end unless a test clears it. */
  external: string[];
  /** A second browser (another device or person) on this stack, under the same third-party guard. */
  newContext: () => Promise<BrowserContext>;
};

const loopback = new Set(["127.0.0.1", "localhost", "[::1]"]);

export const test = base.extend<Fixtures>({
  stackOptions: [{ auth: "none", setup: false }, { option: true }],

  // Own budget, so a slow start never eats into the journey's timeout.
  stack: [
    async ({ stackOptions }, use, testInfo) => {
      const activeServerBin =
        process.env.ZE_SHOTS_RUN === "1" && process.env.ZE_SHOTS_SERVER_BIN
          ? process.env.ZE_SHOTS_SERVER_BIN
          : serverBin;
      const args = ["-bin", activeServerBin, "-json", `-auth=${stackOptions.auth}`];
      if (stackOptions.setup) args.push("-setup");
      const proc = spawn(devBin, args, { cwd: root, stdio: ["pipe", "pipe", "pipe"] });
      let log = "";
      proc.stderr.on("data", (b: Buffer) => (log += b.toString()));
      const exited = new Promise<number | null>((done) => proc.on("close", done));
      try {
        const ready = await new Promise<string>((resolve, reject) => {
          createInterface({ input: proc.stdout }).once("line", resolve);
          proc.once("error", (e) =>
            reject(new Error(`can't start ${devBin} (run without E2E_SKIP_BUILD)`, { cause: e })),
          );
          void exited.then((code) =>
            reject(new Error(`stack exited (${code}) before ready:\n${log.slice(-2000)}`)),
          );
        });
        const r = JSON.parse(ready) as Pick<Stack, "url" | "stub" | "env" | "links">;
        const run = promisify(execFile);
        const cliEnv = Object.fromEntries(
          Object.entries(process.env).filter(([k]) => !k.toUpperCase().startsWith("ZE_")),
        );
        await use({
          ...r,
          links: r.links ?? {},
          cli: async (...cmd) =>
            (await run(activeServerBin, cmd, { env: { ...cliEnv, ...r.env } })).stdout,
          release: async () => {
            await fetch(`${r.stub}/stub/release`, { method: "POST" });
          },
        });
      } finally {
        proc.stdin.end();
        const stopped = await Promise.race([
          exited,
          new Promise((t) => setTimeout(t, 5000, "timeout")),
        ]);
        if (stopped === "timeout") proc.kill();
        if (testInfo.status !== testInfo.expectedStatus) {
          const path = testInfo.outputPath("server.log");
          await writeFile(path, log);
          await testInfo.attach("server.log", { path, contentType: "text/plain" });
        }
      }
    },
    { timeout: 30_000 },
  ],

  baseURL: async ({ stack }, use) => use(stack.url),

  external: async ({ context }, use) => {
    const seen: string[] = [];
    await guard(context, seen);
    await use(seen);
    expect(seen, "the browser contacted a third party").toEqual([]);
  },

  newContext: async ({ browser, stack, external }, use) => {
    const opened: BrowserContext[] = [];
    await use(async () => {
      const ctx = await browser.newContext({ baseURL: stack.url });
      await guard(ctx, external);
      opened.push(ctx);
      return ctx;
    });
    await Promise.all(opened.map((c) => c.close()));
  },

  page: async ({ page, external }, use) => {
    void external;
    await use(page);
  },
});

/** Given/When/Then steps: they name the journey in traces and failure output. */
export const given = (title: string, body: () => Promise<void>) =>
  test.step(`Given ${title}`, body);
export const when = (title: string, body: () => Promise<void>) => test.step(`When ${title}`, body);
export const then = (title: string, body: () => Promise<void>) => test.step(`Then ${title}`, body);

/** Pastes through the real clipboard into whatever has the focus. */
export async function paste(page: Page, text: string) {
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.evaluate((t) => navigator.clipboard.writeText(t), text);
  await page.keyboard.press("ControlOrMeta+V");
}

const isLoopback = (url: string) => loopback.has(new URL(url).hostname);

/** Blocks and records every non-loopback request, including server redirects. */
async function guard(context: BrowserContext, seen: string[]) {
  const record = (url: string) => {
    if (!seen.includes(url)) seen.push(url);
  };
  // Routes only see the first hop of a redirect; every hop fires "request",
  // so a redirected subresource that escapes the route still fails the test.
  context.on("request", (req) => {
    if (!isLoopback(req.url())) record(req.url());
  });
  await context.routeWebSocket(
    (url) => !isLoopback(url.href),
    (ws) => {
      record(ws.url());
      return ws.close();
    },
  );
  await context.route("**/*", async (route) => {
    const req = route.request();
    if (!isLoopback(req.url())) {
      record(req.url());
      return route.abort("blockedbyclient");
    }
    if (!req.isNavigationRequest()) return route.continue();
    // Playwright follows redirects without routing them again, so a server
    // redirect (e.g. a bang) would reach the internet: stop at the 3xx.
    const res = await route.fetch({ maxRedirects: 0 });
    const location = res.headers()["location"];
    if (res.status() >= 300 && res.status() < 400 && location) {
      const target = new URL(location, req.url()).href;
      if (!isLoopback(target)) {
        record(target);
        return route.fulfill({ status: 200, contentType: "text/html", body: "" });
      }
    }
    return route.fulfill({ response: res });
  });
}
