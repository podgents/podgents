import { useEffect, useMemo, useRef, useState } from "react";
import { Check, Pause, Play, RotateCcw, SendHorizontal, Sparkles } from "lucide-react";

import { AgentMark, ToolBadge } from "@/components/agents/AgentMark";
import { LogoMark } from "@/components/brand/Logo";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";

type ScenarioKey = "outage" | "feature" | "patrol";

interface CrewMember {
  id: "atlas" | "forge" | "beacon";
  name: string;
  tool: AgentTool;
  roleZh: string;
  roleEn: string;
}

interface TurnMessage {
  id: string;
  sender: "atlas" | "forge" | "beacon";
  toolBadge: string;
  text: string;
  resultChip: string;
  appearAtStep: number;
}

interface ScenarioConfig {
  id: ScenarioKey;
  chipLabel: string;
  roomTitle: string;
  humanPrompt: string;
  stepStates: Record<
    number,
    Record<CrewMember["id"], { status: "reading" | "working" | "speaking" | "silent" | "done"; label: string }>
  >;
  turns: TurnMessage[];
}

const CREW: CrewMember[] = [
  { id: "beacon", name: "Beacon", tool: "gemini", roleZh: "运维与发布", roleEn: "Ops & Release" },
  { id: "atlas", name: "Atlas", tool: "claude-code", roleZh: "后端与架构", roleEn: "Backend" },
  { id: "forge", name: "Forge", tool: "codex", roleZh: "测试与验证", roleEn: "Verification" },
];

const MAX_STEP = 4;

