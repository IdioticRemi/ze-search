import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, lazyPlugins } from "vite-plus";

const backend = "http://localhost:8080";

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
    },
    options: {
      typeAware: true,
      typeCheck: true,
    },
    jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
  },
  plugins: lazyPlugins(() => [react(), tailwindcss()]),
  build: {
    // Embedded into the Go binary by internal/webui.
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
  },
  server: {
    port: 5173,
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
