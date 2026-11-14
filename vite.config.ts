import { defineConfig } from "vite-plus";

// Root config only drives the pre-commit hook (`vp staged`). The web app has
// its own config in web/vite.config.ts.
export default defineConfig({
  staged: {
    "web/**/*.{ts,tsx,css,html,json}": () => "vp run --filter web check",
    "**/*.go": "gofmt -w",
  },
});
