import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageScaffold, PageToolbar } from "@/components/shell/AppShell";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";

/**
 * The page has no large title or description; the header contains only a toolbar,
 * with filters on the left and actions on the right. This locks the structure and order:
 * filters come before actions, actions align right, and the toolbar stays in the fixed
 * header rather than scrolling with content; narrow-screen wrapping does not push
 * actions between filters.
 */
describe("页面工具条", () => {
  it("左侧是筛选、右侧是操作，顺序不会被内容打乱", () => {
    render(
      <PageToolbar
        filters={<Input aria-label="搜索" placeholder="搜索" />}
        actions={<Button variant="primary">新建</Button>}
      />,
    );

    const search = screen.getByLabelText("搜索");
    const create = screen.getByRole("button", { name: "新建" });
    expect(search.compareDocumentPosition(create) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    const toolbar = search.closest("div")?.parentElement as HTMLElement;
    const actionRow = create.parentElement as HTMLElement;
    expect(toolbar.contains(actionRow)).toBe(true);
    expect(actionRow.className).toContain("ml-auto");
    expect(actionRow.className).toContain("flex-wrap");
    expect(actionRow.className).toContain("max-w-full");
  });

  it("没有筛选时操作仍然靠右；没有操作时不渲染空的操作区", () => {
    const { rerender } = render(<PageToolbar actions={<Button>新建</Button>} />);
    expect((screen.getByRole("button", { name: "新建" }).parentElement as HTMLElement).className).toContain("ml-auto");

    rerender(<PageToolbar filters={<Input aria-label="搜索" />} />);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByLabelText("搜索")).toBeInTheDocument();
  });

  it("工具条在固定页头里，不落在滚动容器内", () => {
    const { container } = render(
      <PageScaffold header={<PageToolbar filters={<Input aria-label="搜索" />} actions={<Button>新建</Button>} />}>
        <p>content</p>
      </PageScaffold>,
    );

    const scroll = container.querySelector("[data-page-scroll]") as HTMLElement;
    expect(scroll.contains(screen.getByLabelText("搜索"))).toBe(false);
    expect(scroll.contains(screen.getByRole("button", { name: "新建" }))).toBe(false);
    expect(scroll.contains(screen.getByText("content"))).toBe(true);
  });
});
