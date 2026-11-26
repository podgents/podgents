import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { HomePage } from "@/pages/HomePage";
import type { Plane } from "@/hooks/useControlPlane";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { ToastProvider } from "@/components/ui/toast";
import { PreferencesProvider } from "@/providers/preferences";

function makePlane(): Plane {
  return {
    config: { baseUrl: "" },
    meta: { meta: null, loading: false, failure: null, reload: vi.fn() },
    stream: {
      status: "idle",
      events: [],
      cursor: 0,
      heartbeatAt: null,
      resetReason: null,
      failure: null,
      attempts: 0,
      retry: vi.fn(),
    },
    baseUrl: "",
    connect: vi.fn(),
    reset: vi.fn(),
  };
}

function renderHome() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <SessionProvider baseUrl="">
            <HomePage plane={makePlane()} />
          </SessionProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Official website HomePage", () => {
  it("uses the unified login slogan and renders the full workspace shell", () => {
    renderHome();

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("把 AI 助手，变成并肩交付的团队。");
    expect(screen.getByTestId("hero-showcase")).toBeTruthy();
    expect(screen.getAllByText("自由讨论").length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole("button", { name: /账单导出异步签名链接/ }));
    expect(screen.getByText(/大商户导出账单经常超时/)).toBeTruthy();

    const input = screen.getByPlaceholderText(/试着发一句话给小队/);
    fireEvent.change(input, { target: { value: "帮我检查支付网关延迟" } });
    fireEvent.submit(input.closest("form")!);
    expect(screen.getByText("帮我检查支付网关延迟")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "应用发布" }));
    expect(screen.getAllByText("payment-api · v16").length).toBeGreaterThanOrEqual(1);
  });

  it("supports real App Delivery workbench, Auto-Ops drill, Agent Capability Matrix, and GroupFlow", () => {
    renderHome();

    fireEvent.click(screen.getByRole("button", { name: /回滚 v15/ }));
    expect(screen.getByText("payment-api · v15")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "加密配置快照" }));
    expect(screen.getByText("DATABASE_URL")).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "高峰扩容" }));
    expect(screen.getByText("replicas 4 → 6 · Ready")).toBeTruthy();

    expect(screen.getAllByText("mac-studio-m4").length).toBeGreaterThanOrEqual(2);
  });

  it("renders the interactive Gent crew showcase", () => {
    renderHome();

    expect(screen.getByTestId("crew-studio")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Beacon/ }));
    expect(screen.getByText(/24 小时替你盯着 P99/)).toBeTruthy();
  });

  it("validates the cooperation form and provides copyable official email buttons", () => {
    renderHome();

    const copyButtons = screen.getAllByTestId("copy-email-button");
    expect(copyButtons.length).toBeGreaterThanOrEqual(3);

    fireEvent.click(screen.getByRole("button", { name: /发送合作意向/ }));
    expect(screen.getByRole("alert")).toHaveTextContent("请填写称呼、联系方式与合作需求说明");

    const partnershipRadio = screen.getByRole("radio", { name: "生态与商务合作" });
    const commercialRadio = screen.getByRole("radio", { name: "商业授权" });
    fireEvent.click(partnershipRadio);
    expect(partnershipRadio.getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "申请商业授权" }));
    expect(commercialRadio.getAttribute("aria-checked")).toBe("true");
  });
});
