import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { OwnerMark, runningAgentsOf } from "@/components/console/widgets/TopicWidget";
import { AgentAvatar, AgentPresence } from "@/components/gent/AgentPresence";
import { GENT_PRESETS, resolveAgentAvatar } from "@/components/gent/geometry";
import { buildDirectory } from "@/components/topics/directory";
import { MessageItem } from "@/components/topics/MessageItem";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { PlazaCard } from "@/components/topics/PlazaCard";
import { RunDetail } from "@/components/topics/RunDetail";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { ToastProvider } from "@/components/ui/toast";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { EMPTY_TOPIC_FILTERS } from "@/components/topics/TopicFilterMenu";
import { TopicRail } from "@/components/topics/TopicRail";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { avatarPresets, emojiAvatar, iconAvatar, presetAvatar, uploadAvatar } from "@/lib/avatar";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

function wrap(node: ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="en">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

function makeAgent(id: string, name: string, avatar: string): Agent {
  return {
    id,
    name,
    visibility: "public",
    public: true,
    enabled: true,
    config_version: 1,
    machine_id: "m1",
    tool: "pi",
    model: "test",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    can_use: true,
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar,
    created_by: "u1",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
  };
}

function makeTopic(overrides: Partial<Topic> = {}): Topic {
  return {
    id: "t1",
    workspace_id: "w1",
    title: "Avatar sync",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "agent", id: "a-preset", name: "NeonX", avatar: presetAvatar("agent-16-heart-amber") },
    participants: [
      { kind: "user", id: "u1", name: "Alice", role: "member" },
      { kind: "agent", id: "a-preset", name: "NeonX", avatar: presetAvatar("agent-16-heart-amber"), role: "owner" },
      { kind: "agent", id: "a-custom", name: "Rocket", avatar: emojiAvatar("🚀"), role: "member" },
    ],
    subtopics: [
      {
        id: "st1",
        title: "Sub",
        visibility: "public",
        status: "todo",
        mode: "free",
        owner: { kind: "agent", id: "a-sub", name: "Reviewer", avatar: presetAvatar("agent-03-glasses-sky") },
        created_at: "2026-01-01T00:00:00Z",
      },
    ],
    subtopic_progress: { total: 1, todo: 1, in_progress: 0, awaiting_feedback: 0, done: 0, cancelled: 0 },
    watermark: 1,
    pending_work: 0,
    running_agents: ["a-custom"],
    created_by: "u1",
    created_at: "2026-01-01T00:00:00Z",
    updated_at: "2026-01-01T00:00:00Z",
    version: 1,
    ...overrides,
  };
}

