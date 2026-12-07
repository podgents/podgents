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
  it("uses the unified slogan and renders the full interactive workspace shell", () => {
    renderHome();

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("把 AI 助手，变成并肩交付的团队。");
    expect(screen.getByTestId("hero-showcase")).toBeTruthy();
    expect(screen.getAllByText("自由讨论").length).toBeGreaterThanOrEqual(1);

    // Switch topic in TopicRail
    fireEvent.click(screen.getByRole("button", { name: /账单导出异步签名链接/ }));
    expect(screen.getByText(/大商户导出账单经常超时/)).toBeTruthy();

    // Send a live message from the composer
    const input = screen.getByPlaceholderText(/试着发一句话给小队/);
    fireEvent.change(input, { target: { value: "帮我检查支付网关延迟" } });
    fireEvent.submit(input.closest("form")!);
    expect(screen.getByText("帮我检查支付网关延迟")).toBeTruthy();

    // Switch across authentic workspace views in the hero shell
    fireEvent.click(screen.getByRole("tab", { name: "话题卡片墙" }));
    fireEvent.click(screen.getByRole("button", { name: /支付回调幂等与死信队列重构/ }));
    expect(screen.getByText(/上游支付渠道偶发重试风暴/)).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "空间控制台" }));
    expect(screen.getByText("聚焦区 · 活跃研发与交付")).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "多集群发布" }));
    expect(screen.getAllByText("payment-api · v16").length).toBeGreaterThanOrEqual(1);
  });

  it("supports real App Delivery workbench, Auto-Ops drill, CLI trace, and GroupFlow/StepFlow", () => {
    renderHome();

    // App Delivery workbench: rollback & encrypted config & ingress
    fireEvent.click(screen.getByRole("button", { name: /回滚 v15/ }));
    expect(screen.getAllByText("payment-api · v15").length).toBeGreaterThanOrEqual(1);

    fireEvent.click(screen.getByRole("button", { name: "加密配置快照" }));
    expect(screen.getByText("DATABASE_URL")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "域名与 TLS" }));
    expect(screen.getByText("https://api.acme.com")).toBeTruthy();

    // CLI Trace scenario switch & Incident Replay toggle
    expect(
      screen.getByText("podgents ingress create --app billing-api --env prod --host billing.acme.com --tls"),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "高峰扩容" }));
    expect(screen.getByText("podgents app scale --app payment-api --env prod --replicas 6")).toBeTruthy();
    expect(screen.getByText("replicas 4 → 6 · Ready")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "事件处置回放" }));
    expect(screen.getByText(/incident #408/)).toBeTruthy();

    // Work group routing & Automation DAG switch + Quota-Aware Pool
    fireEvent.click(screen.getByRole("button", { name: "自动化编排" }));
    expect(screen.getByText(/巡检 cn-hangzhou 与 sg-prod/)).toBeTruthy();

    expect(screen.getAllByText("mac-studio-m4").length).toBeGreaterThanOrEqual(2);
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
