import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { TriggerPopover } from "@/components/automations/TriggerPopover";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("触发器模式", () => {
  it("非工作群流程不展示事件触发", () => {
    wrap(<TriggerPopover trigger={{ kind: "manual" }} groupScoped={false} onChange={() => undefined} />);

    fireEvent.click(screen.getByRole("button", { name: /手动触发/ }));
    expect(screen.queryByRole("button", { name: "事件" })).toBeNull();
  });

  it("工作群流程保留事件触发", () => {
    wrap(<TriggerPopover trigger={{ kind: "manual" }} groupScoped onChange={() => undefined} />);

    fireEvent.click(screen.getByRole("button", { name: /手动触发/ }));
    expect(screen.getByRole("button", { name: "事件" })).toBeTruthy();
  });
});
