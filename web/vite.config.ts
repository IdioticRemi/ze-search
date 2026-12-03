import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, lazyPlugins } from "vite-plus";

// `vp run dev` (tools/dev) sets these so parallel worktrees never share a
// port or proxy to another worktree's API.
const backend = process.env.ZE_DEV_API ?? "http://localhost:8080";
const devPort = Number(process.env.ZE_DEV_WEB_PORT) || undefined;

// Every request goes through src/lib/api.ts so it gets the same credentials,
// CSRF and error handling.
const fetchMessage = "Call the server through src/lib/api.ts.";

// https://vite.dev/config/
export default defineConfig({
  // Generated from Go by tygo; must stay byte-identical to the generator output.
  fmt: { ignorePatterns: ["src/gen/**"] },
  lint: {
    plugins: ["react", "typescript", "oxc"],
    rules: {
      "react/rules-of-hooks": "error",
      "react/only-export-components": ["warn", { allowConstantExport: true }],
      "vite-plus/prefer-vite-plus-imports": "error",
      "no-restricted-globals": ["error", { name: "fetch", message: fetchMessage }],
      "no-restricted-properties": [
        "error",
        ...["window", "globalThis", "self"].map((object) => ({
          object,
          property: "fetch",
          message: fetchMessage,
        })),
      ],
    },
    overrides: [
      {
        files: ["src/lib/api.ts", "**/*.test.ts", "**/*.test.tsx"],
        rules: { "no-restricted-globals": "off", "no-restricted-properties": "off" },
      },
      {
        // Playwright fixtures call `use()`, which is not a React hook.
        files: ["e2e/**"],
        rules: {
          "react/rules-of-hooks": "off",
          "no-restricted-globals": "off",
          "no-restricted-properties": "off",
        },
      },
    ],
    options: {
      typeAware: true,
      typeCheck: true,
    },
    jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
  },
  plugins: lazyPlugins(() => [react(), tailwindcss()]),
  test: { setupFiles: ["src/test-setup.ts"] },
  build: {
    // Embedded into the Go binary by internal/webui.
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
  },
  server: {
    ...(devPort ? { host: "127.0.0.1", port: devPort, strictPort: true } : { port: 5173 }),
    proxy: {
      "/api": backend,
      "/manage/api": backend,
      "/setup/api": backend,
      "/suggest": backend,
      "/opensearch.xml": backend,
      "/fav": backend,
      "/img": backend,
      "/healthz": backend,
      // Bang redirects are resolved by the Go server; plain searches are SPA routes.
      "/search": {
        target: backend,
        bypass: (req) => (/[?&]q=[^&]*(!|%21)/.test(req.url ?? "") ? undefined : "/index.html"),
      },
    },
  },
});