function buildScenarios(zh: boolean): Record<ScenarioKey, ScenarioConfig> {
  return {
    outage: {
      id: "outage",
      chipLabel: zh ? "排查 502 故障" : "Debug 502 spike",
      roomTitle: zh ? "订单服务华东节点偶发 502" : "Intermittent 502s on cn-east",
      humanPrompt: zh
        ? "订单服务刚发完版，华东节点偶发 502，大家看看怎么回事？"
        : "Seeing intermittent 502s on cn-east right after the release—anyone see why?",
      stepStates: {
        0: {
          beacon: { status: "reading", label: zh ? "阅读中" : "Reading" },
          atlas: { status: "reading", label: zh ? "阅读中" : "Reading" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        1: {
          beacon: { status: "working", label: zh ? "查集群日志" : "Checking logs" },
          atlas: { status: "working", label: zh ? "查变更提交" : "Inspecting diff" },
          forge: { status: "silent", label: zh ? "暂不插话" : "Staying quiet" },
        },
        2: {
          beacon: { status: "speaking", label: zh ? "已定位现象" : "Spoke up" },
          atlas: { status: "working", label: zh ? "修复中" : "Patching" },
          forge: { status: "reading", label: zh ? "准备回放" : "Standing by" },
        },
        3: {
          beacon: { status: "done", label: zh ? "待发布" : "Ready" },
          atlas: { status: "speaking", label: zh ? "已提交补丁" : "Patched" },
          forge: { status: "working", label: zh ? "并发压测" : "Load testing" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已上线 v16" : "Shipped v16" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "done", label: zh ? "压测通过" : "Verified" },
        },
      },
      turns: [
        {
          id: "t1",
          sender: "beacon",
          toolBadge: "podgents app logs · cn-east",
          text: zh
            ? "v15 新 Pod 的 readinessProbe 连续超时，2 个实例反复摘流；v14 节点完全正常。"
            : "v15 pods keep failing readinessProbe on startup and cycling out of rotation; v14 stays healthy.",
          resultChip: "cn-east · 2/4 Ready",
          appearAtStep: 2,
        },
        {
          id: "t2",
          sender: "atlas",
          toolBadge: "server/pool.go · +6 -2",
          text: zh
            ? "找到根因：刚合的 PR 把连接池预热塞进了同步启动路径，耗时涨到 4s。已改异步初始化并提分支。"
            : "Found it—the latest PR moved pool warm-up into the sync boot path (+4s). Switched to async init and pushed the fix.",
          resultChip: "go test -race ✓",
          appearAtStep: 3,
        },
        {
          id: "t3",
          sender: "forge",
          toolBadge: "500 RPS replay · release v16",
          text: zh
            ? "并发回放 0 异常，已联动 Beacon 滚动发布 v16 至双集群，4/4 Pod 就绪。"
            : "500 RPS replay passed with 0 errors. Triggered v16 rolling deploy across both clusters—4/4 Pods Ready.",
          resultChip: zh ? "v16 已上线 · 0 故障" : "v16 Live · 0 errors",
          appearAtStep: 4,
        },
      ],
    },
    feature: {
      id: "feature",
      chipLabel: zh ? "新需求接力上线" : "Ship new feature",
      roomTitle: zh ? "给账单导出加上异步签名链接" : "Async signed links for billing exports",
      humanPrompt: zh
        ? "大商户导出账单经常超时，改成异步任务加短期签名链接，谁有空一起拿下？"
        : "Large billing exports keep timing out—let's make them async with short-lived signed URLs.",
      stepStates: {
        0: {
          beacon: { status: "silent", label: zh ? "静默监听" : "Listening" },
          atlas: { status: "reading", label: zh ? "评估方案" : "Reviewing" },
          forge: { status: "reading", label: zh ? "查看接口" : "Checking API" },
        },
        1: {
          beacon: { status: "silent", label: zh ? "暂不插话" : "Staying quiet" },
          atlas: { status: "working", label: zh ? "编写接口" : "Coding API" },
          forge: { status: "working", label: zh ? "补全用例" : "Writing tests" },
        },
        2: {
          beacon: { status: "silent", label: zh ? "等待合入" : "Watching" },
          atlas: { status: "speaking", label: zh ? "完成实现" : "Implemented" },
          forge: { status: "working", label: zh ? "安全校验" : "Auditing" },
        },
        3: {
          beacon: { status: "working", label: zh ? "构建镜像" : "Building" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "speaking", label: zh ? "评审通过" : "Approved" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已发预发" : "In Staging" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "done", label: zh ? "已完成" : "Done" },
        },
      },
      turns: [
        {
          id: "f1",
          sender: "atlas",
          toolBadge: "feat/async-export · 3 files",
          text: zh
            ? "我接了——新增了导出任务队列和 15 分钟 HMAC 签名下载地址，接口兼容老参数。"
            : "On it—added the background export worker and 15-minute HMAC signed download links, backwards compatible.",
          resultChip: "PR #184 ready",
          appearAtStep: 2,
        },
        {
          id: "f2",
          sender: "forge",
          toolBadge: "security & boundary tests",
          text: zh
            ? "已补齐过期令牌与越权访问单测，全量回归通过，可发预发环境验收。"
            : "Added expiry and cross-tenant boundary tests. Full suite is green—ready for staging rollout.",
          resultChip: "42/42 tests ✓",
          appearAtStep: 3,
        },
        {
          id: "f3",
          sender: "beacon",
          toolBadge: "podgents release deploy --env staging",
          text: zh
            ? "已用固定 Commit 快照构建并部署到 staging，健康检查全绿。"
            : "Built the immutable commit snapshot and deployed to staging—all health checks green.",
          resultChip: "staging · v29 Ready",
          appearAtStep: 4,
        },
      ],
    },
    patrol: {
      id: "patrol",
      chipLabel: zh ? "自动巡检闭环" : "Auto-Ops patrol",
      roomTitle: zh ? "Auto-Ops · 网关延迟自动巡检" : "Auto-Ops · Gateway latency patrol",
      humanPrompt: zh
        ? "告警触发：sg-prod 网关 P99 连续 3 分钟超过 85ms，值守小队自动介入。"
        : "Alert fired: sg-prod gateway P99 exceeded 85ms for 3m. On-call crew auto-dispatched.",
      stepStates: {
        0: {
          beacon: { status: "working", label: zh ? "拉取指标" : "Pulling metrics" },
          atlas: { status: "silent", label: zh ? "静默监听" : "Listening" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        1: {
          beacon: { status: "working", label: zh ? "采样容器" : "Sampling pods" },
          atlas: { status: "reading", label: zh ? "待命" : "Standby" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        2: {
          beacon: { status: "speaking", label: zh ? "找到瓶颈" : "Diagnosed" },
          atlas: { status: "working", label: zh ? "调优配置" : "Tuning pool" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        3: {
          beacon: { status: "working", label: zh ? "弹性扩容" : "Scaling" },
          atlas: { status: "speaking", label: zh ? "配置已更新" : "Config ready" },
          forge: { status: "working", label: zh ? "回归观测" : "Observing" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已恢复 21ms" : "P99 21ms" },
          atlas: { status: "done", label: zh ? "已归档" : "Archived" },
          forge: { status: "done", label: zh ? "已验证" : "Verified" },
        },
      },
      turns: [
        {
          id: "p1",
          sender: "beacon",
          toolBadge: "podgents app metrics · sg-prod",
          text: zh
            ? "抓取容器实时指标发现上游连接池打满（20/20），队列等待贡献了 70ms 延迟。"
            : "Live pod telemetry shows upstream connection pool saturated at 20/20, adding 70ms queue wait.",
          resultChip: "pool_wait +70ms",
          appearAtStep: 2,
        },
        {
          id: "p2",
          sender: "atlas",
          toolBadge: "config snapshot · max_conns=64",
          text: zh
            ? "已把上游连接池上限调到 64 并生成加密配置快照，无需改代码。"
            : "Raised upstream max_conns to 64 in a new encrypted config snapshot—no code rebuild needed.",
          resultChip: "AES-256 snapshot",
          appearAtStep: 3,
        },
        {
          id: "p3",
          sender: "forge",
          toolBadge: "post-heal verification",
          text: zh
            ? "滚动生效后观测 5 分钟：sg-prod P99 回落至 21ms，告警自动解除。"
            : "Monitored 5m post-rollout: sg-prod P99 settled at 21ms and the alert resolved automatically.",
          resultChip: "P99 21ms · OK",
          appearAtStep: 4,
        },
      ],
    },
  };
}

/**
 * Clean, spacious hero workspace showcase animating PodGents' signature Free Discussion mode.
 * Fixed vertical geometry guarantees zero layout shift across animation steps and scenario switches.
 */
export function HeroShowcase({
  onCelebrate,
}: {
  onCelebrate?: (x?: number, y?: number) => void;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();

  const scenarios = useMemo(() => buildScenarios(zh), [zh]);
  const [scenarioKey, setScenarioKey] = useState<ScenarioKey>("outage");
  const [customPrompt, setCustomPrompt] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [step, setStep] = useState<number>(reduced ? MAX_STEP : 1);
  const [paused, setPaused] = useState(false);
  const stageRef = useRef<HTMLDivElement | null>(null);

  const scenario = scenarios[scenarioKey];
  const displayPrompt = customPrompt ?? scenario.humanPrompt;

  // Advance free discussion beats cleanly without causing layout shifts
  useEffect(() => {
    if (reduced || paused) return;
    const delay = step === MAX_STEP ? 5200 : step === 0 ? 1100 : 1900;
    const timer = window.setTimeout(() => {
      setStep((prev) => (prev >= MAX_STEP ? 1 : prev + 1));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [paused, reduced, step, scenarioKey, customPrompt]);

  function selectScenario(next: ScenarioKey) {
    setScenarioKey(next);
    setCustomPrompt(null);
    setStep(reduced ? MAX_STEP : 1);
    setPaused(false);
  }

  function handleSendCustom(event: React.FormEvent) {
    event.preventDefault();
    const text = draft.trim();
    if (!text) return;
    const lower = text.toLowerCase();
    if (/发版|部署|上线|需求|feature|ship|deploy|release/.test(lower)) {
      setScenarioKey("feature");
    } else if (/告警|监控|巡检|慢|p99|alert|ops|latency|cpu/.test(lower)) {
      setScenarioKey("patrol");
    } else {
      setScenarioKey("outage");
    }
    setCustomPrompt(text);
    setDraft("");
    setStep(reduced ? MAX_STEP : 1);
    setPaused(false);
    if (stageRef.current) {
      const rect = stageRef.current.getBoundingClientRect();
      onCelebrate?.(rect.left + rect.width * 0.72, rect.top + rect.height * 0.25);
    }
  }

  const presence = scenario.stepStates[step] ?? scenario.stepStates[MAX_STEP]!;

  return (
    <div
      ref={stageRef}
      id="hero-stage"
      data-testid="hero-showcase"
      className="mx-auto w-full max-w-[1080px]"
    >
      <div className="overflow-hidden rounded-[22px] border border-line-2 bg-surface shadow-[0_24px_70px_-28px_rgba(12,28,23,0.2)]">
        {/* Clean Minimal Top Bar */}
        <div className="flex items-center justify-between gap-2 border-b border-line bg-surface-2/80 px-4 py-2.5 sm:px-5">
          <div className="flex min-w-0 items-center gap-2">
            <LogoMark className="size-4.5 shrink-0" />
            <span className="truncate text-body font-semibold text-ink">
              {customPrompt ? (zh ? "自定义自由讨论" : "Custom Free Discussion") : scenario.roomTitle}
            </span>
            <span className="inline-flex shrink-0 items-center gap-1.5 rounded-pill bg-sage-100 px-2 py-0.5 text-micro font-semibold text-brand-soft">
              <span className="size-1.5 rounded-full bg-jade" />
              {zh ? "自由讨论" : "Free Discussion"}
            </span>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {/* Step Progress Dots */}
            <div className="mr-1.5 hidden items-center gap-1 sm:flex" aria-hidden="true">
              {[1, 2, 3, 4].map((dot) => (
                <button
                  key={dot}
                  type="button"
                  tabIndex={-1}
                  onClick={() => {
                    setStep(dot);
                    setPaused(true);
                  }}
                  className={cn(
                    "h-1.5 rounded-pill transition-[width,background-color] duration-300",
                    step >= dot ? "w-4 bg-brand-solid" : "w-1.5 bg-line-2 hover:bg-ink-4",
                  )}
                />
              ))}
            </div>

            <button
              type="button"
              onClick={() => setPaused((p) => !p)}
              aria-label={paused ? (zh ? "继续播放" : "Resume") : zh ? "暂停演示" : "Pause"}
              className="inline-flex size-7 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:border-line-2 hover:text-ink"
            >
              {paused ? <Play className="size-3 fill-current" /> : <Pause className="size-3" />}
            </button>
            <button
              type="button"
              onClick={() => {
                setStep(1);
                setPaused(false);
              }}
              aria-label={zh ? "重播" : "Replay"}
              className="inline-flex size-7 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:border-line-2 hover:text-ink"
            >
              <RotateCcw className="size-3" />
            </button>
          </div>
        </div>

        {/* Clean 2-Column Workspace Body: Compact Live Crew Column + Spacious Discussion Stream */}
        <div className="grid desk:grid-cols-[216px_minmax(0,1fr)]">
          {/* Left Column: Live Autonomous Crew Status */}
          <aside className="flex flex-row gap-2 overflow-x-auto border-b border-line-soft bg-surface-2/60 p-3 strip-scroll desk:flex-col desk:border-b-0 desk:border-r desk:p-4">
            <div className="hidden items-center justify-between px-1 pb-1 text-micro font-medium text-ink-3 desk:flex">
              <span>{zh ? "房间成员 · 自主决定发言" : "Room Crew · Self-Directed"}</span>
            </div>

            {CREW.map((member) => {
              const state = presence[member.id];
              const isWorking = state.status === "working";
              const isSpeaking = state.status === "speaking";
              const isSilent = state.status === "silent";
              const isDone = state.status === "done";

              return (
                <div
                  key={member.id}
                  className={cn(
                    "flex shrink-0 items-center gap-2.5 rounded-xl border px-3 py-2.5 transition-colors duration-300 desk:w-full",
                    isSpeaking
                      ? "border-terra/60 bg-surface shadow-xs"
                      : isWorking
                        ? "border-brand-400/60 bg-surface"
                        : "border-transparent bg-surface/55",
                  )}
                >
                  <AgentMark
                    agentId={member.id}
                    name={member.name}
                    size={28}
                    expression={isWorking ? "working" : isSpeaking || isDone ? "happy" : "idle"}
                    showTitle={false}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="text-small font-semibold text-ink">{member.name}</span>
                      <span className="hidden text-[10px] text-ink-4 desk:inline">
                        {zh ? member.roleZh : member.roleEn}
                      </span>
                    </div>
                    <div className="mt-0.5 flex h-4 items-center gap-1.5 text-[11px]">
                      {isWorking ? (
                        <MosaicSpinner size={10} />
                      ) : isDone ? (
                        <Check className="size-3 shrink-0 text-ok" aria-hidden="true" />
                      ) : (
                        <span
                          className={cn(
                            "size-1.5 shrink-0 rounded-full",
                            isSpeaking ? "bg-terra" : isSilent ? "bg-ink-4/70" : "bg-jade",
                          )}
                        />
                      )}
                      <span
                        className={cn(
                          "truncate font-medium",
                          isSpeaking
                            ? "text-terra-soft"
                            : isWorking
                              ? "text-brand-soft"
                              : isDone
                                ? "text-ok"
                                : "text-ink-3",
                        )}
                      >
                        {state.label}
                      </span>
                    </div>
                  </div>
                </div>
              );
            })}

            <div className="mt-auto hidden items-center gap-2 border-t border-line-soft pt-3 text-micro text-ink-3 desk:flex">
              <Sparkles className="size-3.5 shrink-0 text-terra" aria-hidden="true" />
              <span>{zh ? "免 @ 点名 · 自主接话" : "No @mention needed"}</span>
            </div>
          </aside>

          {/* Right Column: Fixed-Height Discussion Stream + Interactive Composer */}
          <div className="flex flex-col justify-between bg-surface">
            <div className="flex h-[348px] flex-col gap-2.5 overflow-y-auto px-4 py-3.5 sm:px-5 desk:h-[346px]">
              {/* Human natural message — always anchored at top */}
              <div className="flex justify-end">
                <div className="max-w-[88%] rounded-2xl rounded-tr-sm bg-surface-3 px-4 py-2.5 text-body leading-[1.6] text-ink sm:max-w-[78%]">
                  {displayPrompt}
                </div>
              </div>

              {/* Thinking status strip — fixed height slot so messages never jump */}
              <div className="flex h-6 items-center gap-2 text-micro text-ink-3">
                {step < MAX_STEP ? (
                  <span className="inline-flex items-center gap-2">
                    <MosaicSpinner size={11} />
                    <span>
                      {step === 1
                        ? zh
                          ? "Beacon 与 Atlas 正在并行核查，Forge 静默监听中…"
                          : "Beacon & Atlas are investigating in parallel; Forge is listening quietly…"
                        : step === 2
                          ? zh
                            ? "Atlas 看到 Beacon 的排查结果，正在提交修复…"
                            : "Atlas picked up Beacon's finding and is patching…"
                          : zh
                            ? "Forge 正在跑并发回放并准备灰度上线…"
                            : "Forge is running burst verification and rolling out…"}
                    </span>
                  </span>
                ) : (
                  <span className="inline-flex items-center gap-1.5 text-ok">
                    <Check className="size-3.5" aria-hidden="true" />
                    <span>
                      {zh ? "自由讨论已完成闭环 · 点击下方快捷场景或直接输入试试" : "Discussion complete · Pick another scenario or type below"}
                    </span>
                  </span>
                )}
              </div>

              {/* Three structured turn slots — always rendered in DOM with opacity/transform reveal so height stays rock solid */}
              <div className="flex flex-col gap-3">
                {scenario.turns.map((turn) => {
                  const member = CREW.find((c) => c.id === turn.sender)!;
                  const visible = step >= turn.appearAtStep;
                  return (
                    <div
                      key={`${scenario.id}-${turn.id}`}
                      aria-hidden={!visible}
                      className={cn(
                        "flex items-start gap-3 transition-[opacity,transform] duration-500 ease-ease",
                        visible ? "translate-y-0 opacity-100" : "pointer-events-none translate-y-2 opacity-0",
                      )}
                    >
                      <div className="mt-0.5 shrink-0">
                        <AgentMark
                          agentId={member.id}
                          name={member.name}
                          size={28}
                          expression={visible && step === turn.appearAtStep ? "happy" : "idle"}
                          showTitle={false}
                        />
                      </div>

                      <div className="min-w-0 flex-1 rounded-2xl rounded-tl-sm border border-line bg-surface-2/70 px-3.5 py-2.5">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex items-center gap-2">
                            <span className="text-small font-semibold text-ink">{member.name}</span>
                            <ToolBadge tool={member.tool} />
                          </div>
                          <span className="inline-flex items-center gap-1 rounded-pill bg-surface px-2 py-0.5 font-mono text-[10.5px] text-ink-3 border border-line-soft">
                            {turn.resultChip}
                          </span>
                        </div>
                        <p className="m-0 mt-1.5 text-body leading-[1.58] text-ink-2">{turn.text}</p>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>

            {/* Interactive Bottom Composer: Quick Scenario Chips + Live Input */}
            <div className="border-t border-line-soft bg-surface-2/70 px-4 py-3 sm:px-5">
              <div className="mb-2 flex flex-wrap items-center gap-1.5">
                {(Object.keys(scenarios) as ScenarioKey[]).map((key) => {
                  const active = scenarioKey === key && !customPrompt;
                  return (
                    <button
                      key={key}
                      type="button"
                      onClick={() => selectScenario(key)}
                      className={cn(
                        "rounded-pill border px-2.5 py-1 text-micro font-medium transition-colors",
                        active
                          ? "border-brand-solid bg-brand-solid text-on-brand"
                          : "border-line bg-surface text-ink-2 hover:border-brand-400 hover:text-ink",
                      )}
                    >
                      {scenarios[key].chipLabel}
                    </button>
                  );
                })}
              </div>

              <form onSubmit={handleSendCustom} className="flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-1.5 focus-within:border-brand-400">
                <input
                  type="text"
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                  placeholder={zh ? "试着给小队抛个问题，回车看他们自由讨论…" : "Drop a task into the room and press Enter…"}
                  className="w-full bg-transparent text-small text-ink outline-none placeholder:text-ink-4"
                />
                <button
                  type="submit"
                  aria-label={zh ? "发送演示消息" : "Send demo message"}
                  className="grid size-7 shrink-0 place-items-center rounded-full bg-brand-solid text-on-brand transition-transform hover:scale-105 active:scale-95"
                >
                  <SendHorizontal className="size-3.5" aria-hidden="true" />
                </button>
              </form>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
