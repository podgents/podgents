import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { MessageBody } from "@/components/topics/MessageBody";
import { ElevationCard } from "@/components/topics/ElevationCard";
import { applyPendingOperations, applyRunState } from "@/hooks/useConversation";
import { I18nProvider, translate } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import {
  formatDuration,
  formatTokens,
  shortDigest,
  usageTotal,
} from "@/lib/conversationFormat";
import type { PresenceEntry } from "@/lib/presence";
import type { Operation, Run } from "@/lib/conversation";

/**
 * Messages express facts only: delivery, handling, and cancellation are distinct;
 * silence and end-of-turn come from server fields.
 * Presence fills gaps from run snapshots, but "waiting" outranks thinking/working from stale events.
 * The elevation card renders server state; parameter summaries never expose raw parameters.
 * Body rendering does not execute HTML from messages.
 */

const presence = (state: PresenceEntry["state"]): PresenceEntry => ({
  agentId: "a1",
  state,
  sequence: 3,
  runId: "r1",
  eventType: "run.started",
});

function run(state: Run["state"], agentId = "a1"): Run {
  return {
    id: "r1",
    topic_id: "t1",
    agent_id: agentId,
    state,
    trigger: "free",
    input_watermark: 3,
    created_at: "2026-11-03T10:00:00Z",
    updated_at: "2026-11-03T10:00:00Z",
    attempts: [],
  };
}

const operation: Operation = {
  id: "op1",
  run_id: "r1",
  topic_id: "t1",
  agent_id: "a1",
  permission_point: "app.release.deploy",
  target_resource: "checkout-api → staging",
  params_digest: "sha256:5acc7ba285a38ef4bd5143e096d6e29d251d5c44b3682c7a2fdafee8796a7013",
  summary_key: "elev.summary.deploy_rollout",
  state: "requested",
  requested_at: "2026-11-03T10:00:00Z",
  expires_at: "2026-11-03T11:00:00Z",
};

describe("消息正文", () => {
  it("按段落、列表与代码块渲染，保留顺序", () => {
    const { container } = render(
      <MessageBody
        body={"先看两条：\n- 一\n- 二\n\n1. 甲\n2. 乙\n\n```go\nfmt.Println(\"x\")\n```"}
        bodyFormat="markdown"
      />,
    );
    expect(container.querySelector(".md")?.children.length).toBeGreaterThan(0);
    expect([...container.querySelectorAll("ul > li")].map((item) => item.textContent)).toEqual(["一", "二"]);
    expect([...container.querySelectorAll("ol > li")].map((item) => item.textContent)).toEqual(["甲", "乙"]);
    // Fenced code blocks use PodGents's dark code surface; the language is shown in the title bar.
    expect(container.querySelector('[data-slot="code-block-title"]')?.textContent).toContain("go");
    expect(container.querySelector('[data-slot="code-block-content"]')?.textContent).toContain("fmt.Println(\"x\")");
  });

  it("行内代码、粗体与 @提及分别成为不同节点", () => {
    const { container } = render(<MessageBody body={"用 `go test` 验证 **结果** 再 @Pixel 确认"} bodyFormat="markdown" />);
    expect(container.querySelector("code")?.textContent).toBe("go test");
    expect(container.querySelector("strong")?.textContent).toBe("结果");
    expect(container.querySelector(".mention")?.textContent).toBe("@Pixel");
  });

  it("参与者更名时重新识别带空格的提及", () => {
    const body = "@Static Reviewer 请评审";
    const view = render(<MessageBody body={body} mentionNames={["Static Reviewer"]} />);
    expect(view.container.querySelector(".mention")).toHaveTextContent("@Static Reviewer");
    view.rerender(<MessageBody body={body} mentionNames={["Other Name"]} />);
    expect(view.container.querySelector(".mention")).toBeNull();
  });

  it("消息里的 HTML 作为文本，不生成脚本节点", () => {
    const { container } = render(<MessageBody body={"<script>alert(1)</script> 正常文本"} bodyFormat="markdown" />);
    expect(container.querySelector("script")).toBeNull();
    expect(container.textContent).toContain("<script>alert(1)</script>");
    expect(container.textContent).toContain("正常文本");
  });
});

