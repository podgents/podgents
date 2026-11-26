import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";

/**
 * Radix focuses triggers on mousedown, and it focuses the first control when a dialog opens;
 * the browser reports both as :focus-visible and the horizontal scroll container clips the outer
 * ring. Track focus origin and use an inset ring so only keyboard focus draws an unclipped ring.
 */
function renderTabs() {
  return render(
    <Tabs defaultValue="machines">
      <TabsList aria-label="基础设施">
        <TabsTrigger value="machines">机器</TabsTrigger>
        <TabsTrigger value="nodes">节点</TabsTrigger>
      </TabsList>
    </Tabs>,
  );
}

const tokens = readFileSync(resolve(process.cwd(), "src/styles/tokens.css"), "utf8");

describe("标签栏焦点环", () => {
  it("指针点击（mousedown 里脚本聚焦）不画焦点环", () => {
    renderTabs();
    const nodes = screen.getByRole("tab", { name: "节点" });

    // Radix calls focus() on mousedown before the browser dispatches click.
    fireEvent.pointerDown(document.body);
    fireEvent.mouseDown(nodes, { button: 0 });
    fireEvent.click(nodes);

    expect(document.activeElement).toBe(nodes);
    expect(nodes.dataset.focusOrigin).toBe("pointer");
  });

  it("打开弹窗时的脚本聚焦不画焦点环", () => {
    // A dialog focuses its first control after the click that opened it, without any mousedown on the tab.
    fireEvent.pointerDown(document.body);
    renderTabs();
    const machines = screen.getByRole("tab", { name: "机器" });

    fireEvent.focus(machines);

    expect(machines.dataset.focusOrigin).toBe("pointer");
  });

  it("键盘聚焦仍然保留焦点环，并标明来源", () => {
    renderTabs();
    const machines = screen.getByRole("tab", { name: "机器" });
    fireEvent.keyDown(document.body, { key: "Tab" });
    fireEvent.focus(machines);

    expect(machines.dataset.focusOrigin).toBe("keyboard");
    expect(machines.className).toContain("data-[focus-origin=keyboard]:shadow-ring-inset");
  });

  it("离开标签后不留下聚焦来源，下一次聚焦重新判定", () => {
    renderTabs();
    const machines = screen.getByRole("tab", { name: "机器" });
    const nodes = screen.getByRole("tab", { name: "节点" });

    fireEvent.pointerDown(document.body);
    fireEvent.mouseDown(machines, { button: 0 });
    expect(machines.dataset.focusOrigin).toBe("pointer");
    fireEvent.blur(machines);
    expect(machines.dataset.focusOrigin).toBeUndefined();

    fireEvent.keyDown(document.body, { key: "ArrowRight" });
    fireEvent.focus(nodes);
    expect(nodes.dataset.focusOrigin).toBe("keyboard");
  });

  it("焦点环用内阴影令牌，避免被横向滚动容器裁成两条竖边", () => {
    renderTabs();
    const machines = screen.getByRole("tab", { name: "机器" });

    // The outer ring is no longer used because overflow clips it.
    expect(machines.className).not.toContain("focus-visible:shadow-ring");
    // Both light and dark themes define --ring-inset as an inset shadow.
    expect(tokens.match(/--ring-inset: inset 0 0 0 2px/g)?.length).toBe(2);
  });
});
