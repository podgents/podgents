import type React from "react";
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageToolbar } from "@/components/shell/AppShell";
import { Modal } from "@/components/ui/modal";
import { Drawer } from "@/components/ui/drawer";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { I18nProvider } from "@/lib/i18n";

/** Close button labels in dialogs and drawers come from i18n. */
function withI18n(node: React.ReactNode) {
  return <I18nProvider available={["zh-CN"]} preferred="zh-CN">{node}</I18nProvider>;
}

/**
 * Narrow-screen layout: the toolbar keeps search and actions on one row with
 * filters on their own row, and dialog/drawer titles and close buttons stay
 * outside the scrolling content area.
 */
describe("窄屏工具条", () => {
  it("搜索与操作同一行，筛选自成一行且可横向滚动", () => {
    render(
      <PageToolbar
        search={<Input aria-label="搜索" placeholder="搜索" />}
        filters={<Button>全部</Button>}
        actions={<Button variant="primary">新建</Button>}
      />,
    );

    const search = screen.getByLabelText("搜索");
    const create = screen.getByRole("button", { name: "新建" });
    const filter = screen.getByRole("button", { name: "全部" });
    const toolbar = document.querySelector("[data-page-toolbar]") as HTMLElement;
    const actionRow = document.querySelector("[data-page-toolbar-actions]") as HTMLElement;
    const filterRow = document.querySelector("[data-page-toolbar-filters]") as HTMLElement;

    // Search and actions live in the toolbar's first level; filters are not in the same container.
    expect(toolbar.contains(actionRow)).toBe(true);
    expect(actionRow.contains(create)).toBe(true);
    expect(actionRow.contains(search)).toBe(false);
    expect(actionRow.contains(filter)).toBe(false);

    // Filters occupy a full-width row that scrolls horizontally on narrow screens.
    expect(filterRow.contains(filter)).toBe(true);
    expect(filterRow.className).toContain("w-full");
    expect(filterRow.className).toContain("overflow-x-auto");
    expect(filterRow.className).toContain("desk:w-auto");
  });

  it("没有搜索时筛选仍独占一行，操作单独靠右", () => {
    render(<PageToolbar filters={<Button>全部</Button>} actions={<Button>导出</Button>} />);
    const filterRow = document.querySelector("[data-page-toolbar-filters]") as HTMLElement;
    const actionRow = document.querySelector("[data-page-toolbar-actions]") as HTMLElement;
    expect(filterRow.contains(screen.getByRole("button", { name: "全部" }))).toBe(true);
    expect(actionRow.contains(screen.getByRole("button", { name: "导出" }))).toBe(true);
    expect(filterRow.contains(screen.getByRole("button", { name: "导出" }))).toBe(false);
  });
});

describe("固定层", () => {
  it("底部抽屉只让内容区滚动，标题与关闭按钮留在外面", async () => {
    render(
      withI18n(
        <Drawer open onClose={() => undefined} title="详情">
          <div style={{ height: 1200 }}>内容</div>
        </Drawer>,
      ),
    );

    const title = await screen.findByText("详情");
    const scroller = document.querySelector("[data-slot='sheet-content'] .overflow-y-auto") as HTMLElement;

    expect(scroller).not.toBeNull();
    expect(scroller.className).toContain("flex-1");
    expect(scroller.contains(title)).toBe(false);
    expect(scroller.contains(screen.getByRole("button", { name: "关闭" }))).toBe(false);
    expect(scroller.contains(screen.getByText("内容"))).toBe(true);
  });

  it("弹窗的标题与底部动作不在正文滚动区里", async () => {
    render(
      withI18n(
        <Modal open onClose={() => undefined} title="新建 Agent" footer={<Button>创建</Button>}>
          <div style={{ height: 1200 }}>表单</div>
        </Modal>,
      ),
    );

    const content = await screen.findByText("新建 Agent");
    const scrollArea = content.closest("[data-slot='dialog-content']")?.querySelector(".overflow-y-auto") as HTMLElement;

    expect(scrollArea).not.toBeNull();
    expect(scrollArea.contains(content)).toBe(false);
    expect(scrollArea.contains(screen.getByRole("button", { name: "创建" }))).toBe(false);
    expect(scrollArea.contains(screen.getByText("表单"))).toBe(true);
  });
});