describe("用量与交付统计", () => {
  it("缓存读取属于输入，不重复计入合计", () => {
    const usage = usageTotal({ input_tokens: 48200, cache_read_tokens: 41000, cache_creation_tokens: 3200, output_tokens: 4100 });
    expect(usage.input).toBe(48200);
    expect(usage.total).toBe(52300);
    expect(formatTokens(52300)).toBe("52.3k");
    expect(formatTokens(1370000)).toBe("1.37M");
  });

  it("时长与摘要使用稳定格式", () => {
    expect(formatDuration(108000)).toBe("1m 48s");
    expect(formatDuration(412)).toBe("412ms");
    expect(shortDigest(operation.params_digest)).toBe("5acc7ba285");
    expect(shortDigest(undefined)).toBe("—");
  });
});

describe("在场状态与轮次", () => {
  it("控制端说等待时，旧事件里的思考不覆盖等待", () => {
    const merged = applyRunState(new Map([["a1", presence("thinking")]]), [run("waiting")]);
    expect(merged.get("a1")?.state).toBe("waiting");
  });

  it("运行中不覆盖更精确的思考/处理状态", () => {
    const thinking = applyRunState(new Map([["a1", presence("thinking")]]), [run("running")]);
    expect(thinking.get("a1")?.state).toBe("thinking");
    const idle = applyRunState(new Map(), [run("running")]);
    expect(idle.get("a1")?.state).toBe("working");
  });

  it("已结束的运行不再显示在忙", () => {
    const merged = applyRunState(new Map(), [run("succeeded"), run("failed")]);
    expect(merged.size).toBe(0);
  });

  it("待批准的提权让申请者显示等待，处理后不再覆盖", () => {
    const waiting = applyPendingOperations(new Map([["a1", presence("working")]]), [operation], "t1");
    expect(waiting.get("a1")?.state).toBe("waiting");
    const decided = applyPendingOperations(new Map(), [{ ...operation, state: "approved" }], "t1");
    expect(decided.size).toBe(0);
    const otherTopic = applyPendingOperations(new Map(), [operation], "t2");
    expect(otherTopic.size).toBe(0);
  });

});

describe("提权卡片", () => {
  const wrap = (node: React.ReactNode) => (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );

  it("待审批时提交同意/拒绝，带上参数摘要", () => {
    const onDecide = vi.fn();
    render(wrap(<ElevationCard operation={operation} agentName="Forge" onDecide={onDecide} />));
    expect(screen.getByText(translate("zh-CN", "elev.state.requested"))).toBeInTheDocument();
    expect(screen.getByText("Forge 申请单次提权")).toBeInTheDocument();
    // Show only the digest excerpt, never raw parameters.
    expect(screen.getByText("5acc7ba285")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /同意本次/ }));
    expect(onDecide).toHaveBeenCalledWith("approved");
    fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
    expect(onDecide).toHaveBeenCalledWith("rejected");
  });

  it("已处理时不提供按钮，并显示处理人与时间", () => {
    const onDecide = vi.fn();
    render(
      wrap(
        <ElevationCard
          operation={{ ...operation, state: "approved", decided_by: "u1", decided_at: "2026-11-03T10:43:00Z" }}
          agentName="Forge"
          decidedByName="林舟"
          onDecide={onDecide}
        />,
      ),
    );
    expect(screen.queryByRole("button", { name: /同意本次/ })).toBeNull();
    expect(screen.getByText(/林舟 于 .* 同意/)).toBeInTheDocument();
  });

  it("失效申请只说明需要重新申请", () => {
    render(wrap(<ElevationCard operation={{ ...operation, state: "expired" }} agentName="Forge" onDecide={() => undefined} />));
    expect(screen.getByText(translate("zh-CN", "elev.expiredNote"))).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /同意本次/ })).toBeNull();
  });
});