describe("resolveAgentAvatar", () => {
  it("maps every built-in agent preset to an animated Gent appearance matching its SVG asset", () => {
    const agentPresets = avatarPresets().filter((item) => item.name.startsWith("agent-"));
    const accessoryVariants = new Set(["glasses", "headset", "square-glasses", "bowtie", "goggles"]);
    expect(agentPresets).toHaveLength(32);
    expect(Object.keys(GENT_PRESETS)).toHaveLength(32);
    for (const item of agentPresets) {
      const resolved = resolveAgentAvatar(presetAvatar(item.name));
      expect(resolved.kind).toBe("preset");
      if (resolved.kind === "preset") {
        const svg = readFileSync(resolve(process.cwd(), "public/avatars/agent", `${item.name}.svg`), "utf8");
        const bgMatch = svg.match(/<rect width="512" height="512" fill="(#[0-9A-F]{6})"/);
        const accentMatch = svg.match(/ts-s1"><path[^>]*fill="(#[0-9A-F]{6})"/);
        const variant = item.name.replace(/^agent-\d{2}-/, "").replace(/-[^-]+$/, "");
        const expectedExpr = svg.includes("Q51 53.2 54.6 58.4")
          ? "happy"
          : svg.includes("Q51 53.4 54.6 58.2")
            ? "wink"
            : svg.includes('rx="3.2" ry="4.6"')
              ? "idle"
              : "calm";
        expect(resolved.preset).toBe(item.name);
        expect(resolved.appearance.tint).toBe(bgMatch?.[1]);
        expect(resolved.appearance.accent).toBe(accentMatch?.[1]);
        expect(resolved.appearance.defaultExpression).toBe(expectedExpr);
        if (accessoryVariants.has(variant)) {
          expect(resolved.appearance.antenna).toBe("ball");
          expect(resolved.appearance.accessory).toBe(variant);
        } else {
          expect(resolved.appearance.antenna).toBe(variant);
          expect(resolved.appearance.accessory).toBe("none");
        }
      }
    }
  });

  it("classifies non-gent presets, icons, emoji, and uploads as static custom avatars", () => {
    expect(resolveAgentAvatar(presetAvatar("group-01-duo-terra")).kind).toBe("custom");
    expect(resolveAgentAvatar(presetAvatar("project-05-plum")).kind).toBe("custom");
    expect(resolveAgentAvatar(iconAvatar("rocket")).kind).toBe("custom");
    expect(resolveAgentAvatar(emojiAvatar("🚀")).kind).toBe("custom");
    expect(resolveAgentAvatar(uploadAvatar("2f1d7c4e-1111-2222-3333-444455556666")).kind).toBe("custom");
  });

  it("falls back to default Gent for empty or invalid values", () => {
    expect(resolveAgentAvatar("")).toEqual({ kind: "default" });
    expect(resolveAgentAvatar(null)).toEqual({ kind: "default" });
    expect(resolveAgentAvatar("set:agent:agent-99-missing")).toEqual({ kind: "default" });
    expect(resolveAgentAvatar("invalid")).toEqual({ kind: "default" });
  });
});

describe("AgentAvatar and AgentPresence", () => {
  it("renders Gent presets inline with preset tint, native idle expression, and active animations", () => {
    const { container: idle } = render(
      wrap(<AgentAvatar who="atlas" avatar={presetAvatar("agent-03-glasses-sky")} name="Reviewer" state="idle" size={20} />),
    );
    const avaIdle = idle.querySelector(".ava-agent") as HTMLElement;
    expect(avaIdle.getAttribute("data-avatar-preset")).toBe("agent-03-glasses-sky");
    expect(avaIdle.style.getPropertyValue("--tint")).toBe("#E1ECF8");
    expect(idle.querySelector("svg.gent.ts-happy")).not.toBeNull();
    expect(idle.querySelector("svg.gent .ts-acc")).not.toBeNull();
    expect(idle.querySelector(".ava-ring")).toBeNull();

    const { container: working } = render(
      wrap(<AgentAvatar who="atlas" avatar={presetAvatar("agent-03-glasses-sky")} name="Reviewer" state="working" size={28} />),
    );
    expect(working.querySelector("svg.gent.ts-working.ts-anim-working")).not.toBeNull();
    expect(working.querySelector(".ava-ring.working")).not.toBeNull();
    expect(working.querySelector(".ava-badge.working")).not.toBeNull();
  });

  it("renders custom avatars statically while preserving only the outer ring animation and badge", () => {
    for (const [value, source] of [
      [emojiAvatar("🐳"), "emoji"],
      [iconAvatar("rocket"), "icon"],
      [presetAvatar("project-05-plum"), "set"],
      [presetAvatar("group-02-trio-terra"), "set"],
    ] as const) {
      const { container } = render(
        wrap(<AgentAvatar who="forge" avatar={value} name="Custom" state="working" size={28} />),
      );
      const root = container.querySelector(".ava-agent.is-custom") as HTMLElement;
      expect(root).not.toBeNull();
      expect(root.getAttribute("title")).toContain("Custom");
      const inner = root.querySelector(`[data-avatar-source='${source}']`);
      expect(inner).not.toBeNull();
      expect(inner?.getAttribute("title")).toBeNull();
      expect(root.querySelector("svg.gent")).toBeNull();
      expect(root.querySelector("[class*='ts-anim-']")).toBeNull();
      expect(root.querySelector(".ava-ring.working")).not.toBeNull();
      expect(root.querySelector(".ava-badge.working")).not.toBeNull();
    }

    const { container: thinking } = render(
      wrap(<AgentAvatar who="forge" avatar={emojiAvatar("🚀")} name="Custom" state="thinking" size={28} />),
    );
    expect(thinking.querySelector(".ava-ring.thinking")).not.toBeNull();
    expect(thinking.querySelector("svg.gent")).toBeNull();

    const { container: still } = render(
      wrap(<AgentAvatar who="forge" avatar={emojiAvatar("🚀")} name="Custom" state="working" size={28} still />),
    );
    expect(still.querySelector(".ava-ring")).toBeNull();
  });

  it("forwards avatar through AgentPresence", () => {
    const { container } = render(
      wrap(<AgentPresence who="beacon" avatar={presetAvatar("agent-16-heart-amber")} name="NeonX" state="thinking" />),
    );
    expect(container.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();
    expect(container.querySelector(".ava-ring.thinking")).not.toBeNull();
    expect(container.querySelector("svg.gent.ts-thinking.ts-anim-thinking")).not.toBeNull();
  });
});

describe("AgentMark and AgentAvatarStack", () => {
  it("supports Gent presets and static custom avatars with running halo", () => {
    const { container } = render(
      wrap(
        <>
          <AgentMark agentId="a1" name="Reviewer" avatar={presetAvatar("agent-05-headset-amber")} size={26} />
          <AgentAvatarStack
            size={20}
            agents={[
              { id: "a2", name: "Rocket", avatar: emojiAvatar("🚀"), running: true },
              { id: "a3", name: "NeonX", avatar: presetAvatar("agent-16-heart-amber"), running: true },
            ]}
          />
        </>,
      ),
    );
    expect(container.querySelector("[data-avatar-preset='agent-05-headset-amber'] svg.gent.ts-wink")).not.toBeNull();
    const runningCustom = container.querySelector(".ava-agent.is-custom.is-running");
    expect(runningCustom).not.toBeNull();
    expect(runningCustom?.textContent).toContain("🚀");
    expect(runningCustom?.querySelector("svg.gent")).toBeNull();
    expect(container.querySelector("[data-avatar-preset='agent-16-heart-amber'].is-running svg.gent.ts-working")).not.toBeNull();
  });
});

describe("topic directory and topic views", () => {
  it("resolves agent avatars from topic participants and falls back to the agent catalog", () => {
    const topic = makeTopic({
      participants: [
        { kind: "agent", id: "a-private", name: "Hidden", avatar: presetAvatar("agent-11-sprout-rose"), role: "member" },
        { kind: "agent", id: "a-catalog", name: "Catalog", role: "member" },
      ],
    });
    const catalog = [
      makeAgent("a-catalog", "Catalog", iconAvatar("cpu")),
      makeAgent("a-former", "Former", emojiAvatar("🦊")),
    ];
    const dir = buildDirectory(topic, [], catalog);
    expect(dir.get("agent", "a-private").avatar).toBe(presetAvatar("agent-11-sprout-rose"));
    expect(dir.get("agent", "a-catalog").avatar).toBe(iconAvatar("cpu"));
    expect(dir.get("agent", "a-former").avatar).toBe(emojiAvatar("🦊"));
  });

  it("renders actual agent avatars across MessageItem, PendingReplyItem, TopicDetail, TopicRail, PlazaCard, TopicRunHistory, RunDetail, and TopicWidget", () => {
    const topic = makeTopic();
    const dir = buildDirectory(topic, [], []);
    const msg: Message = {
      id: "m1",
      topic_id: "t1",
      state: "delivered",
      sequence: 1,
      author_kind: "agent",
      author_id: "a-preset",
      body_format: "markdown",
      body: "hi",
      created_at: "2026-01-01T00:00:00Z",
    };
    const run: Run = {
      id: "r1",
      topic_id: "t1",
      round_id: "rd1",
      work_item_id: "wi1",
      agent_id: "a-custom",
      trigger: "free",
      state: "succeeded",
      input_watermark: 1,
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
      attempts: [],
    };

    const { container: msgView } = render(
      wrap(<MessageItem message={msg} directory={dir} currentUserId="u1" runs={[]} onDownload={vi.fn()} />),
    );
    expect(msgView.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();

    const { container: pendingView } = render(
      wrap(
        <PendingReplyItem
          pending={{ key: "p1", agentId: "a-custom", phase: "working", reasonKey: "agent.presence.thinking", runs: [] }}
          directory={dir}
        />,
      ),
    );
    expect(pendingView.querySelector(".ava-agent.is-custom .ava-ring.thinking")).not.toBeNull();
    expect(pendingView.querySelector(".ava-agent.is-custom")?.textContent).toContain("🚀");

    const { container: detailView } = render(
      wrap(
        <TopicDetail
          topic={topic}
          directory={dir}
          runs={[]}
          runHistory={{ runs: [run], hasMore: false, loading: false, failed: false, loadMore: vi.fn() }}
          onOpenRun={vi.fn()}
          onStatusChange={vi.fn()}
          onOpenSubtopic={vi.fn()}
          onInvite={vi.fn()}
          onConclusion={vi.fn()}
        />,
      ),
    );
    expect(detailView.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();
    expect(detailView.querySelector("[data-avatar-preset='agent-03-glasses-sky']")).not.toBeNull();
    expect(detailView.querySelector(".ava-agent.is-custom")).not.toBeNull();

    const { container: historyView } = render(
      wrap(
        <TopicRunHistory
          history={{ runs: [run], hasMore: false, loading: false, failed: false, loadMore: vi.fn() }}
          directory={dir}
          onOpenRun={vi.fn()}
        />,
      ),
    );
    expect(historyView.querySelector(".ava-agent.is-custom")?.textContent).toContain("🚀");

    const { container: railView } = render(
      wrap(
        <TopicRail
          topics={[topic]}
          selectedId="t1"
          loading={false}
          currentUserId="u1"
          projectName={() => undefined}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
          filters={EMPTY_TOPIC_FILTERS}
          onFiltersChange={vi.fn()}
        />,
      ),
    );
    expect(railView.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();
    expect(railView.querySelector(".ava-agent.is-custom.is-running")).not.toBeNull();

    const { container: plazaView } = render(
      wrap(
        <PlazaCard
          topic={topic}
          index={0}
          selected={false}
          manageable={false}
          dragging={false}
          landed={false}
          celebrate={false}
          currentUserId="u1"
          memberLookup={() => undefined}
          onPeek={vi.fn()}
          onOpen={vi.fn()}
          onStatusChange={vi.fn()}
          onDragStart={vi.fn()}
          onDragEnd={vi.fn()}
        />,
      ),
    );
    expect(plazaView.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();
    expect(plazaView.querySelector(".ava-agent.is-custom.is-running")).not.toBeNull();

    const { container: runDetailView } = render(
      wrap(
        <RunDetail
          run={run}
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          agentName="Rocket"
          agentAvatar={iconAvatar("rocket")}
          onBack={vi.fn()}
          onReload={vi.fn()}
          onStop={vi.fn()}
        />,
      ),
    );
    expect(runDetailView.querySelector(".ava-agent.is-custom [data-avatar-source='icon']")).not.toBeNull();

    expect(runningAgentsOf(topic, "Agent")).toEqual([{ id: "a-custom", name: "Rocket", avatar: emojiAvatar("🚀") }]);
    const { container: ownerView } = render(
      wrap(
        <SessionProvider baseUrl="">
          <OwnerMark owner={topic.owner} />
        </SessionProvider>,
      ),
    );
    expect(ownerView.querySelector("[data-avatar-preset='agent-16-heart-amber']")).not.toBeNull();
  });

  it("falls back to topic participants in RunDetailDialog when the agent is archived or private", async () => {
    const runPayload: Run = {
      id: "r-archived",
      topic_id: "t1",
      round_id: "rd1",
      work_item_id: "wi1",
      agent_id: "a-archived",
      trigger: "free",
      state: "succeeded",
      input_watermark: 1,
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
      attempts: [],
    };
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/runs/r-archived/logs")) {
        return new Response(JSON.stringify({ items: [], has_more: false }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (url.includes("/runs/r-archived")) {
        return new Response(JSON.stringify(runPayload), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return new Response(JSON.stringify([]), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    try {
      render(
        wrap(
          <ToastProvider>
            <RunDetailDialog
              topicId="t1"
              runId="r-archived"
              config={{ baseUrl: "http://example.test", token: "tok", workspaceId: "w-archived-test" }}
              participants={[
                {
                  kind: "agent",
                  id: "a-archived",
                  name: "Archived Bot",
                  avatar: presetAvatar("agent-11-sprout-rose"),
                  role: "member",
                },
              ]}
              onClose={vi.fn()}
            />
          </ToastProvider>,
        ),
      );
      expect(await screen.findByText("Archived Bot")).toBeInTheDocument();
      expect(document.querySelector("[data-avatar-preset='agent-11-sprout-rose']")).not.toBeNull();
    } finally {
      fetchSpy.mockRestore();
    }
  });
});
