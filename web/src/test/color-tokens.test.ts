import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import postcss from "postcss";
import tailwindcss from "tailwindcss";
import { describe, expect, it } from "vitest";
import tailwindConfig from "../../tailwind.config";

const tokensCssPath = resolve(__dirname, "../styles/tokens.css");
const tokensCss = readFileSync(tokensCssPath, "utf8");

type RGB = [number, number, number];

function extractBlock(css: string, selectorPrefix: string): string {
  const escaped = selectorPrefix.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const match = css.match(new RegExp(`${escaped}\\s*\\{([\\s\\S]*?)\\}`, "m"));
  if (!match?.[1]) throw new Error(`Missing CSS block for ${selectorPrefix}`);
  return match[1];
}

function parseRgbVars(block: string): Record<string, string> {
  const vars: Record<string, string> = {};
  for (const match of block.matchAll(/(--[a-z0-9-]+-rgb)\s*:\s*([^;]+);/g)) {
    const key = match[1];
    const value = match[2];
    if (key && value) vars[key] = value.trim();
  }
  return vars;
}

function resolveRgb(name: string, table: Record<string, string>, seen = new Set<string>()): RGB {
  if (seen.has(name)) throw new Error(`Circular token reference: ${name}`);
  seen.add(name);
  const raw = table[name];
  if (!raw) throw new Error(`Missing RGB token: ${name}`);
  const ref = raw.match(/^var\((--[a-z0-9-]+-rgb)\)$/);
  if (ref?.[1]) return resolveRgb(ref[1], table, seen);
  const [r, g, b, extra] = raw.split(/\s+/).map(Number);
  if (
    extra !== undefined ||
    r === undefined ||
    g === undefined ||
    b === undefined ||
    Number.isNaN(r) ||
    Number.isNaN(g) ||
    Number.isNaN(b)
  ) {
    throw new Error(`Invalid RGB channels for ${name}: ${raw}`);
  }
  return [r, g, b];
}

