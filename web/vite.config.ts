import { brotliCompressSync, constants as zlibConstants, gzipSync } from "node:zlib";
import { readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { extname, join } from "node:path";
import { fileURLToPath, URL } from "node:url";
import ts from "typescript";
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

const LOCALE_VIRTUAL_PREFIX = "virtual:podgents-locale/";
const LOCALE_RESOLVED_PREFIX = "\0virtual:podgents-locale/";
const PAIRS_DIR = fileURLToPath(new URL("./src/lib/messages/catalog/pairs", import.meta.url));

/** Compiles paired [en, zh-CN] message tables into isolated per-locale virtual chunks. */
function localeSplitPlugin(): Plugin {
  let cachedMtime = -1;
  let cachedTables: { en: Record<string, string>; "zh-CN": Record<string, string> } | null = null;

  const loadTables = (watch?: (file: string) => void) => {
    const files = readdirSync(PAIRS_DIR).filter((name) => name.endsWith(".ts")).sort();
    let maxMtime = 0;
    for (const file of files) {
      const full = join(PAIRS_DIR, file);
      watch?.(full);
      const mtime = statSync(full).mtimeMs;
      if (mtime > maxMtime) maxMtime = mtime;
    }
    if (cachedTables && cachedMtime === maxMtime) return cachedTables;

    const en: Record<string, string> = {};
    const zhCN: Record<string, string> = {};
    for (const file of files) {
      const source = readFileSync(join(PAIRS_DIR, file), "utf8");
      const { outputText } = ts.transpileModule(source, {
        compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
      });
      const mod: { exports: Record<string, Record<string, readonly [string, string]>> } = { exports: {} };
      new Function("exports", "module", outputText)(mod.exports, mod);
      for (const table of Object.values(mod.exports)) {
        for (const [key, pair] of Object.entries(table)) {
          en[key] = pair[0];
          zhCN[key] = pair[1];
        }
      }
    }
    cachedMtime = maxMtime;
    cachedTables = { en, "zh-CN": zhCN };
    return cachedTables;
  };

  return {
    name: "podgents-locale-split",
    resolveId(id) {
      if (id.startsWith(LOCALE_VIRTUAL_PREFIX)) return `\0${id}`;
      return undefined;
    },
    load(id) {
      if (!id.startsWith(LOCALE_RESOLVED_PREFIX)) return undefined;
      const locale = id.slice(LOCALE_RESOLVED_PREFIX.length);
      const tables = loadTables((file) => this.addWatchFile(file));
      if (locale === "zh-CN") return `export const zhCN = ${JSON.stringify(tables["zh-CN"])};`;
      if (locale === "en") return `export const en = ${JSON.stringify(tables.en)};`;
      return undefined;
    },
  };
}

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
  if (id === `${LOCALE_RESOLVED_PREFIX}en`) return "locale-en";
  if (id === `${LOCALE_RESOLVED_PREFIX}zh-CN`) return "locale-zh-CN";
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
  plugins: [localeSplitPlugin(), react(), precompressAssetsPlugin()],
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
