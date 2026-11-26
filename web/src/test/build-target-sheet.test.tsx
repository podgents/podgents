import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { BuildTargetSheet } from "@/components/apps/BuildTargetSheet";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Machine } from "@/lib/catalog";
import type { BuildTarget } from "@/lib/delivery";

const session = {
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "林知远" },
  can: () => true,
};

const machine = (id: string, arch: string, state: string) =>
  ({
    id,
    name: id,
    os: "linux",
    arch,
    daemon_state: state,
    tools: [],
    runtime_skills: [],
    registrations: [],
    created_at: "2026-09-01T00:00:00Z",
    version: 1,
  }) as unknown as Machine;

const deliveryMocks = vi.hoisted(() => ({ setBuildTarget: vi.fn() }));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => session };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useMachines: () => ({
      data: [machine("runner-a", "amd64", "online"), machine("runner-b", "amd64", "online"), machine("mac-lab", "arm64", "offline")],
      loading: false,
      failure: null,
      reload: () => undefined,
    }),
  };
});

vi.mock("@/lib/delivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/delivery")>();
  return { ...actual, setBuildTarget: deliveryMocks.setBuildTarget };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

const target = (data: BuildTarget) =>
  ({ data, loading: false, failure: null, reload: vi.fn() }) as unknown as Parameters<typeof BuildTargetSheet>[0]["target"];

describe("构建执行目标", () => {
  it("勾选的机器按选择顺序保存，调度方式一起提交", async () => {
    deliveryMocks.setBuildTarget.mockResolvedValue({ strategy: "preferred", machines: [] });
    const onClose = vi.fn();
    wrap(<BuildTargetSheet open target={target({ strategy: "auto", machines: [] })} onClose={onClose} />);

    const sheet = await screen.findByRole("dialog");
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "runner-b" }));
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "runner-a" }));
    fireEvent.click(within(sheet).getByRole("radio", { name: "指定优先" }));

    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));

    await waitFor(() =>
      expect(deliveryMocks.setBuildTarget).toHaveBeenCalledWith(session.config, "w1", {
        strategy: "preferred",
        machine_ids: ["runner-b", "runner-a"],
      }),
    );
    await waitFor(() => expect(onClose).toHaveBeenCalled());
  });

  it("排在最前的那台优先，上移后的顺序跟着保存", async () => {
    deliveryMocks.setBuildTarget.mockResolvedValue({ strategy: "preferred", machines: [] });
    wrap(
      <BuildTargetSheet
        open
        target={target({
          strategy: "preferred",
          machines: [
            { machine_id: "runner-a", machine_name: "runner-a", daemon_state: "online" },
            { machine_id: "runner-b", machine_name: "runner-b", daemon_state: "online" },
          ],
        })}
        onClose={() => undefined}
      />,
    );

    const sheet = await screen.findByRole("dialog");
    const upButtons = within(sheet).getAllByRole("button", { name: "上移" });
    fireEvent.click(upButtons[1] as HTMLElement);

    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));

    await waitFor(() =>
      expect(deliveryMocks.setBuildTarget).toHaveBeenCalledWith(session.config, "w1", {
        strategy: "preferred",
        machine_ids: ["runner-b", "runner-a"],
      }),
    );
  });

  it("取消全部机器等于清空构建执行目标", async () => {
    deliveryMocks.setBuildTarget.mockResolvedValue({ strategy: "auto", machines: [] });
    wrap(
      <BuildTargetSheet
        open
        target={target({
          strategy: "auto",
          machines: [{ machine_id: "runner-a", machine_name: "runner-a", daemon_state: "online" }],
        })}
        onClose={() => undefined}
      />,
    );

    const sheet = await screen.findByRole("dialog");
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "runner-a" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));

    await waitFor(() =>
      expect(deliveryMocks.setBuildTarget).toHaveBeenCalledWith(session.config, "w1", {
        strategy: "auto",
        machine_ids: [],
      }),
    );
  });
});
