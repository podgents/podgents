import { useMemo, useState } from "react";
import { Boxes, Copy, MessageSquare, Pencil, Plus, RefreshCw, Search, Sparkles, Users } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { Gent } from "@/components/gent/Gent";
import { GroupFlow } from "@/components/groups/GroupFlow";
import { LiveWorkspaceFrame, type LiveDemoSurface } from "@/components/site/LiveWorkspaceChrome";
import type { AgentTool, WorkGroup } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";

/**
 * 1:1 live vector Work Group detail view mounting PodGents' actual GroupFlow routing graph.
 */
export function LiveWorkGroupDemo({ onSelectNav }: { onSelectNav?: (nav: LiveDemoSurface) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  const demoGroup: WorkGroup = useMemo(
    () => ({
      id: "grp-delivery",
      name: zh ? "核心研发交付群" : "Core Delivery Crew",
      description: zh
        ? "需求拆解、编码修复、并发压测与多集群发布全链路闭环"
        : "End-to-end delivery from patch to multi-cluster rollout",
      group_prompt: "Collaborate cleanly and verify changes before shipping.",
      first_handler_agent_id: "ag-atlas",
      members: [
        { id: "ag-atlas", name: "Atlas", enabled: true, available: true },
        { id: "ag-forge", name: "Forge", enabled: true, available: true },
        { id: "ag-beacon", name: "Beacon", enabled: true, available: true },
      ],
      routing_rules: [
        { id: "r-1", when: { kind: "outcome", value: "patch_ready" }, then: { action: "handoff", agent_ids: ["ag-forge"] } },
        {
          id: "r-2",
          when: { kind: "judge", condition: zh ? "验证通过需发布" : "verified for release" },
          then: { action: "handoff", agent_ids: ["ag-beacon"] },
        },
        { id: "r-3", when: { kind: "always" }, then: { action: "end", agent_ids: [] } },
      ],
      avatar: "",
      created_by: "u-alex",
      created_at: "2026-01-01T00:00:00Z",
      updated_at: "2026-01-01T00:00:00Z",
      version: 2,
    }),
    [zh],
  );

  return (
    <LiveWorkspaceFrame
      activeNav="groups"
      crumbs={["acme-core", zh ? "工作群" : "Work groups", demoGroup.name]}
      onSelectNav={onSelectNav}
    >
      <div className="console-board-scroll flex h-full flex-col gap-4 overflow-y-auto p-5">
        {/* Work Group header card */}
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-[16px] border border-line bg-surface px-5 py-4">
          <div className="flex min-w-0 items-center gap-3.5">
            <span className="flex size-11 shrink-0 items-center justify-center rounded-xl border border-line bg-surface-2 text-ink-2">
              <Users className="size-5" aria-hidden="true" />
            </span>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-heading-sm font-bold text-ink">{demoGroup.name}</span>
                <span className="rounded-pill bg-surface-3 px-2.5 py-0.5 text-tiny font-medium text-ink-2">
                  {zh ? "3 个智能体" : "3 agents"}
                </span>
              </div>
              <p className="m-0 mt-0.5 truncate text-small text-ink-3">{demoGroup.description}</p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <span className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-3 text-small text-ink-2">
              <Copy className="size-3.5" aria-hidden="true" />
              {zh ? "复制" : "Duplicate"}
            </span>
            <span className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-3 text-small text-ink-2">
              <Pencil className="size-3.5" aria-hidden="true" />
              {zh ? "编辑" : "Edit"}
            </span>
          </div>
        </div>

        {/* Main 2-column grid: real GroupFlow + Roster */}
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1fr_240px]">
          <div className="rounded-[16px] border border-line bg-surface p-4">
            <div className="mb-3 flex items-center gap-2 text-body font-semibold text-ink">
              <Boxes className="size-4 text-brand-500" aria-hidden="true" />
              <span>{zh ? "交接流程" : "Handoff flow"}</span>
            </div>
            {/* Actual PodGents GroupFlow component with link navigation intercepted in demo mode */}
            <div
              onClickCapture={(event) => {
                if ((event.target as HTMLElement | null)?.closest("a")) {
                  event.preventDefault();
                }
              }}
              className="[&_a]:cursor-default"
            >
              <GroupFlow group={demoGroup} />
            </div>
          </div>

          <div className="flex flex-col rounded-[16px] border border-line bg-surface p-4">
            <div className="mb-3 flex items-center gap-2 text-body font-semibold text-ink">
              <Users className="size-4 text-brand-500" aria-hidden="true" />
              <span>{zh ? "名册" : "Roster"}</span>
              <span className="font-mono text-tiny text-ink-4">3</span>
            </div>
            <div className="flex flex-col divide-y divide-line-soft">
              {demoGroup.members.map((member) => (
                <div key={member.id} className="flex items-center justify-between gap-2 py-2.5 first:pt-0 last:pb-0">
                  <div className="flex items-center gap-2.5">
                    <AgentMark agentId={member.id} name={member.name} size={28} showTitle={false} />
                    <span className="text-body font-medium text-ink">{member.name}</span>
                  </div>
                  {member.id === demoGroup.first_handler_agent_id ? (
                    <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
                      {zh ? "首位" : "First"}
                    </span>
                  ) : null}
                </div>
              ))}
            </div>
          </div>
        </div>

        {/* Automation rule card */}
        <div className="rounded-[16px] border border-line bg-surface p-4">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-body font-semibold text-ink">
              <Sparkles className="size-4 text-brand-500" aria-hidden="true" />
              <span>{zh ? "自动化规则" : "Automation rules"}</span>
              <span className="font-mono text-tiny text-ink-4">1</span>
            </div>
            <span className="text-tiny text-ink-3">+ {zh ? "为此群新建" : "New for this group"}</span>
          </div>
          <div className="mt-3 flex items-center justify-between gap-3 rounded-xl border border-line bg-surface-2 px-3.5 py-2.5">
            <div className="flex items-center gap-2.5">
              <span className="flex size-7 items-center justify-center rounded-lg bg-terra-50 text-terra">
                <Sparkles className="size-3.5" aria-hidden="true" />
              </span>
              <div>
                <div className="text-small font-semibold text-ink">
                  {zh ? "多集群夜间延迟巡检" : "Nightly Gateway P99 Patrol"}
                </div>
                <div className="text-tiny text-ink-3">0 3 * * * · Asia/Shanghai</div>
              </div>
            </div>
            <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
              {zh ? "已启用" : "Enabled"}
            </span>
          </div>
        </div>
      </div>
    </LiveWorkspaceFrame>
  );
}

