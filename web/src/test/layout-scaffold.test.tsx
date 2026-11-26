import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageScaffold } from "@/components/shell/AppShell";

/**
 * Page scaffold: header and tabs stay outside the scroll container; only content scrolls.
 * Only structural and reset behavior is asserted here; scroll and tab transitions are verified in a real browser.
 */
function Harness({ resetKey }: { resetKey: string }) {
  return (
    <PageScaffold
      wide
      resetKey={resetKey}
      header={<h1>checkout-api</h1>}
      tabs={
        <div role="tablist">
          <button type="button" role="tab" aria-selected="true">
            Overview
          </button>
        </div>
      }
    >
      <p>content</p>
      <div style={{ height: 2000 }} />
    </PageScaffold>
  );
}

describe("页面骨架", () => {
  it("页头与页签不落在滚动容器内", () => {
    const { container } = render(<Harness resetKey="overview" />);
    const scroll = container.querySelector("[data-page-scroll]");
    expect(scroll).not.toBeNull();

    expect(scroll?.contains(screen.getByRole("heading", { name: "checkout-api" }))).toBe(false);
    expect(scroll?.contains(screen.getByRole("tablist"))).toBe(false);
    expect(scroll?.contains(screen.getByText("content"))).toBe(true);
  });

  it("resetKey 变化把内容区滚回顶部，页头保持同一个节点", () => {
    const { container, rerender } = render(<Harness resetKey="overview" />);
    const scroll = container.querySelector("[data-page-scroll]") as HTMLDivElement;
    const header = screen.getByRole("heading", { name: "checkout-api" });

    scroll.scrollTop = 120;
    expect(scroll.scrollTop).toBe(120);

    rerender(<Harness resetKey="versions" />);
    expect(scroll.scrollTop).toBe(0);
    expect(screen.getByRole("heading", { name: "checkout-api" })).toBe(header);
  });

  it("没有页头时不额外占用固定区", () => {
    const { container } = render(
      <PageScaffold>
        <p>only content</p>
      </PageScaffold>,
    );
    expect(container.querySelector("[data-page-scaffold] > div")?.hasAttribute("data-page-scroll")).toBe(true);
  });
});