function relativeLuminance([r, g, b]: RGB): number {
  const channel = (c: number) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

function contrastRatio(fg: RGB, bg: RGB): number {
  const l1 = relativeLuminance(fg);
  const l2 = relativeLuminance(bg);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function composite(fg: RGB, bg: RGB, alpha: number): RGB {
  return [
    Math.round(fg[0] * alpha + bg[0] * (1 - alpha)),
    Math.round(fg[1] * alpha + bg[1] * (1 - alpha)),
    Math.round(fg[2] * alpha + bg[2] * (1 - alpha)),
  ];
}

function collectColorLeafValues(obj: Record<string, unknown>, prefix = ""): Array<[string, string]> {
  const entries: Array<[string, string]> = [];
  for (const [key, value] of Object.entries(obj)) {
    const name = prefix ? `${prefix}.${key}` : key;
    if (typeof value === "string") {
      entries.push([name, value]);
    } else if (value && typeof value === "object") {
      entries.push(...collectColorLeafValues(value as Record<string, unknown>, name));
    }
  }
  return entries;
}

describe("Tailwind color tokens and alpha modifiers", () => {
  const lightBlock = extractBlock(tokensCss, ':root,\n[data-theme="light"]');
  const darkBlock = extractBlock(tokensCss, '[data-theme="dark"]');
  const derivedBlock = extractBlock(tokensCss, ':root,\n[data-theme="light"],\n[data-theme="dark"]');

  const lightRgb = { ...parseRgbVars(lightBlock), ...parseRgbVars(derivedBlock) };
  const darkRgb = { ...lightRgb, ...parseRgbVars(darkBlock), ...parseRgbVars(derivedBlock) };

  it("exposes all opaque Tailwind color tokens with <alpha-value> and matching CSS RGB vars", () => {
    const colors = tailwindConfig.theme?.extend?.colors as Record<string, unknown>;
    const leaves = collectColorLeafValues(colors);
    // Already translucent rgba() or box-shadow tokens that must not be wrapped in rgb().
    const nonRgbTokens = new Set(["code.add", "code.del", "sidebar.ring"]);

    for (const [name, value] of leaves) {
      if (nonRgbTokens.has(name)) continue;
      const match = value.match(/^rgb\(var\((--[a-z0-9-]+-rgb)\) \/ <alpha-value>\)$/);
      expect(match, `Token ${name} should use rgb(var(--*-rgb) / <alpha-value>), got: ${value}`).not.toBeNull();
      const varName = match?.[1];
      expect(varName).toBeDefined();
      if (!varName) continue;
      expect(() => resolveRgb(varName, lightRgb), `Light mode missing ${varName}`).not.toThrow();
      expect(() => resolveRgb(varName, darkRgb), `Dark mode missing ${varName}`).not.toThrow();
    }
  });

  it("compiles brand, surface, semantic, and custom opacity modifiers into real CSS rules", async () => {
    const classes = [
      "bg-brand/10",
      "bg-brand/5",
      "bg-brand/6",
      "hover:bg-brand/15",
      "border-brand/40",
      "ring-brand/20",
      "bg-brand-500/12",
      "border-brand-400/50",
      "bg-surface-2/60",
      "bg-err-bg/40",
      "bg-warn-bg/60",
      "bg-primary/10",
      "bg-white/12",
      "border-white/8",
    ];

    const result = await postcss([
      tailwindcss({
        ...tailwindConfig,
        content: [{ raw: classes.join(" "), extension: "html" }],
      }),
    ]).process("@tailwind utilities;", { from: undefined });

    const css = result.css;
    expect(css).toContain("rgb(var(--brand-rgb) / 0.1)");
    expect(css).toContain("rgb(var(--brand-rgb) / 0.05)");
    expect(css).toContain("rgb(var(--brand-rgb) / 0.06)");
    expect(css).toContain("rgb(var(--brand-rgb) / 0.15)");
    expect(css).toContain("rgb(var(--brand-rgb) / 0.4)");
    expect(css).toContain("rgb(var(--brand-rgb) / 0.2)");
    expect(css).toContain("rgb(var(--brand-500-rgb) / 0.12)");
    expect(css).toContain("rgb(var(--brand-400-rgb) / 0.5)");
    expect(css).toContain("rgb(var(--surface-2-rgb) / 0.6)");
    expect(css).toContain("rgb(var(--err-bg-rgb) / 0.4)");
    expect(css).toContain("rgb(var(--warn-bg-rgb) / 0.6)");
    expect(css).toContain("rgb(var(--primary-rgb) / 0.1)");
    expect(css).toContain("rgb(255 255 255 / 0.12)");
    expect(css).toContain("rgb(255 255 255 / 0.08)");
  });

  it("maintains WCAG AA (>= 4.5:1) contrast for dark-mode brand, terra, and solid button pairs", () => {
    const surface = resolveRgb("--surface-rgb", darkRgb);
    const surface3 = resolveRgb("--surface-3-rgb", darkRgb);
    const sage100 = resolveRgb("--sage-100-rgb", darkRgb);
    const terra50 = resolveRgb("--terra-50-rgb", darkRgb);
    const terra100 = resolveRgb("--terra-100-rgb", darkRgb);
    const brand = resolveRgb("--brand-rgb", darkRgb);
    const brand600 = resolveRgb("--brand-600-rgb", darkRgb);
    const brand500 = resolveRgb("--brand-500-rgb", darkRgb);
    const brand400 = resolveRgb("--brand-400-rgb", darkRgb);
    const brandSolid = resolveRgb("--brand-solid-rgb", darkRgb);
    const brandSolidHover = resolveRgb("--brand-solid-hover-rgb", darkRgb);
    const onBrand = resolveRgb("--on-brand-rgb", darkRgb);
    const terra600 = resolveRgb("--terra-600-rgb", darkRgb);
    const terraSolid = resolveRgb("--terra-solid-rgb", darkRgb);
    const terraSolidHover = resolveRgb("--terra-solid-hover-rgb", darkRgb);
    const lightBrandSolid = resolveRgb("--brand-solid-rgb", lightRgb);
    const lightOnBrand = resolveRgb("--on-brand-rgb", lightRgb);
    const lightTerraSolid = resolveRgb("--terra-solid-rgb", lightRgb);
    const lightTerraSolidHover = resolveRgb("--terra-solid-hover-rgb", lightRgb);
    const white: RGB = [255, 255, 255];

    const pairs: Array<[string, RGB, RGB]> = [
      ["dark --brand on --surface", brand, surface],
      ["dark --brand on bg-brand/10", brand, composite(brand, surface, 0.1)],
      ["dark --brand on bg-brand/15", brand, composite(brand, surface, 0.15)],
      ["dark --brand-600 on --surface", brand600, surface],
      ["dark --brand-600 on --surface-3 (inline code)", brand600, surface3],
      ["dark --brand-600 on --sage-100", brand600, sage100],
      ["dark --brand-500 on --surface", brand500, surface],
      ["dark --brand-500 on --sage-100", brand500, sage100],
      ["dark --brand-400 on --surface", brand400, surface],
      ["dark --terra-600 on --surface", terra600, surface],
      ["dark --terra-600 on --terra-50", terra600, terra50],
      ["dark --terra-600 on --terra-100", terra600, terra100],
      ["dark --on-brand on --brand-solid (checkbox/button)", onBrand, brandSolid],
      ["dark white on --brand-solid (switch thumb)", white, brandSolid],
      ["dark --on-brand on --brand-solid-hover", onBrand, brandSolidHover],
      ["dark white on --terra-solid (accent default)", white, terraSolid],
      ["dark white on --terra-solid-hover (accent hover)", white, terraSolidHover],
      ["light --on-brand on --brand-solid", lightOnBrand, lightBrandSolid],
      ["light white on --brand-solid (switch thumb)", white, lightBrandSolid],
      ["light white on --terra-solid (accent default)", white, lightTerraSolid],
      ["light white on --terra-solid-hover (accent hover)", white, lightTerraSolidHover],
    ];

    for (const [label, fg, bg] of pairs) {
      expect(contrastRatio(fg, bg), `${label} contrast must be >= 4.5:1`).toBeGreaterThanOrEqual(4.5);
    }
  });
});
