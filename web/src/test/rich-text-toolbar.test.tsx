import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";

import { MessageBody } from "@/components/topics/MessageBody";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { I18nProvider } from "@/lib/i18n";
import { applyRichTextAction } from "@/lib/richText";
import { editorOf, editorText, setEditorText } from "./editor";

/**
 * Rich text input:
 * - Toolbar only modifies Markdown markers around the selection; the value remains plain text (server contract unchanged).
 * - Input is taller by default; the expanded editor can swap content with the inline editor.
 * - Rendered body recognizes italic and quote syntax written by the toolbar.
 */

function wrap(children: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      {children}
    </I18nProvider>
  );
}

describe("工具条的文本改写", () => {
  it("加粗：选中文本后包上标记，再点一次拆掉", () => {
    const first = applyRichTextAction("结果很重要", { start: 0, end: 2 }, "bold");
    expect(first.value).toBe("**结果**很重要");
    expect([first.start, first.end]).toEqual([2, 4]);

    const second = applyRichTextAction(first.value, { start: first.start, end: first.end }, "bold");
    expect(second.value).toBe("结果很重要");
    expect([second.start, second.end]).toEqual([0, 2]);
  });

  it("斜体用下划线，避免和代码里的星号冲突", () => {
    expect(applyRichTextAction("先看这里", { start: 0, end: 2 }, "italic").value).toBe("_先看_这里");
  });

  it("行内代码与代码块各写各的", () => {
    expect(applyRichTextAction("go test", { start: 0, end: 7 }, "code").value).toBe("`go test`");
    expect(applyRichTextAction("x := 1", { start: 0, end: 6 }, "codeBlock").value).toBe("```\nx := 1\n```");
  });

  it("列表与引用按行加前缀，整块已加过时再点一次取消", () => {
    const bullet = applyRichTextAction("一\n二", { start: 0, end: 3 }, "bullet");
    expect(bullet.value).toBe("- 一\n- 二");
    expect(applyRichTextAction(bullet.value, { start: bullet.start, end: bullet.end }, "bullet").value).toBe("一\n二");

    expect(applyRichTextAction("一\n二", { start: 0, end: 3 }, "ordered").value).toBe("1. 一\n2. 二");
    expect(applyRichTextAction("一\n二", { start: 0, end: 3 }, "quote").value).toBe("> 一\n> 二");
  });

  it("列表切换不叠加前缀", () => {
    expect(applyRichTextAction("- 一", { start: 0, end: 3 }, "ordered").value).toBe("1. 一");
  });

  it("链接把光标放到地址上，直接输入即可替换", () => {
    const edit = applyRichTextAction("看文档", { start: 0, end: 3 }, "link");
    expect(edit.value).toBe("[看文档](https://)");
    expect(edit.value.slice(edit.start, edit.end)).toBe("https://");
  });
});

describe("正文渲染看懂工具条写的格式", () => {
  it("斜体与引用各有对应元素", () => {
    const { container } = render(<MessageBody body={"这里 _要强调_ 一句"} bodyFormat="markdown" />);
    expect(container.querySelector("em")?.textContent).toBe("要强调");

    const quote = render(<MessageBody body={"> 先确认口径\n> 再动手"} bodyFormat="markdown" />);
    expect(quote.container.querySelector("blockquote")?.textContent).toContain("先确认口径");
    expect(quote.container.querySelector("blockquote")?.textContent).toContain("再动手");
  });

  it("下划线命名的标识不会被当成斜体", () => {
    const { container } = render(<MessageBody body="log_follow_heartbeat 仍是死配置" bodyFormat="markdown" />);
    expect(container.querySelector("em")).toBeNull();
    expect(container.textContent?.trim()).toBe("log_follow_heartbeat 仍是死配置");
  });
});

function Harness({ initial = "" }: { initial?: string }) {
  const [value, setValue] = useState(initial);
  return (
    <RichTextInput value={value} onChange={setValue} rows={4} ariaLabel="正文" />
  );
}

describe("富文本输入组件", () => {
  it("默认给正文工具条与放大编辑，不再单设预览开关", () => {
    render(wrap(<Harness />));
    for (const label of ["粗体", "斜体", "行内代码", "代码块", "无序列表", "有序列表", "引用", "链接"]) {
      expect(screen.getByLabelText(label)).toBeInTheDocument();
    }
    expect(screen.getByLabelText("放大编辑")).toBeInTheDocument();
    expect(screen.queryByLabelText("预览")).toBeNull();
  });

  it("点工具条改写输入框里的值，正文就地渲染", () => {
    render(wrap(<Harness initial="结论" />));
    const editor = screen.getByLabelText("正文");
    act(() => {
      const view = editorOf(editor);
      view.dispatch({ selection: { anchor: 0, head: view.state.doc.length } });
    });
    fireEvent.click(screen.getByLabelText("粗体"));
    expect(editorText(editor)).toBe("**结论**");
  });

  it("放大编辑里改完点完成才写回", () => {
    const onChange = vi.fn();
    render(wrap(<RichTextInput value="短内容" onChange={onChange} ariaLabel="正文" />));
    fireEvent.click(screen.getByRole("button", { name: "放大编辑" }));

    const big = screen.getByRole("textbox", { name: "放大编辑" });
    expect(editorText(big)).toBe("短内容");
    setEditorText(big, "展开写的长内容");
    expect(onChange).not.toHaveBeenCalled();

    fireEvent.click(screen.getByText("完成"));
    expect(onChange).toHaveBeenCalledWith("展开写的长内容");
  });

  it("等宽内容只保留放大，不给格式工具条", () => {
    render(wrap(<RichTextInput value="kubeconfig" onChange={() => {}} plain ariaLabel="配置" />));
    expect(screen.getByLabelText("放大编辑")).toBeInTheDocument();
    expect(screen.queryByLabelText("粗体")).toBeNull();
  });
});
