import { defineConfig } from "vite-plus";

// Root config drives the pre-commit hook (`vp staged`) and protects non-web
// files if someone runs `vp fmt` from the repository root. The web app has its
// own config in web/vite.config.ts.
export default defineConfig({
  fmt: {
    ignorePatterns: [
      "web/src/gen/**",
      "internal/**",
      "cmd/**",
      "tools/**",
      ".github/**",
      "docs/**",
      "*.md",
      "package.json",
      "pnpm-lock.yaml",
      "tygo.yaml",
      "t3.json",
      ".projections-bookmarks.json",
    ],
  },
  staged: {
    // Format, lint and typecheck only; tests run in `vp run check` and CI.
    "web/**/*.{ts,tsx,css,html,json}": () => "vp run --filter web check:fast",
    "**/*.go": "gofmt -w",
  },
});
