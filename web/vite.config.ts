import { brotliCompressSync, constants as zlibConstants, gzipSync } from "node:zlib";
import { readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { extname, join } from "node:path";
import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";

// Contract types come from `contracts/ts/v1` at the repository root, not copied into web,
// so the dev server must read the parent directory.
// The control plane sends no CORS headers, so development uses the same-origin proxy:
// `PODGENTS_API_TARGET=http://127.0.0.1:<port> npm run dev` retargets it, defaulting to local 8080.
const apiTarget = process.env.PODGENTS_API_TARGET ?? "http://127.0.0.1:8080";

const COMPRESSIBLE_EXTS = new Set([".js", ".mjs", ".css", ".svg", ".html", ".json"]);
const MIN_COMPRESS_BYTES = 512;

/** Generates Brotli-11 (.br) and Gzip-9 (.gz) sidecars for static web assets after build. */
function precompressAssetsPlugin(): Plugin {
  let outDir = "dist";
  return {
    name: "podgents-precompress",
    apply: "build",
    configResolved(config) {
      outDir = config.build.outDir;
    },
    closeBundle() {
      const walk = (dir: string) => {
        for (const entry of readdirSync(dir, { withFileTypes: true })) {
          const full = join(dir, entry.name);
          if (entry.isDirectory()) {
            walk(full);
            continue;
          }
          if (!COMPRESSIBLE_EXTS.has(extname(entry.name))) continue;
          const size = statSync(full).size;
          if (size < MIN_COMPRESS_BYTES) continue;
          const raw = readFileSync(full);
          const br = brotliCompressSync(raw, {
            params: {
              [zlibConstants.BROTLI_PARAM_QUALITY]: 11,
              [zlibConstants.BROTLI_PARAM_SIZE_HINT]: raw.length,
            },
          });
          if (br.length < raw.length) writeFileSync(`${full}.br`, br);
          const gz = gzipSync(raw, { level: 9 });
          if (gz.length < raw.length) writeFileSync(`${full}.gz`, gz);
        }
      };
      walk(outDir);
    },
  };
}

function manualChunks(id: string): string | undefined {
  const normalized = id.replace(/\\/g, "/");
  if (normalized.includes("/src/components/topics/blocks/mermaid/")) {
    return "mermaid-native";
  }
  if (!normalized.includes("/node_modules/")) return undefined;

  if (
    normalized.includes("/node_modules/react/") ||
    normalized.includes("/node_modules/react-dom/") ||
    normalized.includes("/node_modules/scheduler/")
  ) {
    return "react-vendor";
  }
  if (
    normalized.includes("/node_modules/@radix-ui/") ||
    normalized.includes("/node_modules/sonner/") ||
    normalized.includes("/node_modules/tailwind-merge/") ||
    normalized.includes("/node_modules/clsx/") ||
    normalized.includes("/node_modules/class-variance-authority/")
  ) {
    return "radix-vendor";
  }
  if (normalized.includes("/node_modules/@xterm/")) {
    return "xterm";
  }
  if (normalized.includes("/node_modules/pdfjs-dist/")) {
    return "pdf";
  }
  if (
    normalized.includes("/node_modules/@codemirror/") ||
    normalized.includes("/node_modules/@lezer/") ||
    normalized.includes("/node_modules/style-mod/") ||
    normalized.includes("/node_modules/w3c-keyname/") ||
    normalized.includes("/node_modules/crelt/")
  ) {
    return "codemirror";
  }
  if (
    normalized.includes("/node_modules/react-markdown/") ||
    normalized.includes("/node_modules/remark-") ||
    normalized.includes("/node_modules/rehype-") ||
    normalized.includes("/node_modules/mdast-") ||
    normalized.includes("/node_modules/micromark") ||
    normalized.includes("/node_modules/hast-") ||
    normalized.includes("/node_modules/unist-") ||
    normalized.includes("/node_modules/unified/") ||
    normalized.includes("/node_modules/vfile") ||
    normalized.includes("/node_modules/property-information/") ||
    normalized.includes("/node_modules/decode-named-character-reference/") ||
    normalized.includes("/node_modules/character-entities")
  ) {
    return "markdown-vendor";
  }
  return undefined;
}

export default defineConfig({
  plugins: [react(), precompressAssetsPlugin()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
      "@contracts": fileURLToPath(new URL("../contracts/ts/v1", import.meta.url)),
      "@contracts-json": fileURLToPath(new URL("../contracts", import.meta.url)),
    },
  },
  build: {
    target: "es2020",
    minify: "esbuild",
    cssMinify: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks,
      },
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
