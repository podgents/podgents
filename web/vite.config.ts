import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { fileURLToPath, URL } from "node:url";

// Contract types come from `contracts/ts/v1` at the repository root, not copied into web,
// so the dev server must read the parent directory.
// The control plane sends no CORS headers, so development uses the same-origin proxy:
// `PODGENTS_API_TARGET=http://127.0.0.1:<port> npm run dev` retargets it, defaulting to local 8080.
const apiTarget = process.env.PODGENTS_API_TARGET ?? "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  build: {
    rollupOptions: {
      output: {
        manualChunks: {
          // Keep heavyweight, interaction-only features out of the shared application chunk.
          codemirror: ["@codemirror/commands", "@codemirror/lang-markdown", "@codemirror/language", "@codemirror/state", "@codemirror/view", "@lezer/common", "@lezer/markdown"],
          documents: ["pdfjs-dist", "react-pdf"],
          diagrams: ["mermaid"],
          terminal: ["@xterm/addon-fit", "@xterm/xterm"],
          lightbox: ["yet-another-react-lightbox"],
        },
      },
    },
  },
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
      "@contracts": fileURLToPath(new URL("../contracts/ts/v1", import.meta.url)),
      "@contracts-json": fileURLToPath(new URL("../contracts", import.meta.url)),
    },
  },
  server: {
    port: 5173,
    fs: { allow: [".."] },
    // Development proxies the API to the local control plane so the browser sees one origin;
    // production is same-origin too, so an empty baseUrl means same origin.
    proxy: {
      "/api": { target: apiTarget, changeOrigin: false, ws: true },
      "/healthz": { target: apiTarget, changeOrigin: false },
      "/readyz": { target: apiTarget, changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    globals: true,
    testTimeout: 15000,
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
  },
});
