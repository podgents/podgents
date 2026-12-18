#!/usr/bin/env node
// Validates ARCHITECTURE_MAP.json paths, module dependency boundaries, and reports code cohesion metrics.

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mapPath = path.join(root, "ARCHITECTURE_MAP.json");
const asJson = process.argv.includes("--json");

const skipDirs = new Set([".git", "node_modules", "dist", "bin", "target", "vendor", "release", "runtime", ".runtime-cache"]);
const codeExts = new Set([".go", ".ts", ".tsx", ".js", ".mjs", ".cjs", ".css", ".html", ".sh"]);

function isTestFile(rel) {
  return (
    rel.includes("_test.go") ||
    rel.includes(".test.") ||
    rel.includes(".spec.") ||
    rel.includes("/test/") ||
    rel.startsWith("desktop/test/") ||
    rel.startsWith("web/src/test/")
  );
}

function walk(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (skipDirs.has(entry.name)) continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full, out);
    else out.push(full);
  }
  return out;
}

function extractGoImports(content) {
  const imports = [];
  let inBlock = false;
  for (const rawLine of content.split("\n")) {
    const line = rawLine.replace(/\/\/.*$/, "").trim();
    if (!line) continue;
    if (inBlock) {
      if (line.startsWith(")")) {
        inBlock = false;
        continue;
      }
      const m = line.match(/"([^"]+)"/);
      if (m) imports.push(m[1]);
      continue;
    }
    if (/^import\s*\($/.test(line)) {
      inBlock = true;
      continue;
    }
    const single = line.match(/^import\s+(?:[A-Za-z0-9_.]+\s+)?"([^"]+)"/);
    if (single) imports.push(single[1]);
  }
  return imports;
}

const map = JSON.parse(fs.readFileSync(mapPath, "utf8"));
const errors = [];

// Verify constraints doc and shared primitives exist.
if (map.constraints_doc && !fs.existsSync(path.join(root, map.constraints_doc))) {
  errors.push(`missing constraints_doc: ${map.constraints_doc}`);
}
for (const [name, rel] of Object.entries(map.shared_primitives ?? {})) {
  if (!fs.existsSync(path.join(root, rel))) {
    errors.push(`missing shared primitive (${name}): ${rel}`);
  }
}

// Verify declared module and domain paths exist.
for (const [modName, mod] of Object.entries(map.modules)) {
  for (const entry of [mod.root, ...(mod.entrypoints ?? [])]) {
    if (!fs.existsSync(path.join(root, entry))) {
      errors.push(`missing module path (${modName}): ${entry}`);
    }
  }
}
for (const [domainName, groups] of Object.entries(map.domains)) {
  for (const paths of Object.values(groups)) {
    for (const p of paths) {
      if (!fs.existsSync(path.join(root, p))) {
        errors.push(`missing domain path (${domainName}): ${p}`);
      }
    }
  }
}

// Verify Go module dependency DAG boundaries and collect production code metrics.
const metrics = { prod_lines: 0, test_lines: 0, files_over_500: 0, files_over_1000: 0, by_module: {} };
for (const [modName, mod] of Object.entries(map.modules)) {
  const modDir = path.join(root, mod.root);
  const files = walk(modDir);
  const modStats = { prod_lines: 0, test_lines: 0, prod_files: 0, over_500: 0, over_1000: 0, max_lines: 0, max_file: "" };
  const forbidden = mod.forbidden_imports ?? [];

  for (const full of files) {
    const rel = path.relative(root, full).split(path.sep).join("/");
    const ext = path.extname(rel);
    if (!codeExts.has(ext)) continue;
    const content = fs.readFileSync(full, "utf8");
    const lines = content.length === 0 ? 0 : content.split("\n").length - (content.endsWith("\n") ? 1 : 0);

    if (ext === ".go" && forbidden.length > 0) {
      for (const imp of extractGoImports(content)) {
        for (const bad of forbidden) {
          if (imp === bad || imp.startsWith(`${bad}/`)) {
            errors.push(`forbidden import in ${rel}: ${imp}`);
          }
        }
      }
    }

    if (isTestFile(rel)) {
      modStats.test_lines += lines;
      metrics.test_lines += lines;
    } else {
      modStats.prod_lines += lines;
      modStats.prod_files += 1;
      metrics.prod_lines += lines;
      if (lines > 500) {
        modStats.over_500 += 1;
        metrics.files_over_500 += 1;
      }
      if (lines > 1000) {
        modStats.over_1000 += 1;
        metrics.files_over_1000 += 1;
      }
      if (lines > modStats.max_lines) {
        modStats.max_lines = lines;
        modStats.max_file = rel;
      }
    }
  }
  metrics.by_module[modName] = modStats;
}

if (asJson) {
  console.log(JSON.stringify({ ok: errors.length === 0, errors, metrics }, null, 2));
} else {
  console.log(`Architecture check: ${errors.length === 0 ? "PASS" : "FAIL"}`);
  console.log(`Prod lines: ${metrics.prod_lines} | Test lines: ${metrics.test_lines} | >500L: ${metrics.files_over_500} | >1000L: ${metrics.files_over_1000}`);
  for (const [name, s] of Object.entries(metrics.by_module)) {
    console.log(`  ${name.padEnd(10)} prod=${String(s.prod_lines).padStart(7)}  files=${String(s.prod_files).padStart(3)}  >500L=${String(s.over_500).padStart(3)}  >1000L=${String(s.over_1000).padStart(2)}  max=${s.max_lines} (${s.max_file})`);
  }
  for (const err of errors) console.error(`ERROR: ${err}`);
}

process.exit(errors.length === 0 ? 0 : 1);
