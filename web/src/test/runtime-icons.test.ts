import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

import { MONOCHROME_LOGOS, RUNTIME_LOGOS } from "@/components/brand/RuntimeLogo";
import { AGENT_TOOLS } from "@/lib/catalog";

/**
 * Execution tool icons are standalone files loaded via <img> or CSS mask:
 * - SVGs need a valid document and xmlns, or the browser shows a broken image (as when JSX is written to disk).
 * - Monochrome glyphs (currentColor/pure black) cannot use <img>, since they render black and invisible in dark themes.
 */

const RUNTIME_DIR = resolve(process.cwd(), "public/runtimes") + "/";

const read = (assetPath: string) => readFileSync(`${RUNTIME_DIR}${assetPath.replace("/runtimes/", "")}`, "utf8");

describe("执行工具图标", () => {
  it("每个工具都有可读取的图标文件", () => {
    for (const tool of AGENT_TOOLS) {
      const asset = RUNTIME_LOGOS[tool];
      expect(asset, `${tool} 缺少图标映射`).toBeTruthy();
      expect(existsSync(`${RUNTIME_DIR}${asset!.replace("/runtimes/", "")}`), `${tool} 的图标文件不存在`).toBe(true);
    }
    expect(existsSync(`${RUNTIME_DIR}runtime.svg`)).toBe(true);
  });

  it("SVG 是合法文档并自带 xmlns，能作为图片单独加载", () => {
    for (const tool of AGENT_TOOLS) {
      const asset = RUNTIME_LOGOS[tool]!;
      if (!asset.endsWith(".svg")) continue;
      const source = read(asset);
      const doc = new DOMParser().parseFromString(source, "image/svg+xml");
      expect(doc.querySelector("parsererror"), `${asset} 不是合法 SVG`).toBeNull();
      expect(doc.documentElement.getAttribute("xmlns"), `${asset} 缺少 xmlns`).toBe("http://www.w3.org/2000/svg");
    }
  });

  it("单色字形只出现在用 mask 渲染的工具上", () => {
    for (const tool of AGENT_TOOLS) {
      const asset = RUNTIME_LOGOS[tool]!;
      if (!asset.endsWith(".svg")) continue;
      const usesCurrentColor = /(fill|stroke)="currentColor"/.test(read(asset));
      expect(usesCurrentColor, `${tool} 的单色字形需要在 MONOCHROME_LOGOS 里`).toBe(MONOCHROME_LOGOS.has(tool));
    }
  });
});
