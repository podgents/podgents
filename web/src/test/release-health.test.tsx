import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { TopicHealthReceipt } from "@/components/apps/ReleaseHealthCard";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const rollback = vi.fn();
const reload = vi.fn();
let allowed = true;
const receipt = {
  id: "attempt", status: "degraded", app_name: "checkout", environment_name: "prod",
  started_at: "2026-10-10T00:00:00Z", ends_at: "2026-10-10T00:02:00Z", samples: 4,
  ready: 2, expected: 3, logs: { errors: 4, pod: "checkout-b" }, rollback_release_id: "previous",
};

vi.mock("@/lib/session", () => ({
  useSession: () => ({ config: { workspaceId: "w" }, can: (point: string) => point === "app.read" || allowed }),
}));
vi.mock("@/hooks/useDelivery", () => ({
  useRelease: () => ({ data: { app_id: "app", environment_id: "env", id: "release", health_receipt: receipt }, reload }),
}));
vi.mock("@/lib/delivery", () => ({ createRelease: (...args: unknown[]) => rollback(...args) }));

function renderReceipt(receiptId = "attempt") {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <TopicHealthReceipt appId="app" releaseId="release" receiptId={receiptId} fallback="历史回执" />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("release health receipt", () => {
  beforeEach(() => { allowed = true; vi.clearAllMocks(); });

  it("shows signals and sends the guarded rollback to the previous release", async () => {
    renderReceipt();
    expect(screen.getByText("退化")).toBeTruthy();
    expect(screen.getByText("2/3")).toBeTruthy();
    expect(screen.getByText(/checkout-b/)).toBeTruthy();
    expect(screen.queryByText("CPU")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /回滚到 previous/ }));
    expect(rollback).toHaveBeenCalledWith({ workspaceId: "w" }, "w", "app", {
      intent: "rollback", environment_id: "env", rollback_of_release_id: "previous", health_receipt_id: "attempt",
    });
    await waitFor(() => expect(reload).toHaveBeenCalledOnce());
  });

  it("does not offer a rollback without permission", () => {
    allowed = false;
    renderReceipt();
    expect(screen.queryByRole("button", { name: /回滚/ })).toBeNull();
  });

  it("does not show the retry's action on the previous message", () => {
    renderReceipt("original");
    expect(screen.getByText("历史回执")).toBeTruthy();
    expect(screen.queryByText("退化")).toBeNull();
  });
});
