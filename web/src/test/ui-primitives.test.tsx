import { useState, type ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Segmented } from "@/components/ui/segmented";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Modal } from "@/components/ui/modal";
import { Menu, MenuItem, MenuLabel } from "@/components/ui/menu";
import { ToastProvider, useToast } from "@/components/ui/toast";
import { SidebarProvider } from "@/components/ui/sidebar";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Verifies behavior owned by the migrated shadcn components: segmented
 * selection, menu keyboard open/Esc, tri-state checkbox values, and modal
 * focus return.
 */
function Wrapper({ children }: { children: ReactNode }) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {children}
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("组件基础", () => {
  it("Segmented 选中项由 ToggleGroup 维护（aria-checked）", async () => {
    function Harness() {
      const [value, setValue] = useState<"a" | "b">("a");
      return (
        <Segmented
          value={value}
          label="模式"
          options={[
            { value: "a", label: "指定发言" },
            { value: "b", label: "自由发言" },
          ]}
          onValueChange={setValue}
        />
      );
    }
    render(<Harness />, { wrapper: Wrapper });
    expect(screen.getByRole("radiogroup", { name: "模式" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "指定发言" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "自由发言" }));
    await waitFor(() => expect(screen.getByRole("radio", { name: "自由发言" })).toBeChecked());
  });

  it("Checkbox 支持选中与半选两种状态", async () => {
    function Harness() {
      const [state, setState] = useState<boolean | "indeterminate">("indeterminate");
      return <Checkbox aria-label="全选" checked={state} onCheckedChange={setState} />;
    }
    render(<Harness />, { wrapper: Wrapper });
    const box = screen.getByRole("checkbox", { name: "全选" });
    expect(box).toHaveAttribute("data-state", "indeterminate");
    fireEvent.click(box);
    await waitFor(() => expect(box).toHaveAttribute("data-state", "checked"));
  });

  it("Menu 用键盘打开，Esc 关闭（行为由 Radix DropdownMenu 负责）", async () => {
    render(
      <Menu trigger={({ open }) => <button type="button" aria-expanded={open}>更多</button>}>
        {({ close }) => (
          <>
            <MenuLabel>操作</MenuLabel>
            <MenuItem onSelect={close}>编辑</MenuItem>
          </>
        )}
      </Menu>,
      { wrapper: Wrapper },
    );
    const trigger = screen.getByRole("button", { name: "更多" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "Enter" });
    const item = await screen.findByRole("menuitem", { name: "编辑" });
    expect(item).toBeInTheDocument();
    fireEvent.keyDown(item, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("menuitem", { name: "编辑" })).not.toBeInTheDocument());
  });

  it("Modal 关闭后把焦点还给打开它的按钮", async () => {
    function Harness() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <Button onClick={() => setOpen(true)}>打开</Button>
          <Modal open={open} onClose={() => setOpen(false)} title="新建 Agent">
            <button type="button">第一个可聚焦项</button>
          </Modal>
        </>
      );
    }
    render(<Harness />, { wrapper: Wrapper });
    const trigger = screen.getByRole("button", { name: "打开" });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("新建 Agent");
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(document.activeElement).toBe(trigger);
  });

  it("提示条由 Sonner 承担队列与定时，Provider 只提供内容", () => {
    function Probe() {
      const { toast } = useToast();
      return <button type="button" onClick={() => toast("已保存")}>提示</button>;
    }
    render(
      <PreferencesProvider>
        <ToastProvider>
          <Probe />
        </ToastProvider>
      </PreferencesProvider>,
    );
    expect(screen.getByRole("button", { name: "提示" })).toBeInTheDocument();
    expect(() => fireEvent.click(screen.getByRole("button", { name: "提示" }))).not.toThrow();
  });
});

describe("导航外壳", () => {
  it("SidebarProvider 渲染共享骨架容器", () => {
    render(
      <PreferencesProvider>
        <SidebarProvider hoverExpand>
          <div>内容</div>
        </SidebarProvider>
      </PreferencesProvider>,
    );
    expect(screen.getByText("内容")).toBeInTheDocument();
    expect(document.querySelector(".group\\/sidebar-wrapper")).toBeTruthy();
  });
});

