import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";

/**
 * When a container already shows focus, inner inputs must not add another `--ring`.
 *
 * Global `:focus-visible { box-shadow: var(--ring) }` draws a 3px glow on every focused element.
 * `.search-box` (topic search, in-conversation message search) and the topic composer frame
 * already use the brand color for their border under `:focus-within`; drawing another ring on the
 * inner input/textarea creates the ugly inner border seen in the screenshot. jsdom does not load
 * stylesheets or computed styles, so these declarations are asserted directly.
 */
const css = readFileSync(resolve(process.cwd(), "src/styles/conversation.css"), "utf8");
const inputGroupSource = readFileSync(resolve(process.cwd(), "src/components/ui/input-group.tsx"), "utf8");

function ruleBody(selector: string): string {
  const start = css.indexOf(`${selector} {`);
  expect(start, `${selector} 应存在于 conversation.css`).toBeGreaterThan(-1);
  const end = css.indexOf("}", start);
  return css.slice(start, end);
}

describe("输入框聚焦样式", () => {
  it("搜索胶囊内部的 input 不再自己画 --ring", () => {
    const body = ruleBody(".search-box input");
    expect(body).toContain("box-shadow: none");
    expect(body).toContain("outline: none");
  });

  it("输入区卡片内部的 textarea 不再自己画 --ring", () => {
    // The composer now uses InputGroup + InputGroupTextarea: the outer frame owns the focus border,
    // and the inner textarea explicitly removes its own shadow.
    expect(inputGroupSource).toContain("focus-within:border-brand-400");
    // `shadow-ring` is a custom shadow value, so tailwind-merge does not treat it as conflicting
    // with `shadow-none`; `important` is required or the global `:focus-visible` --ring returns.
    expect(inputGroupSource).toContain("focus-visible:!shadow-none");
  });

  it("输入区正文（Markdown 编辑器）也不自己画 --ring", () => {
    // The body is a CodeMirror document; CodeMirror's own focus outline would draw the extra
    // rectangular inner border from the screenshot, so focus stays on the outer frame.
    const editorSource = readFileSync(resolve(process.cwd(), "src/components/ui/markdown-editor.tsx"), "utf8");
    expect(editorSource).toContain('"&.cm-focused": { outline: "none" }');
  });
});

