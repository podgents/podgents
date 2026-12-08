import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { BotContextCard } from "@/components/bot/BotContextCard";
import { BotContextRing } from "@/components/bot/BotContextRing";
import { ToastProvider } from "@/components/ui/toast";
import type { BotContextView } from "@/lib/bot";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const CONFIG = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };

function wrap(ui: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider>
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

const SAMPLE_CONTEXT: BotContextView = {
  session_epoch: 3,
  session_active: true,
  tool: "claude-code",
  model: "claude-sonnet-4",
  context_tokens: 42000,
  context_window: 200000,
  soft_limit_tokens: 120000,
  turn_count: 14,
  last_input_tokens: 42000,
  last_cache_read_tokens: 39480,
  cache_hit_ratio: 0.94,
  summary_present: true,
  summary_covered_through: 38,
  history_floor_sequence: 0,
  compaction_count: 2,
  compactor_kind: "llm",
  total_rotations: 2,
  summary: "**进行中的事项**\n- 完成 PR #91 的上下文压缩测试",
  version: 4,
  auto_compact: true,
  configured_soft_limit_tokens: 0,
  idle_refresh_minutes: 45,
};

describe("BotContextRing and BotContextCard", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("renders quiet occupancy ring and hides when empty", () => {
    const onClick = vi.fn();
    const { rerender } = render(
      wrap(
        <BotContextRing
          context={{ ...SAMPLE_CONTEXT, context_tokens: 0, pending_rotation_reason: "" }}
          onClick={onClick}
        />,
      ),
    );
    expect(screen.queryByRole("button")).toBeNull();

    rerender(wrap(<BotContextRing context={SAMPLE_CONTEXT} onClick={onClick} />));
    const btn = screen.getByRole("button");
    expect(btn.textContent).toContain("35%");
    fireEvent.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("displays occupancy, cache hit pill, expandable summary, and invokes compact/reset endpoints", async () => {
    const updated = vi.fn();
    const fetchMock = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      if (url.endsWith("/bot/context/compact")) {
        return new Response(
          JSON.stringify({ ...SAMPLE_CONTEXT, pending_rotation_reason: "manual_compact" }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/bot/context/reset")) {
        return new Response(
          JSON.stringify({ ...SAMPLE_CONTEXT, summary: "", summary_present: false, context_tokens: 0, session_epoch: 4 }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response("not found", { status: 404 });
    });

    render(wrap(<BotContextCard config={CONFIG} agentId="bot-1" context={SAMPLE_CONTEXT} onUpdated={updated} />));

    expect(screen.getByText("#3")).toBeTruthy();
    expect(screen.getByText(/94%/)).toBeTruthy();
    expect(screen.getByText(/14/)).toBeTruthy();

    // Rolling summary is collapsed by default and expands on click.
    expect(screen.queryByText(/PR #91/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /#38/ }));
    expect(screen.getByText(/PR #91/)).toBeTruthy();

    // Compact triggers POST /bot/context/compact.
    fireEvent.click(screen.getByRole("button", { name: /压缩续接|Compact/ }));
    await waitFor(() => expect(updated).toHaveBeenCalledTimes(1));
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining("/bot/context/compact"),
      expect.objectContaining({ method: "POST" }),
    );

    // Reset triggers POST /bot/context/reset.
    fireEvent.click(screen.getByRole("button", { name: /新会话|New session/ }));
    await waitFor(() => expect(updated).toHaveBeenCalledTimes(2));
    expect(fetchMock).toHaveBeenCalledWith(
      expect.stringContaining("/bot/context/reset"),
      expect.objectContaining({ method: "POST" }),
    );
  });
});
