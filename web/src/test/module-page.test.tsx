import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import {
  DetailHeader,
  ModuleCard,
  ModuleCreateCard,
  ModulePage,
  SectionCard,
} from "@/components/shell/ModulePage";

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider>{node}</I18nProvider>
    </PreferencesProvider>,
  );
}

/**
 * Shared module skeleton: every module list renders through the same page frame, the same card
 * anatomy and the same state views, so the assertions here cover all five modules at once.
 */
describe("模块骨架", () => {
  it("卡片整块可点，标识、事实与页脚按同一结构排列", () => {
    wrap(
      <ModuleCard
        href="#/agents/a1"
        label="打开「阿岩」"
        media={<span>mark</span>}
        title="阿岩"
        subtitle="服务端接口与数据迁移"
        meta={<span>studio-01</span>}
        footer={<span>本周 12 次运行</span>}
      />,
    );

    const card = screen.getByRole("link", { name: "打开「阿岩」" });
    expect(card).toHaveAttribute("href", "#/agents/a1");
    expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy();
    expect(screen.getByText("服务端接口与数据迁移")).toBeTruthy();
    expect(screen.getByText("studio-01")).toBeTruthy();
    expect(screen.getByText("本周 12 次运行")).toBeTruthy();
  });

  it("卡片内含自己的链接时，整块链接让位于内部链接", () => {
    wrap(
      <ModuleCard href="#/projects/p1" label="打开项目" overlay title="结算中心" media={<span>mark</span>}>
        <a href="#/topics/t1">沙箱对账差异定位</a>
      </ModuleCard>,
    );

    const card = screen.getByRole("link", { name: "打开项目" });
    expect(card.className).toContain("absolute");
    expect(screen.getByRole("link", { name: "沙箱对账差异定位" })).toHaveAttribute("href", "#/topics/t1");
  });

  it("有记录时渲染卡片网格与新建格，没有记录时只给一个空状态", () => {
    const create = vi.fn();
    const { rerender } = wrap(
      <ModulePage
        loading={false}
        total={1}
        visible={1}
        empty={{ title: "还没有 Agent", body: "先建一个" }}
        create={<ModuleCreateCard title="再添一块拼片" action="新建 Agent" onClick={create} />}
      >
        <ModuleCard href="#/agents/a1" label="阿岩" title="阿岩" media={<span>mark</span>} />
      </ModulePage>,
    );

    expect(screen.getByRole("link", { name: "阿岩" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /新建 Agent/ }));
    expect(create).toHaveBeenCalled();

    rerender(
      <PreferencesProvider>
        <I18nProvider>
          <ModulePage
            loading={false}
            total={0}
            visible={0}
            empty={{ title: "还没有 Agent", body: "先建一个" }}
          >
            <span>never</span>
          </ModulePage>
        </I18nProvider>
      </PreferencesProvider>,
    );

    expect(screen.getByText("还没有 Agent")).toBeTruthy();
    expect(screen.queryByText("never")).toBeNull();
  });

  it("列表模式把同一张卡片压成一行，并保留排序入口", () => {
    window.localStorage.clear();
    wrap(
      <ModulePage
        loading={false}
        total={1}
        visible={1}
        moduleKey="test-view"
        sort={{
          value: "updated",
          onChange: () => undefined,
          label: "排序",
          options: [
            { value: "updated", label: "最近更新" },
            { value: "name", label: "名称" },
          ],
        }}
        empty={{ title: "还没有 Agent" }}
      >
        <ModuleCard href="#/agents/a1" label="阿岩" title="阿岩" subtitle="服务端" meta={<span>studio-01</span>} media={<span>mark</span>} />
      </ModulePage>,
    );

    expect(screen.getByRole("combobox", { name: "排序" })).toBeTruthy();
    fireEvent.click(screen.getByText("List").closest("button")!);

    expect(document.querySelector("[data-module-list]")).toBeTruthy();
    expect(document.querySelector("[data-module-row]")).toBeTruthy();
    expect(screen.getByRole("link", { name: "阿岩" })).toHaveAttribute("href", "#/agents/a1");
    expect(screen.getByText("服务端")).toBeTruthy();
    expect(window.localStorage.getItem("podgents.module.view.test-view")).toBe("list");
  });

  it("卡片与列表两种模式都保留控制台内嵌托盘与底部快捷操作按钮", () => {
    window.localStorage.clear();
    const onAction = vi.fn();
    const onEdit = vi.fn();
    wrap(
      <ModulePage
        loading={false}
        total={1}
        visible={1}
        moduleKey="test-unified-card"
        empty={{ title: "空" }}
      >
        <ModuleCard
          href="#/agents/a1"
          label="打开阿岩"
          media={<span>mark</span>}
          title="阿岩"
          subtitle="服务端接口"
          meta={<span>studio-01</span>}
          actions={<button type="button" onClick={onEdit}>快捷编辑</button>}
          footer={<span>12 次运行</span>}
          footerActions={<button type="button" className="console-action-pill" onClick={onAction}>立即对话</button>}
        />
      </ModulePage>,
    );

    const card = screen.getByRole("link", { name: "打开阿岩" });
    expect(card.closest(".console-widget-card")).toBeTruthy();
    expect(document.querySelector(".console-inset-tile")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "立即对话" }));
    fireEvent.click(screen.getByRole("button", { name: "快捷编辑" }));
    expect(onAction).toHaveBeenCalledTimes(1);
    expect(onEdit).toHaveBeenCalledTimes(1);

    // Switch to list mode and verify inline actions remain interactive on the row.
    fireEvent.click(screen.getByText("List").closest("button")!);
    expect(document.querySelector("[data-module-row]")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "立即对话" }));
    fireEvent.click(screen.getByRole("button", { name: "快捷编辑" }));
    expect(onAction).toHaveBeenCalledTimes(2);
    expect(onEdit).toHaveBeenCalledTimes(2);
  });

  it("筛选后没有结果时不冒充空空间", () => {
    wrap(
      <ModulePage
        loading={false}
        total={3}
        visible={0}
        empty={{ title: "还没有 Agent" }}
        noMatch={{ title: "没有匹配的 Agent", action: <button type="button">清除筛选</button> }}
      >
        <ModuleCard href="#/agents/a1" label="阿岩" title="阿岩" media={<span>mark</span>} />
      </ModulePage>,
    );

    expect(screen.getByText("没有匹配的 Agent")).toBeTruthy();
    expect(screen.queryByText("还没有 Agent")).toBeNull();
  });

  it("详情头把标识、动作、页脚与页签放进同一张卡", () => {
    wrap(
      <DetailHeader
        media={<span>mark</span>}
        title="结算中心 2.0"
        subtitle="统一收银、退款与对账。"
        actions={<button type="button">编辑</button>}
        footer={<span>2 小时前更新</span>}
        tabs={<div role="tablist">概览</div>}
      />,
    );

    expect(screen.getByRole("heading", { level: 1, name: "结算中心 2.0" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "编辑" })).toBeTruthy();
    expect(screen.getByText("2 小时前更新")).toBeTruthy();
    expect(screen.getByRole("tablist")).toBeTruthy();
  });

  it("区块卡片把标题、数量与动作放在同一行", () => {
    wrap(
      <SectionCard title="最近任务" count={4} action={<button type="button">更多</button>}>
        <p>row</p>
      </SectionCard>,
    );

    expect(screen.getByRole("heading", { level: 2, name: "最近任务" })).toBeTruthy();
    expect(screen.getByText("4")).toBeTruthy();
    expect(screen.getByRole("button", { name: "更多" })).toBeTruthy();
  });
});
