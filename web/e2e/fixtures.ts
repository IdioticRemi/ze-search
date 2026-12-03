import { execFile, spawn } from "node:child_process";
import { writeFile } from "node:fs/promises";
import { createInterface } from "node:readline";
import { promisify } from "node:util";
import { test as base, expect } from "@playwright/test";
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
  /** Answers every pending zz-hang search. */
  release: () => Promise<void>;
};

type Fixtures = {
  stackOptions: StackOptions;
  stack: Stack;
  /** Non-loopback URLs the browser tried to load (all blocked). Must be empty at the end unless a test clears it. */
  external: string[];
};

const loopback = new Set(["127.0.0.1", "localhost", "[::1]"]);

export const test = base.extend<Fixtures>({
  stackOptions: [{ auth: "none", setup: false }, { option: true }],

  stack: async ({ stackOptions }, use, testInfo) => {
    const args = ["-bin", serverBin, "-json", `-auth=${stackOptions.auth}`];
    if (stackOptions.setup) args.push("-setup");
    const proc = spawn(devBin, args, { cwd: root, stdio: ["pipe", "pipe", "pipe"] });
    let log = "";
    proc.stderr.on("data", (b: Buffer) => (log += b.toString()));
    const exited = new Promise<number | null>((done) => proc.on("exit", done));

    const ready = await new Promise<string>((resolve, reject) => {
      const lines = createInterface({ input: proc.stdout });
      lines.once("line", resolve);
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
      cli: async (...cmd) => (await run(serverBin, cmd, { env: { ...cliEnv, ...r.env } })).stdout,
      release: async () => {
        await fetch(`${r.stub}/stub/release`, { method: "POST" });
      },
    });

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
  },

  baseURL: async ({ stack }, use) => use(stack.url),

  external: async ({ context }, use) => {
    const seen: string[] = [];
    await context.route("**/*", (route) => {
      const u = new URL(route.request().url());
      if (loopback.has(u.hostname) || loopback.has(u.host.replace(/:\d+$/, ""))) {
        return route.continue();
      }
      seen.push(u.href);
      return route.abort("blockedbyclient");
    });
    await use(seen);
    expect(seen, "the browser contacted a third party").toEqual([]);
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
