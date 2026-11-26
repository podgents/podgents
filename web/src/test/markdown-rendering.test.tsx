import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { MessageBody } from "@/components/topics/MessageBody";
import { Markdown } from "@/components/topics/Markdown";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Markdown rendering: tables, strikethrough, task lists, headings and nested
 * lists render correctly with react-markdown + remark-gfm; code blocks use
 * PodGents's dark code surface, `@mentions` appear only where expected, and raw
 * HTML is not executed.
 */

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

function body(source: string, mentionNames?: string[]) {
  return render(wrap(<MessageBody body={source} bodyFormat="markdown" mentionNames={mentionNames} />));
}

describe("GFM 渲染", () => {
  it("表格按表格渲染，不再是竖线文本", () => {
    const { container } = body("| 项 | 状态 |\n| --- | --- |\n| 构建 | 通过 |\n| 发布 | 卡住 |");
    const table = container.querySelector("table");
    expect(table).not.toBeNull();
    expect([...container.querySelectorAll("th")].map((th) => th.textContent)).toEqual(["项", "状态"]);
    expect([...container.querySelectorAll("tbody tr")].map((row) => row.textContent)).toEqual(
      expect.arrayContaining(["构建通过", "发布卡住"]),
    );
    // Wide tables are wrapped in a horizontally scrollable container.
    expect(container.querySelector(".md-table")).not.toBeNull();
  });

  it("标题、删除线与任务清单各有对应元素", () => {
    const { container } = body("## 结论\n\n- [x] 已复现\n- [ ] 待确认\n\n~~旧口径~~");
    expect(container.querySelector("h2")?.textContent).toBe("结论");
    const boxes = container.querySelectorAll('input[type="checkbox"]');
    expect(boxes).toHaveLength(2);
    expect((boxes[0] as HTMLInputElement).checked).toBe(true);
    expect(container.querySelector("del")?.textContent).toBe("旧口径");
  });

  it("嵌套列表与段落顺序保持", () => {
    const { container } = body("1. 第一步\n   - 子项 A\n   - 子项 B\n2. 第二步");
    expect(container.querySelectorAll("ol > li")).toHaveLength(2);
    expect([...container.querySelectorAll("ol ol > li, ol ul > li")].map((li) => li.textContent)).toEqual(["子项 A", "子项 B"]);
  });

  it("围栏代码块走 PodGents 的深色代码块并识别 diff", () => {
    const { container } = body("```diff\n+ 新增一行\n- 删掉一行\n```");
    const block = container.querySelector('[data-slot="code-block"]');
    expect(block).not.toBeNull();
    expect(block?.querySelector('[data-slot="code-block-title"]')?.textContent).toContain("diff");
    expect(container.querySelectorAll('[data-slot="code-block-line"][data-variant="added"]')).toHaveLength(1);
    expect(container.querySelectorAll('[data-slot="code-block-line"][data-variant="removed"]')).toHaveLength(1);
  });

  it("链接在新窗口打开且带 noopener", () => {
    const { container } = body("见 [发布手册](https://example.com/docs)");
    const link = container.querySelector("a");
    expect(link?.getAttribute("href")).toBe("https://example.com/docs");
    expect(link?.getAttribute("target")).toBe("_blank");
    expect(link?.getAttribute("rel")).toBe("noreferrer noopener");
  });
});

describe("提及与安全", () => {
  it("@提及渲染为标记，代码里的 @ 不动", () => {
    const { container } = body("请 @pi 看一下，配置写在 `@bot` 这个字段上。");
    const mentions = container.querySelectorAll(".mention");
    expect([...mentions].map((node) => node.textContent)).toEqual(["@pi"]);
    // @bot inside inline code stays text and is not turned into a mention.
    expect(container.querySelector("code")?.textContent).toBe("@bot");
    expect(container.querySelector("code .mention")).toBeNull();
  });

  it("名字里有空格时整段高亮，不被空格截断", () => {
    const { container } = body("请 @Static Reviewer 和 @Pi 看一下。", ["Static Reviewer", "Pi"]);
    const mentions = container.querySelectorAll(".mention");
    expect([...mentions].map((node) => node.textContent)).toEqual(["@Static Reviewer", "@Pi"]);
  });

  it("较长的名字优先，短名字不会截走前缀", () => {
    const { container } = body("请 @后端开发 确认。", ["开发", "后端开发"]);
    expect([...container.querySelectorAll(".mention")].map((node) => node.textContent)).toEqual(["@后端开发"]);
  });

  it("原始 HTML 不执行，只作为文本显示", () => {
    const { container } = body("<img src=x onerror=alert(1)>\n\n<b>粗</b>");
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container.textContent).toContain("<img src=x onerror=alert(1)>");
  });

  it("javascript: 链接不会成为可点地址", () => {
    const { container } = body("[点我](javascript:alert(1))");
    const link = container.querySelector("a");
    expect(link?.getAttribute("href") ?? "").not.toContain("javascript:");
  });
});

describe("消息里的换行", () => {
  it("单回车就是换行，两行不会并成一句", () => {
    const { container } = body("第一行\n第二行");
    const paragraph = container.querySelector(".md p");
    expect(paragraph?.textContent?.replace(/\s/g, "")).toBe("第一行第二行");
    expect(paragraph?.querySelector("br")).not.toBeNull();
  });

  it("代码与两空格硬换行保持原样", () => {
    const { container } = body("第一行  \n第二行\n\n`inline`\n\n```\n一\n二\n```");
    expect(container.querySelector(".md p")?.querySelectorAll("br")).toHaveLength(1);
    expect(container.querySelector("code br")).toBeNull();
    expect([...container.querySelectorAll(".md p code")].map((code) => code.textContent)).toContain("inline");
  });

  it("文档预览仍按 Markdown 软换行渲染", () => {
    const { container } = render(wrap(<Markdown source={"第一行\n第二行"} variant="doc" />));
    expect(container.querySelector("br")).toBeNull();
  });
});

describe("Markdown 附件按文档渲染", () => {
  it("doc 变体保留标题层级与段落", () => {
    const { container } = render(wrap(<Markdown source={"# 发布清单\n\n## 步骤\n\n1. 构建镜像\n2. 推送到 registry"} variant="doc" />));
    expect(container.querySelector(".md-doc")).not.toBeNull();
    expect(screen.getByRole("heading", { level: 1, name: "发布清单" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "步骤" })).toBeInTheDocument();
    expect([...container.querySelectorAll("ol > li")].map((li) => li.textContent)).toEqual(["构建镜像", "推送到 registry"]);
  });
});