const ATLAS_POOL: readonly { tool: AgentTool; model: string; host: string; quotaLeft: number }[] = [
  { tool: "claude-code", model: "claude-opus-4-6", host: "mac-studio-m4", quotaLeft: 58 },
  { tool: "codex", model: "gpt-5.3-codex", host: "build-linux-02", quotaLeft: 82 },
  { tool: "gemini", model: "gemini-2.5-pro", host: "runner-sh-01", quotaLeft: 86 },
];

/**
 * 1:1 live vector Agents directory matching PodGents' AgentsPage with interactive multi-CLI pool failover.
 */
export function LiveAgentsDemo({ onSelectNav }: { onSelectNav?: (nav: LiveDemoSurface) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [slotIdx, setSlotIdx] = useState(0);

  const activeAtlasSlot = ATLAS_POOL[slotIdx] ?? ATLAS_POOL[0];

  const cards = [
    {
      id: "ag-beacon",
      name: "Beacon",
      desc: zh ? "多集群发布与 7x24 值守" : "Multi-cluster release & 24/7 Auto-Ops",
      tool: "gemini" as AgentTool,
      model: "gemini-2.5-pro",
      host: "runner-sh-01",
      backups: 0,
    },
    {
      id: "ag-atlas",
      name: "Atlas",
      desc: zh ? "后端架构与代码修复" : "Backend architecture & patches",
      tool: activeAtlasSlot?.tool ?? ("claude-code" as AgentTool),
      model: activeAtlasSlot?.model ?? "claude-opus-4-6",
      host: activeAtlasSlot?.host ?? "mac-studio-m4",
      backups: 2,
    },
    {
      id: "ag-forge",
      name: "Forge",
      desc: zh ? "代码评审与并发压测" : "Code review & load testing",
      tool: "codex" as AgentTool,
      model: "gpt-5.3-codex",
      host: "build-linux-02",
      backups: 0,
    },
  ];

  return (
    <LiveWorkspaceFrame
      activeNav="agents"
      crumbs={["acme-core", zh ? "智能体" : "Agents"]}
      onSelectNav={onSelectNav}
    >
      <div className="console-board-scroll flex h-full flex-col gap-5 overflow-y-auto p-5">
        {/* Toolbar matching AgentsPage */}
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex h-9 w-full max-w-[260px] items-center gap-2 rounded-lg border border-line bg-surface px-3 text-small text-ink-4">
            <Search className="size-3.5" aria-hidden="true" />
            <span>{zh ? "搜索智能体" : "Search agents"}</span>
          </div>

          <div className="inline-flex items-center rounded-lg border border-line bg-surface p-0.5 text-tiny">
            <span className="rounded-md bg-surface-3 px-2.5 py-1 font-semibold text-ink">
              {zh ? "全部 3" : "All 3"}
            </span>
            <span className="px-2.5 py-1 text-ink-3">{zh ? "我创建的 3" : "Mine 3"}</span>
            <span className="hidden px-2.5 py-1 text-ink-3 sm:inline">{zh ? "公开 3" : "Public 3"}</span>
          </div>

          <span className="flex-1" />

          <span className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-brand-solid px-3.5 text-small font-medium text-on-brand">
            <Plus className="size-3.5" aria-hidden="true" />
            <span>{zh ? "新建智能体" : "New agent"}</span>
          </span>
        </div>

        {/* Agent cards grid */}
        <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
          {cards.map((agent) => (
            <div
              key={agent.id}
              className="flex flex-col justify-between gap-4 rounded-[16px] border border-line bg-surface p-4"
            >
              <div className="flex items-start justify-between gap-2">
                <div className="flex min-w-0 items-center gap-3">
                  <AgentMark agentId={agent.id} name={agent.name} size={42} showTitle={false} />
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5 text-body-lg font-semibold text-ink">
                      <span>{agent.name}</span>
                      <span className="size-1.5 rounded-pill bg-ok" />
                    </div>
                    <p className="m-0 truncate text-tiny text-ink-3">{agent.desc}</p>
                  </div>
                </div>
                <Copy className="size-3.5 shrink-0 text-ink-4" aria-hidden="true" />
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line-soft bg-surface-2 px-3 py-2 font-mono text-[11px]">
                <span className="inline-flex min-w-0 items-center gap-1.5 text-ink">
                  <RuntimeLogo tool={agent.tool} className="size-3.5 shrink-0" />
                  <span className="truncate">{agent.model}</span>
                </span>
                <div className="flex shrink-0 items-center gap-1.5">
                  <span className="inline-flex items-center gap-1 text-ink-3">
                    <span className="size-1.5 rounded-pill bg-ok" />
                    {agent.host}
                  </span>
                  {agent.backups > 0 ? (
                    <button
                      type="button"
                      onClick={() => setSlotIdx((idx) => (idx + 1) % ATLAS_POOL.length)}
                      title={zh ? "点击演示备选池自动切换" : "Click to test runtime pool failover"}
                      className="inline-flex items-center gap-1 rounded-md border border-line bg-surface px-1.5 py-0.5 text-[10.5px] font-medium text-ink transition-colors hover:border-brand-400 hover:text-brand-500"
                    >
                      <RefreshCw className="size-2.5" aria-hidden="true" />
                      <span>{zh ? `+${agent.backups} 备选` : `+${agent.backups} backup`}</span>
                    </button>
                  ) : null}
                </div>
              </div>

              <div className="flex justify-end">
                <span className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-3 text-small font-medium text-ink-2">
                  <MessageSquare className="size-3.5" aria-hidden="true" />
                  <span>{zh ? "对话" : "Chat"}</span>
                </span>
              </div>
            </div>
          ))}

          {/* Gent mascot New Agent dashed card matching AgentsPage */}
          <div className="flex flex-col items-center justify-center gap-2 rounded-[16px] border border-dashed border-line-2 bg-surface-2 p-6 text-center">
            <div className="flex size-14 items-center justify-center">
              <Gent who="pixel" expression="happy" />
            </div>
            <div className="text-body font-semibold text-ink">{zh ? "新建智能体" : "New agent"}</div>
            <p className="m-0 text-tiny text-ink-3">
              {zh ? "绑定机器与执行工具" : "Bind a machine and an execution tool"}
            </p>
            <span className="mt-1 inline-flex h-8 items-center gap-1 rounded-lg border border-line bg-surface px-3 text-tiny font-medium text-ink-2">
              <Plus className="size-3" aria-hidden="true" />
              {zh ? "新建智能体" : "New agent"}
            </span>
          </div>
        </div>
      </div>
    </LiveWorkspaceFrame>
  );
}
