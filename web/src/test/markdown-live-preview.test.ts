import { describe, expect, it } from "vitest";
import { EditorState } from "@codemirror/state";
import { EditorView } from "@codemirror/view";
import { markdown } from "@codemirror/lang-markdown";
import { GFM } from "@lezer/markdown";

import { markdownLivePreview } from "@/lib/markdownLivePreview";

/**
 * Live preview: the document stays Markdown, the drawing hides syntax marks and styles the
 * content; a mark returns to source as soon as the caret touches it, so backspace never
 * deletes an invisible character.
 */
function mount(doc: string, cursor = 0) {
  const host = document.createElement("div");
  document.body.append(host);
  const view = new EditorView({
    state: EditorState.create({
      doc,
      selection: { anchor: cursor },
      extensions: [markdown({ extensions: [GFM] }), markdownLivePreview()],
    }),
    parent: host,
  });
  const content = host.querySelector(".cm-content") as HTMLElement;
  return { view, host, content, rendered: () => content.textContent ?? "" };
}

describe("Markdown 实时预览", () => {
  it("标题、强调、行内代码与链接只显示内容", () => {
    const { view, content, rendered } = mount("# 排查结论\n\n这是 **粗体**、_斜体_、`inline` 和 [文档](https://example.com)。");
    expect(content.querySelector(".live-md-h1")).not.toBeNull();
    expect(content.querySelector(".live-md-strong")?.textContent).toBe("粗体");
    expect(content.querySelector(".live-md-em")?.textContent).toBe("斜体");
    expect(content.querySelector(".live-md-code")?.textContent).toBe("inline");
    expect(content.querySelector(".live-md-link")?.textContent).toBe("文档");
    expect(rendered()).not.toContain("#");
    expect(rendered()).not.toContain("**");
    expect(rendered()).not.toContain("https://");
    // The document itself is unchanged: sending still carries the Markdown source.
    expect(view.state.doc.toString()).toContain("**粗体**");
    view.destroy();
  });

  it("光标贴着标记时显示原文，离开后恢复渲染", () => {
    const doc = "结论 **重要** 收尾";
    const { view, rendered } = mount(doc, doc.indexOf(" 收尾"));
    expect(rendered()).toContain("**");
    view.dispatch({ selection: { anchor: doc.length } });
    expect(rendered()).not.toContain("**");
    view.destroy();
  });

  it("列表、任务项与引用画成结构", () => {
    const { view, content, rendered } = mount("- 一\n- [x] 二\n\n> 引用");
    expect(rendered()).toContain("•");
    expect(content.querySelector(".live-md-check-on")).not.toBeNull();
    expect(content.querySelectorAll(".live-md-quote")).toHaveLength(1);
    expect(rendered()).not.toContain("[x]");
    expect(rendered()).not.toContain(">");
    view.destroy();
  });

  it("代码围栏与分隔线不占一行，代码行保持背景", () => {
    const { view, content, rendered } = mount("前\n\n```go\nfmt.Println(1)\n```\n\n---\n\n后");
    expect(content.querySelector(".live-md-code-line")?.textContent).toBe('fmt.Println(1)');
    expect(rendered()).not.toContain("```");
    expect(rendered()).not.toContain("---");
    expect(content.querySelector(".live-md-rule")).not.toBeNull();
    view.destroy();
  });

  it("附件引用原样保留，交给输入区的附件组件渲染", () => {
    const doc = "看下 ![shot.png](attachment:file-1)";
    const { view, rendered } = mount(doc, doc.length);
    expect(rendered()).toContain("![shot.png](attachment:file-1)");
    view.destroy();
  });
});
