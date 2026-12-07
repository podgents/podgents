import { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  BarChart3,
  Bell,
  Bot,
  Boxes,
  Check,
  CheckCircle2,
  ChevronRight,
  CornerDownRight,
  FileCode2,
  Folder,
  GitBranch,
  Globe,
  LayoutDashboard,
  LayoutGrid,
  Lock,
  MessageSquare,
  Package,
  PanelLeft,
  Pause,
  Play,
  Plus,
  Rocket,
  RotateCcw,
  ScrollText,
  Search,
  SendHorizontal,
  Server,
  Settings,
  SlidersHorizontal,
  Sparkles,
  Terminal,
} from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { AppMark } from "@/components/apps/shared";
import { LogoMark } from "@/components/brand/Logo";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Badge } from "@/components/ui/badge";
import { Pill, StatusDot } from "@/components/ui/pill";
import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { useReducedMotion } from "@/providers/preferences";

export type WorkspaceView = "topics" | "cards" | "console" | "apps" | "monitoring";
type ScenarioKey = "outage" | "feature" | "patrol" | "idempotency";

interface CrewMember {
  id: "atlas" | "forge" | "beacon";
  name: string;
  tool: AgentTool;
  toolLabel: string;
  roleZh: string;
  roleEn: string;
}

interface TraceToolStep {
  name: string;
  summary: string;
  duration: string;
  output?: { kind: "log" | "diff"; lines: { tone?: "add" | "del" | "muted" | "ok"; text: string }[] };
}

interface TurnMessage {
  id: string;
  sender: "atlas" | "forge" | "beacon";
  time: string;
  text: string;
  resultChip: string;
  appearAtStep: number;
  traceSummary: string;
  tools: TraceToolStep[];
  subtopic?: { title: string; result: string };
}

interface ScenarioConfig {
  id: ScenarioKey;
  title: string;
  preview: string;
  updatedAgo: string;
  tag: string;
  linkedApp: string;
  humanPrompt: string;
  resources: string[];
  subtopicTitle: string;
  stepStates: Record<
    number,
    Record<CrewMember["id"], { status: "reading" | "working" | "speaking" | "silent" | "done"; label: string }>
  >;
  turns: TurnMessage[];
}

const CREW: CrewMember[] = [
  { id: "beacon", name: "Beacon", tool: "gemini", toolLabel: "Gemini CLI", roleZh: "运维与发布", roleEn: "Ops" },
  { id: "atlas", name: "Atlas", tool: "claude-code", toolLabel: "Claude Code", roleZh: "后端研发", roleEn: "Backend" },
  { id: "forge", name: "Forge", tool: "codex", toolLabel: "Codex", roleZh: "压测与评审", roleEn: "QA" },
];

const SIGNAL_RUNTIMES: { tool: AgentTool; name: string }[] = [
  { tool: "claude-code", name: "Claude Code" },
  { tool: "codex", name: "OpenAI Codex" },
  { tool: "gemini", name: "Gemini CLI" },
  { tool: "cursor", name: "Cursor Agent" },
  { tool: "antigravity", name: "Antigravity" },
  { tool: "pi", name: "Pi" },
  { tool: "kimi", name: "Kimi Code" },
];

const MAX_STEP = 4;

function buildOverviewSeries(zh: boolean): QuerySeries[] {
  const nowMs = Date.now();
  const count = 18;
  const presets = [
    { id: "cl-hz", name: "cn-hangzhou", base: 21, amp: 3.6 },
    { id: "cl-sg", name: "sg-prod", base: 25, amp: 4.5 },
  ];
  return presets.map((item, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * 180_000;
      const val = Number((item.base + Math.sin(i * 0.48 + idx * 1.15) * item.amp).toFixed(1));
      return { ts, value: val };
    });
    return {
      series_id: idx + 1,
      metric_name: zh ? "集群 P99 (ms)" : "Cluster P99 (ms)",
      target_kind: "cluster",
      target_id: item.id,
      plugin: "kube",
      labels: { cluster_name: item.name },
      latest: points[points.length - 1]?.value ?? item.base,
      points,
    };
  });
}

function buildScenarios(zh: boolean): Record<ScenarioKey, ScenarioConfig> {
  return {
    outage: {
      id: "outage",
      title: zh ? "订单服务华东节点偶发 502" : "Intermittent 502s on cn-east",
      preview: zh ? "500 RPS 回放 0 异常，v16 已滚动上线" : "500 RPS passed · v16 rolled out",
      updatedAgo: zh ? "刚刚" : "just now",
      tag: zh ? "自由讨论" : "Free",
      linkedApp: "payment-api · prod",
      humanPrompt: zh
        ? "订单服务刚发完版，华东节点偶发 502，大家看看怎么回事？"
        : "Seeing intermittent 502s on cn-east right after the release—anyone see why?",
      resources: ["server/pool.go +6 -2", "PR #184 · merged", "payment-api · v16"],
      subtopicTitle: zh ? "500 RPS 并发回放压测" : "500 RPS replay benchmark",
      stepStates: {
        0: {
          beacon: { status: "reading", label: zh ? "阅读中" : "Reading" },
          atlas: { status: "reading", label: zh ? "阅读中" : "Reading" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        1: {
          beacon: { status: "working", label: zh ? "查集群日志" : "Reading logs" },
          atlas: { status: "working", label: zh ? "查变更提交" : "Checking diff" },
          forge: { status: "silent", label: zh ? "暂不插话" : "Staying quiet" },
        },
        2: {
          beacon: { status: "speaking", label: zh ? "已定位现象" : "Spoke up" },
          atlas: { status: "working", label: zh ? "提交修复" : "Patching" },
          forge: { status: "reading", label: zh ? "准备压测" : "Standing by" },
        },
        3: {
          beacon: { status: "done", label: zh ? "待发布" : "Ready" },
          atlas: { status: "speaking", label: zh ? "补丁就绪" : "Patched" },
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
          time: "14:21",
          text: zh
            ? "v15 新 Pod 的 readinessProbe 连续超时，2 个实例反复摘流；v14 节点完全正常。"
            : "v15 pods keep failing readinessProbe on startup and cycling out of rotation; v14 stays healthy.",
          resultChip: "cn-east · 2/4 Ready",
          appearAtStep: 2,
          traceSummary: zh ? "3 个工具调用 · 4.2s" : "3 tools · 4.2s",
          tools: [
            {
              name: "bash",
              summary: "podgents app logs --app payment-api --env prod --cluster cn-east --tail 40",
              duration: "1.4s",
              output: {
                kind: "log",
                lines: [
                  { tone: "muted", text: "14:20:51 [payment-api-v15-x92k] warming pg pool (64 conns)..." },
                  { tone: "del", text: "14:20:54 [kubelet] readinessProbe /readyz timed out (3.0s) · pod unready" },
                ],
              },
            },
            {
              name: "metrics",
              summary: "promql gateway_502_rate{cluster='cn-east'}",
              duration: "0.9s",
            },
          ],
        },
        {
          id: "t2",
          sender: "atlas",
          time: "14:22",
          text: zh
            ? "刚合的 PR 把连接池预热放进了同步启动路径，耗时涨到 4s。已改为后台异步初始化并提交补丁。"
            : "Latest PR moved pool warm-up into the sync boot path (+4s). Switched to async init and pushed fix.",
          resultChip: "server/pool.go +6 -2",
          appearAtStep: 3,
          traceSummary: zh ? "4 个工具调用 · 11.8s" : "4 tools · 11.8s",
          tools: [
            {
              name: "edit",
              summary: "server/pool.go",
              duration: "2.1s",
              output: {
                kind: "diff",
                lines: [
                  { tone: "del", text: "- if err := pool.Warmup(ctx, cfg.MaxConns); err != nil { return err }" },
                  { tone: "add", text: "+ go pool.WarmupAsync(bgCtx, cfg.MaxConns)" },
                  { tone: "add", text: "+ ready.Store(true) // /readyz responds in <12ms" },
                ],
              },
            },
            {
              name: "bash",
              summary: "go test ./server/pool/... && git push origin fix/async-pool",
              duration: "6.4s",
            },
          ],
        },
        {
          id: "t3",
          sender: "forge",
          time: "14:24",
          text: zh
            ? "已在子话题完成 500 RPS 并发回放（0 异常），触发 Beacon 滚动发布 v16 至双集群，4/4 Pod 就绪。"
            : "500 RPS replay passed in subtopic (0 errors). Triggered v16 rolling deploy across 2 clusters—4/4 Ready.",
          resultChip: zh ? "v16 已上线 · 4/4 Ready" : "v16 Live · 4/4 Ready",
          appearAtStep: 4,
          traceSummary: zh ? "2 个工具调用 · 18.4s" : "2 tools · 18.4s",
          tools: [
            {
              name: "bash",
              summary: "podgents app deploy create --app payment-api --env prod --mode git --commit a4d91c7",
              duration: "14.2s",
              output: {
                kind: "log",
                lines: [
                  { tone: "ok", text: "snapshot sha256:9f4c... locked with AES-256-GCM env (4 vars)" },
                  { tone: "ok", text: "cn-hangzhou 2/2 Ready · sg-prod 2/2 Ready · P99 19.8ms" },
                ],
              },
            },
          ],
          subtopic: {
            title: zh ? "500 RPS 并发回放压测" : "500 RPS replay benchmark",
            result: zh ? "已完成 · 0 错误 · P99 19.8ms" : "Done · 0 errors · P99 19.8ms",
          },
        },
      ],
    },
    feature: {
      id: "feature",
      title: zh ? "账单导出异步签名链接" : "Async billing export links",
      preview: zh ? "42 项回归全绿，已部署预发 v29" : "42/42 checks green · staging v29",
      updatedAgo: zh ? "14 分钟前" : "14m ago",
      tag: zh ? "自由讨论" : "Free",
      linkedApp: "billing-api · staging",
      humanPrompt: zh
        ? "大商户导出账单经常超时，改成异步任务加短期签名链接，谁有空一起拿下？"
        : "Large billing exports keep timing out—let's make them async with short-lived signed URLs.",
      resources: ["billing/export_job.go", "PR #189 · approved", "staging · v29"],
      subtopicTitle: zh ? "跨租户签名越权安全审计" : "Cross-tenant signature audit",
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
          time: "14:06",
          text: zh
            ? "我接了——新增了导出任务队列和 15 分钟 HMAC 签名下载地址，接口完全兼容老参数。"
            : "On it—added the async export worker and 15m HMAC signed download URLs, fully backwards compatible.",
          resultChip: "PR #189 ready",
          appearAtStep: 2,
          traceSummary: zh ? "5 个工具调用 · 16.3s" : "5 tools · 16.3s",
          tools: [
            {
              name: "edit",
              summary: "billing/export_job.go",
              duration: "4.8s",
              output: {
                kind: "diff",
                lines: [
                  { tone: "add", text: "+ url := signer.Sign(exportID, 15*time.Minute, tenantID)" },
                  { tone: "add", text: "+ return ExportReceipt{JobID: job.ID, DownloadURL: url}" },
                ],
              },
            },
          ],
        },
        {
          id: "f2",
          sender: "forge",
          time: "14:09",
          text: zh
            ? "已补齐过期令牌与跨租户越权访问单测，42 项回归全过，可发预发环境验收。"
            : "Added expiry and cross-tenant boundary tests. All 42 checks green—ready for staging.",
          resultChip: "42/42 tests ✓",
          appearAtStep: 3,
          traceSummary: zh ? "3 个工具调用 · 9.1s" : "3 tools · 9.1s",
          tools: [
            {
              name: "bash",
              summary: "go test -race ./billing/...",
              duration: "5.2s",
            },
          ],
          subtopic: {
            title: zh ? "跨租户签名越权安全审计" : "Cross-tenant signature audit",
            result: zh ? "通过 · 42/42 用例全绿" : "Passed · 42/42 tests green",
          },
        },
        {
          id: "f3",
          sender: "beacon",
          time: "14:11",
          text: zh
            ? "已用固定 Commit 快照构建并部署到 staging，健康检查全绿。"
            : "Built the immutable commit snapshot and deployed to staging—all health checks green.",
          resultChip: "staging · v29 Ready",
          appearAtStep: 4,
          traceSummary: zh ? "2 个工具调用 · 21.0s" : "2 tools · 21.0s",
          tools: [
            {
              name: "bash",
              summary: "podgents app deploy create --app billing-api --env staging --mode git --ref pr/189",
              duration: "19.5s",
            },
          ],
        },
      ],
    },
    patrol: {
      id: "patrol",
      title: zh ? "sg-prod 网关延迟自动巡检" : "sg-prod gateway P99 patrol",
      preview: zh ? "连接池调优至 64，P99 回落 21ms" : "Pool tuned to 64 · P99 21ms",
      updatedAgo: zh ? "32 分钟前" : "32m ago",
      tag: "Auto-Ops",
      linkedApp: "gateway-edge · sg-prod",
      humanPrompt: zh
        ? "告警触发：sg-prod 网关 P99 连续 3 分钟超过 85ms，值守小队自动介入。"
        : "Alert fired: sg-prod gateway P99 exceeded 85ms for 3m. On-call crew auto-dispatched.",
      resources: ["sg-prod · ingress", "config · max_conns=64", "incident #408 · resolved"],
      subtopicTitle: zh ? "新加坡节点连接池水位采样" : "sg-prod pool saturation trace",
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
          beacon: { status: "working", label: zh ? "滚动生效" : "Rolling out" },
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
          time: "02:14",
          text: zh
            ? "抓取容器实时指标发现上游连接池打满（20/20），队列等待贡献了 70ms 延迟。"
            : "Live pod telemetry shows upstream connection pool saturated at 20/20 (+70ms queue wait).",
          resultChip: "pool_wait +70ms",
          appearAtStep: 2,
          traceSummary: zh ? "2 个工具调用 · 3.1s" : "2 tools · 3.1s",
          tools: [
            {
              name: "metrics",
              summary: "podgents alert event metrics ev-408 --pad-minutes 15",
              duration: "1.1s",
              output: {
                kind: "log",
                lines: [
                  { tone: "del", text: "upstream_pool_active=20/20 · queue_wait_p99=71.4ms" },
                ],
              },
            },
          ],
        },
        {
          id: "p2",
          sender: "atlas",
          time: "02:15",
          text: zh
            ? "已把上游连接池上限调到 64 并生成加密配置快照，无需重新构建镜像。"
            : "Raised upstream max_conns to 64 in a new encrypted config snapshot—no rebuild needed.",
          resultChip: "AES-256 snapshot",
          appearAtStep: 3,
          traceSummary: zh ? "2 个工具调用 · 2.4s" : "2 tools · 2.4s",
          tools: [
            {
              name: "bash",
              summary: "podgents app config save-and-restart --app gateway-edge --env prod --file pool.json",
              duration: "0.8s",
            },
          ],
        },
        {
          id: "p3",
          sender: "forge",
          time: "02:18",
          text: zh
            ? "滚动生效后观测 5 分钟：sg-prod P99 回落至 21ms，告警自动解除。"
            : "Monitored 5m post-rollout: sg-prod P99 settled at 21ms and alert auto-resolved.",
          resultChip: "P99 21ms · OK",
          appearAtStep: 4,
          traceSummary: zh ? "1 个工具调用 · 5.0s" : "1 tool · 5.0s",
          tools: [
            {
              name: "metrics",
              summary: "podgents app instances --app gateway-edge --env prod --cluster sg-prod",
              duration: "0.7s",
            },
          ],
        },
      ],
    },
    idempotency: {
      id: "idempotency",
      title: zh ? "支付回调幂等与死信队列重构" : "Payment webhook idempotency & DLQ",
      preview: zh ? "1,000 并发重放零重复扣款，已合入 PR #178" : "1k replay verified · PR #178 merged",
      updatedAgo: zh ? "1 小时前" : "1h ago",
      tag: zh ? "工作群" : "Work Group",
      linkedApp: "payment-api · cn-hangzhou",
      humanPrompt: zh
        ? "上游支付渠道偶发重试风暴，把回调接口改造成幂等键 + 死信补偿队列。"
        : "Payment provider retries occasionally spike—let's refactor webhook handling with idempotency keys and a DLQ.",
      resources: ["webhook/idempotency.go", "PR #178 · merged", "cn-hangzhou · canary"],
      subtopicTitle: zh ? "1,000 并发回调重放压测" : "1,000-RPS duplicate webhook replay",
      stepStates: {
        0: {
          beacon: { status: "silent", label: zh ? "静默监听" : "Listening" },
          atlas: { status: "working", label: zh ? "重构回调" : "Refactoring" },
          forge: { status: "reading", label: zh ? "准备用例" : "Prepping tests" },
        },
        1: {
          beacon: { status: "silent", label: zh ? "静默监听" : "Listening" },
          atlas: { status: "working", label: zh ? "补充迁移" : "Adding index" },
          forge: { status: "working", label: zh ? "编写压测" : "Writing replay" },
        },
        2: {
          beacon: { status: "reading", label: zh ? "待发布" : "Standing by" },
          atlas: { status: "speaking", label: zh ? "提交 PR" : "PR Ready" },
          forge: { status: "working", label: zh ? "并发重放" : "Replaying" },
        },
        3: {
          beacon: { status: "working", label: zh ? "灰度上线" : "Rolling canary" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "speaking", label: zh ? "零重复扣款" : "0 duplicates" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已上线" : "Live" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "done", label: zh ? "已验证" : "Verified" },
        },
      },
      turns: [
        {
          id: "i1",
          sender: "atlas",
          time: "13:12",
          text: zh
            ? "已基于 PostgreSQL 唯一约束实现回调幂等键，失败事件自动落入死信表支持退避重试。"
            : "Added PostgreSQL unique idempotency keys with automatic exponential-backoff DLQ for failed deliveries.",
          resultChip: "PR #178 ready",
          appearAtStep: 2,
          traceSummary: zh ? "4 个工具调用 · 13.5s" : "4 tools · 13.5s",
          tools: [
            {
              name: "edit",
              summary: "webhook/idempotency.go",
              duration: "3.2s",
              output: {
                kind: "diff",
                lines: [
                  { tone: "add", text: "+ inserted, err := store.ClaimEventKey(ctx, ev.ProviderID, ev.Key)" },
                  { tone: "add", text: "+ if !inserted { return ErrDuplicateIgnored }" },
                ],
              },
            },
          ],
        },
        {
          id: "i2",
          sender: "forge",
          time: "13:16",
          text: zh
            ? "已完成 1,000 并发重复回调重放验证，灰度集群零重复扣款、死信补偿 100% 闭环。"
            : "Verified 1,000 concurrent duplicate replays—zero double charges and 100% DLQ recovery.",
          resultChip: zh ? "0 重复扣款 ✓" : "0 duplicates ✓",
          appearAtStep: 3,
          traceSummary: zh ? "2 个工具调用 · 11.4s" : "2 tools · 11.4s",
          tools: [
            {
              name: "bash",
              summary: "go test -race -count=5 ./webhook/...",
              duration: "8.6s",
            },
          ],
          subtopic: {
            title: zh ? "1,000 并发回调重放压测" : "1,000-RPS duplicate webhook replay",
            result: zh ? "通过 · 0 重复扣款" : "Passed · 0 double charges",
          },
        },
        {
          id: "i3",
          sender: "beacon",
          time: "13:19",
          text: zh
            ? "已滚动发布至 cn-hangzhou 集群并启用异常告警值守。"
            : "Rolled out to cn-hangzhou cluster with Auto-Ops alert coverage enabled.",
          resultChip: "cn-hangzhou · Live",
          appearAtStep: 4,
          traceSummary: zh ? "2 个工具调用 · 15.8s" : "2 tools · 15.8s",
          tools: [
            {
              name: "bash",
              summary: "podgents app deploy create --app payment-api --env prod --mode git --ref main",
              duration: "14.1s",
            },
          ],
        },
      ],
    },
  };
}

/**
 * Interactive full-fidelity PodGents Workspace window in the hero section.
 * Replicates the real post-login AppFrame (60px global icon rail, top breadcrumb bar,
 * search + bell + new topic CTA) and switches across 5 real system views:
 * Topics Split, Topics Cards Wall, Spatial Console, App Delivery, and Auto-Ops.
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
  const chartSeries = useMemo(() => buildOverviewSeries(zh), [zh]);

  const [view, setView] = useState<WorkspaceView>("topics");
  const [scenarioKey, setScenarioKey] = useState<ScenarioKey>("outage");
  const [customPrompt, setCustomPrompt] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [step, setStep] = useState<number>(reduced ? MAX_STEP : 3);
  const [paused, setPaused] = useState(false);
  const [inView, setInView] = useState(true);
  const [openTraceId, setOpenTraceId] = useState<string | null>("t2");
  const [activeConsoleZone, setActiveConsoleZone] = useState<"focus" | "monitoring" | "infra">("focus");
  const stageRef = useRef<HTMLDivElement | null>(null);

  const scenario = scenarios[scenarioKey];
  const displayPrompt = customPrompt ?? scenario.humanPrompt;

  // Pause auto-progression when the hero showcase scrolls out of view
  useEffect(() => {
    const el = stageRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      ([entry]) => setInView(Boolean(entry?.isIntersecting)),
      { threshold: 0.05 },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // Progress the Free Discussion timeline smoothly while visible on the Topics view
  useEffect(() => {
    if (reduced || paused || !inView || view !== "topics") return;
    const delay = step === MAX_STEP ? 5400 : step === 0 ? 1100 : 2100;
    const timer = window.setTimeout(() => {
      setStep((prev) => (prev >= MAX_STEP ? 1 : prev + 1));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [paused, reduced, inView, step, scenarioKey, customPrompt, view]);

  function selectScenario(next: ScenarioKey) {
    setView("topics");
    setScenarioKey(next);
    setCustomPrompt(null);
    setStep(reduced ? MAX_STEP : 3);
    setOpenTraceId(
      next === "outage" ? "t2" : next === "feature" ? "f1" : next === "patrol" ? "p1" : "i1",
    );
    setPaused(false);
  }

  function handleSendCustom(event: React.FormEvent) {
    event.preventDefault();
    const text = draft.trim();
    if (!text) return;
    const lower = text.toLowerCase();
    const nextKey: ScenarioKey = /发版|部署|上线|需求|feature|ship|deploy|release/.test(lower)
      ? "feature"
      : /告警|监控|巡检|慢|p99|alert|ops|latency|cpu/.test(lower)
        ? "patrol"
        : "outage";
    setScenarioKey(nextKey);
    setView("topics");
    setCustomPrompt(text);
    setDraft("");
    setStep(reduced ? MAX_STEP : 2);
    setOpenTraceId(nextKey === "outage" ? "t1" : nextKey === "feature" ? "f1" : "p1");
    setPaused(false);
    if (stageRef.current) {
      const rect = stageRef.current.getBoundingClientRect();
      onCelebrate?.(rect.left + rect.width * 0.68, rect.top + rect.height * 0.28);
    }
  }

  const surfaceTabs: { id: WorkspaceView; label: string; icon: React.ReactNode }[] = [
    { id: "topics", label: zh ? "自由讨论" : "Free Discussion", icon: <MessageSquare className="size-3.5" /> },
    { id: "cards", label: zh ? "话题卡片墙" : "Topic Cards", icon: <LayoutGrid className="size-3.5" /> },
    { id: "console", label: zh ? "空间控制台" : "Spatial Console", icon: <LayoutDashboard className="size-3.5" /> },
    { id: "apps", label: zh ? "多集群发布" : "App Delivery", icon: <Package className="size-3.5" /> },
    { id: "monitoring", label: zh ? "7×24 自动运维" : "Auto-Ops", icon: <Activity className="size-3.5" /> },
  ];

  const sidebarItems: {
    id: string;
    label: string;
    icon: React.ReactNode;
    interactive?: WorkspaceView;
  }[] = [
    { id: "console", label: zh ? "控制台" : "Console", icon: <LayoutDashboard className="size-4" />, interactive: "console" },
    { id: "topics", label: zh ? "话题" : "Topics", icon: <MessageSquare className="size-4" />, interactive: "topics" },
    { id: "agents", label: zh ? "智能体" : "Agents", icon: <Bot className="size-4" /> },
    { id: "groups", label: zh ? "工作群" : "Groups", icon: <Boxes className="size-4" /> },
    { id: "automations", label: zh ? "自动化" : "Automations", icon: <Sparkles className="size-4" /> },
    { id: "projects", label: zh ? "项目" : "Projects", icon: <Folder className="size-4" /> },
    { id: "apps", label: zh ? "应用发布" : "Apps", icon: <Package className="size-4" />, interactive: "apps" },
    { id: "infra", label: zh ? "基础设施" : "Infra", icon: <Server className="size-4" /> },
    { id: "monitoring", label: zh ? "自动运维" : "Monitoring", icon: <Activity className="size-4" />, interactive: "monitoring" },
    { id: "stats", label: zh ? "用量分析" : "Stats", icon: <BarChart3 className="size-4" /> },
    { id: "settings", label: zh ? "设置" : "Settings", icon: <Settings className="size-4" /> },
  ];

  const crumbSection: Record<WorkspaceView, string> = {
    topics: zh ? `话题 / ${customPrompt ? "自由讨论" : scenario.title}` : `Topics / ${customPrompt ? "Free Discussion" : scenario.title}`,
    cards: zh ? "话题 / 卡片视图" : "Topics / Cards Wall",
    console: zh ? "控制台 / 研发与生产空间" : "Console / Spatial Desktop",
    apps: zh ? "应用 / payment-api · prod" : "Apps / payment-api · prod",
    monitoring: zh ? "监控与自动运维 / Auto-Ops" : "Monitoring / Auto-Ops",
  };

  const presence = scenario.stepStates[step] ?? scenario.stepStates[MAX_STEP]!;

  return (
    <div
      ref={stageRef}
      id="hero-stage"
      data-testid="hero-showcase"
      className="mx-auto w-full max-w-[1240px] scroll-mt-20"
    >
      {/* Converging CLI Runtime Signal Strip — real coding CLIs feeding into the unified workspace */}
      <div className="relative mx-auto hidden max-w-[760px] flex-col items-center desk:flex" aria-hidden="true">
        <div className="relative z-10 flex items-center justify-center gap-5">
          {SIGNAL_RUNTIMES.map((rt, idx) => (
            <div
              key={rt.tool}
              title={rt.name}
              className={cn(
                "grid size-10 place-items-center rounded-xl border bg-surface shadow-xs transition-all duration-300",
                idx === 0 || idx === 1 || idx === 2
                  ? "border-brand-400 shadow-[0_0_24px_-8px_var(--jade)]"
                  : "border-line",
              )}
            >
              <RuntimeLogo tool={rt.tool} className="size-5" />
            </div>
          ))}
        </div>
        <svg viewBox="0 0 760 44" fill="none" className="-mt-1 h-11 w-full overflow-visible">
          {[200, 260, 320, 380, 440, 500, 560].map((x, idx) => {
            const d = `M ${x} 2 C ${x} 24, 380 18, 380 44`;
            return (
              <g key={x}>
                <path d={d} stroke="var(--line-2)" strokeWidth="1.25" opacity="0.7" />
                {!reduced && idx % 2 === 0 ? (
                  <path
                    d={d}
                    stroke={idx === 2 ? "var(--terra)" : "var(--jade)"}
                    strokeWidth="1.6"
                    strokeDasharray="10 38"
                    className="animate-beam-flow"
                    opacity="0.85"
                  />
                ) : null}
              </g>
            );
          })}
        </svg>
      </div>

      {/* Surface Switcher Pill Bar */}
      <div className="mb-3.5 flex justify-center">
        <div
          role="tablist"
          aria-label={zh ? "真实产品视图切换" : "Product workspace views"}
          onKeyDown={(event) => {
            if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
            const idx = surfaceTabs.findIndex((t) => t.id === view);
            if (idx < 0) return;
            event.preventDefault();
            const nextIdx =
              event.key === "ArrowRight"
                ? (idx + 1) % surfaceTabs.length
                : (idx - 1 + surfaceTabs.length) % surfaceTabs.length;
            setView(surfaceTabs[nextIdx]!.id);
          }}
          className="inline-flex max-w-full items-center gap-1 overflow-x-auto rounded-pill border border-line-2 bg-surface p-1 shadow-sm strip-scroll"
        >
          {surfaceTabs.map((tab) => {
            const active = view === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                id={`hero-tab-${tab.id}`}
                aria-selected={active}
                aria-controls="hero-workspace-panel"
                tabIndex={active ? 0 : -1}
                onClick={() => setView(tab.id)}
                className={cn(
                  "inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-pill px-3.5 py-1.5 text-small font-medium transition-all duration-150",
                  active
                    ? "bg-brand-solid text-on-brand shadow-xs"
                    : "text-ink-2 hover:bg-surface-3 hover:text-ink",
                )}
              >
                {tab.icon}
                <span>{tab.label}</span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Real PodGents Application Frame */}
      <div className="relative overflow-hidden rounded-[22px] border border-line-2 bg-surface shadow-[0_32px_90px_-32px_rgba(11,32,27,0.32)] ring-1 ring-inset ring-white/5">
        <div className="grid desk:grid-cols-[60px_minmax(0,1fr)]">
          {/* Authentic Global 60px Icon Sidebar Rail */}
          <aside
            aria-label={zh ? "工作空间主导航" : "Workspace navigation"}
            className="hidden flex-col items-center justify-between border-r border-line bg-surface-2 py-3 desk:flex"
          >
            <div className="flex flex-col items-center gap-1">
              <div className="mb-2 grid size-8 place-items-center rounded-sm border border-line bg-surface">
                <LogoMark className="size-4.5" />
              </div>

              {sidebarItems.map((item) => {
                const active =
                  item.interactive === view || (item.id === "topics" && view === "cards");
                const clickable = Boolean(item.interactive);
                return (
                  <button
                    key={item.id}
                    type="button"
                    title={item.label}
                    aria-label={item.label}
                    aria-pressed={clickable ? active : undefined}
                    onClick={() => {
                      if (item.interactive) setView(item.interactive);
                    }}
                    className={cn(
                      "relative grid size-8.5 place-items-center rounded-lg transition-colors duration-150",
                      active
                        ? "bg-surface-3 text-terra"
                        : clickable
                          ? "text-ink-3 hover:bg-surface-3 hover:text-ink"
                          : "cursor-default text-ink-4 opacity-70",
                    )}
                  >
                    {item.icon}
                    {item.id === "topics" ? (
                      <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-jade ring-2 ring-surface-2" />
                    ) : null}
                  </button>
                );
              })}
            </div>

            <div className="flex flex-col items-center gap-2 pt-2">
              <span className="grid size-7 place-items-center rounded-full bg-brand-solid text-[11px] font-semibold text-on-brand">
                CP
              </span>
              <span className="size-2 rounded-full bg-ok" title="SSE Connected" />
            </div>
          </aside>

          {/* Right Application Frame (52px Breadcrumb Bar + Real Workspace Surface) */}
          <div className="flex min-w-0 flex-col">
            <div className="flex min-h-12 flex-wrap items-center justify-between gap-2 border-b border-line bg-surface px-3.5 py-2 desk:h-13 desk:flex-nowrap desk:gap-3 desk:px-5 desk:py-0">
              <div className="flex min-w-0 items-center gap-2 text-small text-ink-3">
                <LogoMark className="size-4.5 shrink-0 desk:hidden" />
                <span className="hidden font-medium text-ink-2 sm:inline">acme-core</span>
                <span className="hidden text-ink-4 sm:inline">/</span>
                <span className="truncate font-semibold text-ink">{crumbSection[view]}</span>
              </div>

              <div className="flex shrink-0 items-center gap-2">
                <div className="hidden h-8 w-[220px] items-center justify-between rounded-[10px] border border-line bg-surface-2 px-2.5 text-micro text-ink-4 desk:flex">
                  <span className="inline-flex items-center gap-1.5">
                    <Search className="size-3.5" aria-hidden="true" />
                    <span>{zh ? "搜索话题、应用、Agent…" : "Search topics, apps, agents…"}</span>
                  </span>
                  <kbd className="border-line-2 text-[10px]">⌘K</kbd>
                </div>
                <span className="relative hidden size-8 place-items-center rounded-lg text-ink-3 desk:grid" aria-hidden="true">
                  <Bell className="size-4" />
                  <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-terra" />
                </span>
                <span
                  className="hidden h-8 items-center gap-1.5 rounded-lg bg-brand-solid px-3 text-small font-medium text-on-brand desk:inline-flex"
                  aria-hidden="true"
                >
                  <Plus className="size-3.5" />
                  {zh ? "新话题" : "New Topic"}
                </span>
              </div>
            </div>

            {/* Active Workspace Canvas — generous 568px desktop height for authentic readability */}
            <div
              id="hero-workspace-panel"
              role="tabpanel"
              aria-labelledby={`hero-tab-${view}`}
              className="min-h-[520px] bg-surface desk:h-[568px]"
            >
              {/* VIEW 1: Real 3-Column Split Topics Page with Borderless Editorial Messages & Expandable Tool Traces */}
              {view === "topics" ? (
                <div className="grid h-full desk:grid-cols-[238px_minmax(0,1fr)_218px]">
                  {/* Column 1: Real TopicRail */}
                  <div className="hidden flex-col border-r border-line bg-surface-2 desk:flex">
                    <div className="flex items-center justify-between gap-2 border-b border-line-soft px-3 py-2.5">
                      <div className="flex items-center gap-1">
                        <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-micro font-medium text-ink">
                          {zh ? "全部 4" : "All 4"}
                        </span>
                        <span className="inline-flex items-center gap-1 rounded-pill px-2 py-0.5 text-micro text-ink-3">
                          <span className="size-1.5 rounded-full bg-terra" />
                          {zh ? "运行中" : "Live"}
                        </span>
                      </div>
                      <div className="inline-flex items-center rounded-md border border-line bg-surface p-0.5">
                        <button
                          type="button"
                          onClick={() => setView("cards")}
                          title={zh ? "切换到卡片视图" : "Cards view"}
                          className="grid size-5.5 place-items-center rounded text-ink-3 hover:text-ink"
                        >
                          <LayoutGrid className="size-3" />
                        </button>
                        <span className="grid size-5.5 place-items-center rounded bg-surface-3 text-ink">
                          <PanelLeft className="size-3" />
                        </span>
                      </div>
                    </div>

                    <div className="flex flex-1 flex-col gap-1 overflow-y-auto p-2">
                      {(Object.keys(scenarios) as ScenarioKey[]).map((key) => {
                        const item = scenarios[key];
                        const active = scenarioKey === key && !customPrompt;
                        const isDone = active ? step === MAX_STEP : key === "patrol" || key === "idempotency";
                        return (
                          <button
                            key={key}
                            type="button"
                            onClick={() => selectScenario(key)}
                            className={cn(
                              "flex flex-col gap-1.5 rounded-xl border p-2.5 text-left transition-colors duration-150",
                              active
                                ? "border-line-2 bg-surface shadow-xs"
                                : "border-transparent hover:bg-surface",
                            )}
                          >
                            <div className="flex items-start gap-2">
                              <span className="mt-0.5 shrink-0">
                                <TopicStatusIcon status={isDone ? "done" : "in_progress"} />
                              </span>
                              <div className="min-w-0 flex-1">
                                <div className="line-clamp-1 text-small font-semibold text-ink">{item.title}</div>
                                <div className="mt-0.5 line-clamp-1 text-micro text-ink-3">{item.preview}</div>
                              </div>
                            </div>
                            <div className="flex items-center justify-between pl-5">
                              <AgentAvatarStack
                                size={18}
                                agents={[
                                  { id: "beacon", name: "Beacon", running: active && step === 1 },
                                  { id: "atlas", name: "Atlas", running: active && step === 2 },
                                  { id: "forge", name: "Forge", running: active && step === 3 },
                                ]}
                              />
                              <span className="font-mono text-[10px] text-ink-4">{item.updatedAgo}</span>
                            </div>
                          </button>
                        );
                      })}
                    </div>

                    <div className="border-t border-line-soft p-2.5">
                      <div className="flex items-center justify-between rounded-xl border border-line bg-surface px-2.5 py-2 font-mono text-[11px] text-ink-2">
                        <span className="inline-flex items-center gap-1.5 truncate">
                          <StatusDot tone="ok" />
                          mac-studio-m4
                        </span>
                        <span className="shrink-0 text-ink-4">26 CLIs</span>
                      </div>
                    </div>
                  </div>

                  {/* Column 2: Real TopicConversationPane */}
                  <div className="flex min-h-0 min-w-0 flex-col justify-between bg-surface">
                    {/* Presence & Mode Header */}
                    <div className="flex items-center justify-between gap-2 border-b border-line-soft bg-surface-2 px-4 py-2">
                      <div className="flex min-w-0 items-center gap-1.5 overflow-x-auto strip-scroll">
                        <span className="inline-flex shrink-0 items-center gap-1.5 rounded-pill bg-sage-100 px-2.5 py-0.5 text-micro font-semibold text-brand-soft">
                          <span className="size-1.5 rounded-full bg-jade" />
                          {zh ? "自由讨论" : "Free Discussion"}
                        </span>

                        {CREW.map((member) => {
                          const state = presence[member.id];
                          const isWorking = state.status === "working";
                          const isSpeaking = state.status === "speaking";
                          const isDone = state.status === "done";
                          return (
                            <span
                              key={member.id}
                              className={cn(
                                "inline-flex shrink-0 items-center gap-1 rounded-pill border px-2 py-0.5 text-[11px] transition-colors",
                                isSpeaking
                                  ? "border-terra-200 bg-terra-50 text-terra-soft"
                                  : isWorking
                                    ? "border-brand-400 bg-surface text-brand-soft"
                                    : isDone
                                      ? "border-ok-line bg-surface text-ok"
                                      : "border-line-soft bg-surface text-ink-3",
                              )}
                            >
                              {isWorking ? <MosaicSpinner size={9} /> : null}
                              <span className="font-medium text-ink">{member.name}</span>
                              <span className="text-ink-4">·</span>
                              <span>{state.label}</span>
                            </span>
                          );
                        })}
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          onClick={() => setPaused((p) => !p)}
                          aria-label={paused ? (zh ? "继续播放" : "Resume") : zh ? "暂停演示" : "Pause"}
                          className="inline-flex size-6 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:text-ink"
                        >
                          {paused ? <Play className="size-2.5 fill-current" /> : <Pause className="size-2.5" />}
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            setStep(1);
                            setPaused(false);
                          }}
                          aria-label={zh ? "重播" : "Replay"}
                          className="inline-flex size-6 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:text-ink"
                        >
                          <RotateCcw className="size-2.5" />
                        </button>
                      </div>
                    </div>

                    {/* Real Message Stream: Right-aligned subtle human turn + Borderless editorial Agent turns with expandable Tool Traces */}
                    <div className="flex flex-1 flex-col gap-3.5 overflow-y-auto px-4 py-3.5 sm:px-5">
                      <div className="flex justify-end">
                        <div className="max-w-[84%] rounded-2xl rounded-tr-sm bg-surface-3 px-3.5 py-2 text-body leading-[1.55] text-ink">
                          {displayPrompt}
                        </div>
                      </div>

                      <div className="flex flex-col divide-y divide-line-soft">
                        {scenario.turns.map((turn) => {
                          const member = CREW.find((c) => c.id === turn.sender)!;
                          const visible = step >= turn.appearAtStep;
                          const traceOpen = openTraceId === turn.id;
                          return (
                            <div
                              key={`${scenario.id}-${turn.id}`}
                              aria-hidden={!visible}
                              className={cn(
                                "flex items-start gap-3 py-2.5 first:pt-0 transition-[opacity,transform] duration-500 ease-ease",
                                visible ? "translate-y-0 opacity-100" : "pointer-events-none translate-y-1.5 opacity-0",
                              )}
                            >
                              <div className="mt-0.5 shrink-0">
                                <AgentMark
                                  agentId={member.id}
                                  name={member.name}
                                  size={26}
                                  expression={visible && step === turn.appearAtStep ? "happy" : "idle"}
                                  showTitle={false}
                                />
                              </div>

                              <div className="min-w-0 flex-1">
                                {/* Authentic MessageHeader */}
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <div className="flex items-center gap-1.5">
                                    <span className="text-body font-semibold text-ink">{member.name}</span>
                                    <span className="inline-flex items-center gap-1 rounded-pill border border-line-soft bg-surface-2 px-1.5 py-px text-[10.5px] text-ink-3">
                                      <RuntimeLogo tool={member.tool} className="size-3" />
                                      <span>{member.toolLabel}</span>
                                    </span>
                                    <span className="font-mono text-[10.5px] tabular-nums text-ink-4">{turn.time}</span>
                                  </div>
                                  <span className="rounded-pill border border-line bg-surface-2 px-2 py-px font-mono text-[10.5px] text-ink-2">
                                    {turn.resultChip}
                                  </span>
                                </div>

                                {/* Authentic Collapsible RunActivity / Tool Trace */}
                                <div className="mt-1">
                                  <button
                                    type="button"
                                    disabled={!visible}
                                    tabIndex={visible ? 0 : -1}
                                    aria-expanded={traceOpen}
                                    onClick={() => setOpenTraceId(traceOpen ? null : turn.id)}
                                    className="group/tr inline-flex items-center gap-1.5 rounded-xs py-0.5 text-tiny text-ink-3 transition-colors hover:text-ink"
                                  >
                                    <Check className="size-3 text-ok" aria-hidden="true" />
                                    <span className="font-mono text-[11px]">{turn.traceSummary}</span>
                                    <ChevronRight
                                      className={cn(
                                        "size-3 text-ink-4 transition-transform duration-150",
                                        traceOpen && "rotate-90",
                                      )}
                                      aria-hidden="true"
                                    />
                                  </button>

                                  {traceOpen ? (
                                    <div className="mt-1.5 ms-1 flex flex-col gap-1.5 border-s border-line-2 ps-3 animate-rise">
                                      {turn.tools.map((tool, tIdx) => (
                                        <div key={`${turn.id}-tool-${tIdx}`} className="flex flex-col gap-1">
                                          <div className="flex items-center gap-1.5 font-mono text-[11px] text-ink-2">
                                            <Terminal className="size-3 shrink-0 text-ink-4" aria-hidden="true" />
                                            <span className="font-semibold text-ink">{tool.name}</span>
                                            <span className="min-w-0 flex-1 truncate text-ink-3">{tool.summary}</span>
                                            <Check className="size-3 shrink-0 text-ok" aria-hidden="true" />
                                            <span className="shrink-0 text-ink-4">{tool.duration}</span>
                                          </div>
                                          {tool.output ? (
                                            <div className="overflow-x-auto rounded-lg border border-code-line bg-code-bg px-2.5 py-1.5 font-mono text-[10.5px] leading-[1.6] text-code-fg">
                                              {tool.output.lines.map((line, lIdx) => (
                                                <div
                                                  key={lIdx}
                                                  className={cn(
                                                    "whitespace-pre",
                                                    line.tone === "add" && "bg-code-add px-1 text-jade",
                                                    line.tone === "del" && "bg-code-del px-1 text-code-del-fg",
                                                    line.tone === "ok" && "text-jade",
                                                    line.tone === "muted" && "text-code-muted",
                                                  )}
                                                >
                                                  {line.text}
                                                </div>
                                              ))}
                                            </div>
                                          ) : null}
                                        </div>
                                      ))}
                                    </div>
                                  ) : null}
                                </div>

                                {/* Borderless Editorial Agent Prose */}
                                <p className="m-0 mt-1 text-body leading-[1.6] text-ink-2">{turn.text}</p>

                                {/* Subtopic Conclusion Pill */}
                                {turn.subtopic ? (
                                  <div className="mt-2 inline-flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface-2 px-2.5 py-1.5 text-micro">
                                    <CornerDownRight className="size-3 text-brand-500" aria-hidden="true" />
                                    <span className="font-medium text-ink">{turn.subtopic.title}</span>
                                    <span className="font-mono text-[10.5px] text-ok">{turn.subtopic.result}</span>
                                  </div>
                                ) : null}
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    {/* Real Bottom Composer Bar */}
                    <div className="border-t border-line-soft bg-surface-2 px-4 py-2.5 sm:px-5">
                      <form
                        onSubmit={handleSendCustom}
                        className="flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-1.5 focus-within:border-brand-400"
                      >
                        <input
                          type="text"
                          value={draft}
                          onChange={(e) => setDraft(e.target.value)}
                          placeholder={zh ? "试着发一句话给小队，回车触发自由讨论…" : "Message the room and press Enter…"}
                          className="w-full bg-transparent text-[16px] text-ink outline-none placeholder:text-ink-4 desk:text-small"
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

                  {/* Column 3: Real TopicDetail Inspector Rail */}
                  <aside className="hidden flex-col gap-3.5 border-l border-line bg-surface-2 p-3.5 desk:flex">
                    <div className="flex items-center gap-1.5">
                      <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2.5 py-1 text-micro font-medium text-ink">
                        <TopicStatusIcon status={step === MAX_STEP ? "done" : "in_progress"} />
                        {step === MAX_STEP ? (zh ? "已完成" : "Done") : zh ? "进行中" : "In Progress"}
                      </span>
                      <span className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface px-2 py-1 text-micro text-ink-2">
                        <Globe className="size-3 text-ink-3" aria-hidden="true" />
                        {zh ? "公开" : "Public"}
                      </span>
                    </div>

                    <div className="border-t border-line-soft pt-3">
                      <div className="mb-2 text-micro font-medium text-ink-3">{zh ? "参与者" : "Participants"}</div>
                      <div className="flex flex-col gap-2">
                        {CREW.map((member) => {
                          const st = presence[member.id];
                          return (
                            <div key={member.id} className="flex items-center justify-between gap-2 text-tiny">
                              <span className="inline-flex min-w-0 items-center gap-2 text-ink">
                                <AgentMark agentId={member.id} name={member.name} size={20} showTitle={false} />
                                <span className="truncate font-medium">{member.name}</span>
                              </span>
                              <span
                                className={cn(
                                  "shrink-0 text-[10.5px]",
                                  st.status === "working"
                                    ? "text-brand-soft"
                                    : st.status === "speaking"
                                      ? "text-terra-soft"
                                      : st.status === "done"
                                        ? "text-ok"
                                        : "text-ink-4",
                                )}
                              >
                                {st.label}
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    <div className="border-t border-line-soft pt-3">
                      <div className="mb-2 text-micro font-medium text-ink-3">{zh ? "子话题" : "Subtopics"}</div>
                      <div className="rounded-lg border border-line bg-surface px-2.5 py-2">
                        <div className="flex items-center gap-1.5 text-micro font-medium text-ink">
                          <StatusDot tone="ok" />
                          <span className="truncate">{scenario.subtopicTitle}</span>
                        </div>
                        <div className="mt-1 font-mono text-[10px] text-ink-3">Forge · Codex · Done</div>
                      </div>
                    </div>

                    <div className="border-t border-line-soft pt-3">
                      <div className="mb-2 text-micro font-medium text-ink-3">{zh ? "关联产出" : "Linked Outputs"}</div>
                      <div className="flex flex-col gap-1.5 font-mono text-[11px] text-ink-2">
                        {scenario.resources.map((res) => (
                          <span
                            key={res}
                            className="inline-flex items-center gap-1.5 truncate rounded-lg border border-line-soft bg-surface px-2.5 py-1.5"
                          >
                            <FileCode2 className="size-3 shrink-0 text-brand-500" aria-hidden="true" />
                            <span className="truncate">{res}</span>
                          </span>
                        ))}
                      </div>
                    </div>

                    <div className="mt-auto flex flex-col gap-1.5 border-t border-line-soft pt-3">
                      <button
                        type="button"
                        onClick={() => setView("apps")}
                        className="flex w-full items-center justify-between rounded-lg border border-line bg-surface px-2.5 py-2 text-micro font-medium text-ink-2 transition-colors hover:border-brand-400 hover:text-ink"
                      >
                        <span className="inline-flex items-center gap-1.5">
                          <Rocket className="size-3 text-terra" aria-hidden="true" />
                          {zh ? "查看发布快照" : "Inspect Release"}
                        </span>
                        <span>→</span>
                      </button>
                    </div>
                  </aside>
                </div>
              ) : null}

              {/* VIEW 2: Real Topics Cards Wall (PodGents Signature Tiled Multi-Topic Canvas) */}
              {view === "cards" ? (
                <div className="flex h-full flex-col bg-sunken p-4 sm:p-5">
                  <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5">
                      <span className="rounded-pill bg-brand-solid px-2.5 py-1 text-micro font-medium text-on-brand">
                        {zh ? "活跃话题 4" : "Active 4"}
                      </span>
                      <span className="rounded-pill border border-line bg-surface px-2.5 py-1 text-micro text-ink-2">
                        {zh ? "2 个 Agent 执行中" : "2 Agents Running"}
                      </span>
                    </div>
                    <button
                      type="button"
                      onClick={() => setView("topics")}
                      className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 py-1 text-micro font-medium text-ink-2 hover:text-ink"
                    >
                      <PanelLeft className="size-3" />
                      {zh ? "切回分栏视图" : "Split View"}
                    </button>
                  </div>

                  <div className="grid flex-1 gap-3.5 sm:grid-cols-2">
                    {[
                      {
                        key: "outage" as ScenarioKey,
                        title: scenarios.outage.title,
                        tag: scenarios.outage.tag,
                        status: "in_progress" as const,
                        runningAgent: "Atlas",
                        toolLine: "edit server/pool.go (+6 -2) · go test ./server/...",
                        summary: scenarios.outage.turns[1]!.text,
                        chips: ["payment-api · v16", "4/4 Ready"],
                      },
                      {
                        key: "feature" as ScenarioKey,
                        title: scenarios.feature.title,
                        tag: scenarios.feature.tag,
                        status: "in_progress" as const,
                        runningAgent: "Forge",
                        toolLine: "go test -race ./billing/... · 42/42 passed",
                        summary: scenarios.feature.turns[1]!.text,
                        chips: ["PR #189", "staging · v29"],
                      },
                      {
                        key: "patrol" as ScenarioKey,
                        title: scenarios.patrol.title,
                        tag: "Auto-Ops",
                        status: "done" as const,
                        runningAgent: null,
                        toolLine: "podgents app config save-and-restart --app gateway-edge --env prod --file pool.json",
                        summary: scenarios.patrol.turns[2]!.text,
                        chips: ["sg-prod", "P99 21ms · OK"],
                      },
                      {
                        key: "idempotency" as ScenarioKey,
                        title: scenarios.idempotency.title,
                        tag: scenarios.idempotency.tag,
                        status: "done" as const,
                        runningAgent: null,
                        toolLine: "Atlas → Forge → Beacon · 3 handoffs · 0 conflicts",
                        summary: scenarios.idempotency.turns[1]!.text,
                        chips: ["PR #178", "cn-hangzhou"],
                      },
                    ].map((card, idx) => (
                      <button
                        key={idx}
                        type="button"
                        onClick={() => selectScenario(card.key)}
                        className="group flex flex-col justify-between rounded-2xl border border-line bg-surface p-4 text-left transition-all duration-150 hover:-translate-y-0.5 hover:border-brand-400 hover:shadow-sm"
                      >
                        <div className="flex flex-col gap-2">
                          <div className="flex items-start justify-between gap-2">
                            <div className="flex items-center gap-2">
                              <TopicStatusIcon status={card.status} />
                              <span className="text-body font-semibold text-ink group-hover:text-brand-soft">
                                {card.title}
                              </span>
                            </div>
                            <span
                              className={cn(
                                "shrink-0 rounded-pill px-2 py-0.5 font-mono text-[10px]",
                                card.tag === "Auto-Ops"
                                  ? "bg-ok-bg text-ok"
                                  : "bg-sage-100 text-brand-soft",
                              )}
                            >
                              {card.tag}
                            </span>
                          </div>

                          <div className="flex items-center gap-1.5 rounded-lg border border-line-soft bg-surface-2 px-2.5 py-1.5 font-mono text-[11px] text-ink-3">
                            {card.runningAgent ? (
                              <MosaicSpinner size={11} />
                            ) : (
                              <Check className="size-3 text-ok" aria-hidden="true" />
                            )}
                            <span className="truncate">{card.toolLine}</span>
                          </div>

                          <p className="m-0 line-clamp-2 text-small leading-[1.55] text-ink-2">
                            {card.summary}
                          </p>
                        </div>

                        <div className="mt-3 flex items-center justify-between gap-2 border-t border-line-soft pt-2.5">
                          <AgentAvatarStack
                            size={20}
                            agents={[
                              { id: "beacon", name: "Beacon" },
                              { id: "atlas", name: "Atlas", running: card.runningAgent === "Atlas" },
                              { id: "forge", name: "Forge", running: card.runningAgent === "Forge" },
                            ]}
                          />
                          <div className="flex items-center gap-1.5 font-mono text-[10.5px] text-ink-3">
                            {card.chips.map((c) => (
                              <span key={c} className="rounded-md bg-surface-3 px-1.5 py-0.5">
                                {c}
                              </span>
                            ))}
                          </div>
                        </div>
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}

              {/* VIEW 3: Real Spatial Console with Multi-Zone Canvas & Floating Frosted-Glass ConsoleDesktopDock */}
              {view === "console" ? (
                <div className="console-desktop-canvas flex h-full flex-col justify-between p-4 sm:p-5">
                  <div className="console-zone-surface flex flex-1 flex-col justify-between rounded-[18px] p-4 sm:p-5">
                    <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span
                          className="size-2 rounded-full"
                          style={{
                            background:
                              activeConsoleZone === "focus"
                                ? "var(--terra)"
                                : activeConsoleZone === "monitoring"
                                  ? "var(--jade)"
                                  : "var(--sky)",
                          }}
                        />
                        <span className="text-body-lg font-semibold text-ink">
                          {activeConsoleZone === "focus"
                            ? zh
                              ? "聚焦区 · 活跃研发与交付"
                              : "Focus Zone · Active Delivery"
                            : activeConsoleZone === "monitoring"
                              ? zh
                                ? "监控区 · 多集群实时指标"
                                : "Monitoring · Multi-Cluster Telemetry"
                              : zh
                                ? "基础设施 · 机器与集群水位"
                                : "Infrastructure · Hosts & Clusters"}
                        </span>
                      </div>
                      <Badge variant="ok" size="sm">
                        {zh ? "全链路健康 · 0 阻塞" : "All Systems Healthy"}
                      </Badge>
                    </div>

                    <div className="grid flex-1 gap-3.5 desk:grid-cols-[0.95fr_1.05fr]">
                      <div className="flex flex-col gap-3">
                        <div className="console-widget-card rounded-xl p-3.5">
                          <div className="mb-2 flex items-center justify-between text-micro text-ink-3">
                            <span>{zh ? "在线智能体与配额" : "Running Agents & Quota"}</span>
                            <span className="font-mono text-ok">3/3 Online</span>
                          </div>
                          <div className="flex flex-col gap-2">
                            {CREW.map((m, i) => (
                              <div key={m.id} className="flex items-center justify-between gap-2 text-small">
                                <span className="inline-flex items-center gap-2">
                                  <AgentMark agentId={m.id} name={m.name} size={22} expression={i === 1 ? "working" : "idle"} />
                                  <span className="font-medium text-ink">{m.name}</span>
                                  <RuntimeLogo tool={m.tool} className="size-3.5" />
                                </span>
                                <span className="font-mono text-[11px] text-ink-3">
                                  {i === 0 ? "5h · 14%" : i === 1 ? "5h · 42%" : "5h · 18%"}
                                </span>
                              </div>
                            ))}
                          </div>
                        </div>

                        <div className="grid grid-cols-2 gap-3">
                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="font-mono text-small font-semibold text-ink">payment-api</span>
                              <StatusDot tone="ok" />
                            </div>
                            <div className="mt-1.5 font-mono text-heading-sm font-bold text-ink">4/4 Ready</div>
                            <div className="mt-0.5 font-mono text-[11px] text-ink-3">cn-hz · sg-prod · v16</div>
                          </div>

                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="text-small font-semibold text-ink">{zh ? "缓存命中率" : "Cache Hit"}</span>
                              <StatusDot tone="ok" />
                            </div>
                            <div className="mt-1.5 font-mono text-heading-sm font-bold text-ok">91.4%</div>
                            <div className="mt-0.5 font-mono text-[11px] text-ink-3">1.84M tokens / 24h</div>
                          </div>
                        </div>
                      </div>

                      <MetricChart
                        title={zh ? "双集群网关 P99 延迟 (ms)" : "Multi-Cluster Gateway P99 (ms)"}
                        series={chartSeries}
                        unit="number"
                        height={252}
                        className="console-widget-card border-line"
                      />
                    </div>
                  </div>

                  {/* Authentic Floating ConsoleDesktopDock */}
                  <div className="mt-3.5 flex justify-center">
                    <div className="console-dock-glass inline-flex items-center gap-1 rounded-pill px-2 py-1.5">
                      {(
                        [
                          { id: "focus", label: zh ? "聚焦" : "Focus", count: 4, dot: "var(--terra)" },
                          { id: "monitoring", label: zh ? "监控" : "Monitoring", count: 3, dot: "var(--jade)" },
                          { id: "infra", label: zh ? "基础设施" : "Infra", count: 5, dot: "var(--sky)" },
                        ] as const
                      ).map((zone) => {
                        const active = activeConsoleZone === zone.id;
                        return (
                          <button
                            key={zone.id}
                            type="button"
                            onClick={() => setActiveConsoleZone(zone.id)}
                            className={cn(
                              "inline-flex h-7 items-center gap-1.5 rounded-pill px-3 text-tiny font-medium transition-colors",
                              active ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:bg-surface-3 hover:text-ink",
                            )}
                          >
                            <span
                              className="size-1.5 rounded-full"
                              style={{ background: active ? "currentColor" : zone.dot }}
                            />
                            <span>{zone.label}</span>
                            <span className={cn("font-mono text-[10px]", active ? "opacity-80" : "text-ink-4")}>
                              {zone.count}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              ) : null}

              {/* VIEW 4: Real AppDetailPage Workbench inside AppFrame */}
              {view === "apps" ? (
                <div className="flex h-full flex-col justify-between p-4 sm:p-5">
                  <div className="flex flex-col gap-4">
                    <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line pb-3.5">
                      <div className="flex items-center gap-3">
                        <AppMark size={38} />
                        <div>
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-mono text-title font-bold text-ink">payment-api</span>
                            <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-0.5 font-mono text-micro text-ink-2">
                              <GitBranch className="size-3 text-ink-4" />
                              podgents/payment-api · main
                            </span>
                          </div>
                        </div>
                      </div>
                      <div className="flex items-center gap-2">
                        <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-1 text-micro font-medium text-ink-2">
                          <AgentAvatar who="beacon" size={18} state="done" />
                          <span>Beacon</span>
                        </span>
                        <span className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-2.5 py-1 font-mono text-small font-medium text-ink">
                          <StatusDot tone="ok" />
                          prod
                        </span>
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line bg-surface-2 px-4 py-3">
                      <div className="flex flex-wrap items-center gap-2.5 font-mono text-small">
                        <StatusDot tone="ok" />
                        <span className="font-bold text-ink">payment-api · v16</span>
                        <span className="text-ink-4">commit a4d91c7</span>
                        <span className="inline-flex items-center gap-1 rounded-pill bg-sage-100 px-2.5 py-0.5 text-micro text-brand-soft">
                          <Lock className="size-3" aria-hidden="true" />
                          Image Digest + AES-256 Env
                        </span>
                      </div>
                      <Badge variant="ok" size="sm">
                        4/4 Pods Ready
                      </Badge>
                    </div>

                    <div className="grid gap-4 sm:grid-cols-2">
                      {[
                        { cluster: "cn-hangzhou", pods: ["payment-api-v16-x92k", "payment-api-v16-m41q"] },
                        { cluster: "sg-prod", pods: ["payment-api-v16-p81z", "payment-api-v16-k27l"] },
                      ].map((cl) => (
                        <div key={cl.cluster} className="rounded-xl border border-line bg-surface-2 p-4">
                          <div className="mb-3 flex items-center justify-between font-mono text-small">
                            <span className="inline-flex items-center gap-1.5 font-semibold text-ink">
                              <Server className="size-3.5 text-brand-500" />
                              {cl.cluster}
                            </span>
                            <span className="inline-flex items-center gap-1 text-ok">
                              <CheckCircle2 className="size-3.5" aria-hidden="true" />
                              2/2 Ready
                            </span>
                          </div>
                          <div className="flex flex-col gap-2">
                            {cl.pods.map((pod) => (
                              <div
                                key={pod}
                                className="flex items-center justify-between gap-2 rounded-lg border border-line-soft bg-surface px-3 py-2 font-mono text-tiny text-ink"
                              >
                                <span className="inline-flex min-w-0 items-center gap-2">
                                  <StatusDot tone="ok" />
                                  <span className="truncate">{pod}</span>
                                </span>
                                <span className="shrink-0 text-ink-3">140m · 368Mi</span>
                              </div>
                            ))}
                          </div>
                        </div>
                      ))}
                    </div>

                    <div className="overflow-x-auto rounded-xl border border-code-line bg-code-bg px-4 py-3 font-mono text-tiny leading-[1.7] text-code-fg">
                      <div className="text-code-muted">14:24:01 [cn-hangzhou/payment-api-v16-x92k] async db pool ready (max_conns=64, 14ms)</div>
                      <div className="text-jade">14:24:02 [sg-prod/payment-api-v16-p81z] /readyz 200 OK · traffic 100% shifted · p99=19.8ms</div>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line-soft pt-3 text-small text-ink-3">
                    <span className="inline-flex items-center gap-3 font-mono text-micro">
                      <span className="inline-flex items-center gap-1"><SlidersHorizontal className="size-3" />AES-256-GCM</span>
                      <span className="inline-flex items-center gap-1"><ScrollText className="size-3" />Live SSE Logs</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => setView("topics")}
                      className="shrink-0 font-medium text-brand-soft hover:underline"
                    >
                      {zh ? "返回话题 →" : "Back to Topics →"}
                    </button>
                  </div>
                </div>
              ) : null}

              {/* VIEW 5: Real AutoOpsView inside AppFrame */}
              {view === "monitoring" ? (
                <div className="flex h-full flex-col justify-between gap-4 p-4 sm:p-5">
                  <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                    {[
                      { label: zh ? "守护对象" : "Guarded", val: "12", tone: "text-ink" },
                      { label: zh ? "活跃事件" : "Active Incidents", val: "0", tone: "text-ink" },
                      { label: zh ? "24h 自动闭环" : "Resolved (24h)", val: "9", tone: "text-ok" },
                      { label: zh ? "自治动作" : "Autonomous Actions", val: "34", tone: "text-brand-soft" },
                    ].map((kpi) => (
                      <div key={kpi.label} className="rounded-xl border border-line bg-surface-2 px-3.5 py-2.5">
                        <div className="text-micro text-ink-3">{kpi.label}</div>
                        <div className={cn("mt-0.5 font-mono text-heading font-bold tabular-nums", kpi.tone)}>
                          {kpi.val}
                        </div>
                      </div>
                    ))}
                  </div>

                  <div className="grid flex-1 gap-4 desk:grid-cols-[1.15fr_0.85fr]">
                    <MetricChart
                      title={zh ? "Auto-Ops 实时延迟监控 (ms)" : "Auto-Ops Live Latency (ms)"}
                      series={chartSeries}
                      unit="number"
                      height={264}
                      className="border-line bg-surface-2"
                    />
                    <div className="flex flex-col gap-2.5 rounded-xl border border-line bg-surface-2 p-4">
                      <div className="flex items-center justify-between">
                        <span className="inline-flex items-center gap-2 text-body font-semibold text-ink">
                          <AgentAvatar who="beacon" size={24} state="done" />
                          Beacon
                        </span>
                        <Pill tone="ok" size="sm">
                          {zh ? "正常值守" : "On Duty"}
                        </Pill>
                      </div>
                      {[
                        { t: "02:18:04", cmd: "app instances", msg: zh ? "sg-prod P99 恢复 21ms，告警解除" : "sg-prod P99 settled at 21ms · resolved" },
                        { t: "02:15:19", cmd: "app config save-and-restart", msg: zh ? "加密配置快照 max_conns=64 滚动生效" : "Rolled encrypted snapshot max_conns=64" },
                        { t: "02:14:05", cmd: "app logs --tail", msg: zh ? "告警自动唤醒 Beacon 抓取容器现场" : "Alert woke Beacon to inspect live pods" },
                      ].map((row) => (
                        <div key={row.t} className="flex items-start gap-2.5 rounded-lg border border-line-soft bg-surface px-3 py-2.5 text-small">
                          <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-ok" aria-hidden="true" />
                          <div className="min-w-0">
                            <div className="text-ink">{row.msg}</div>
                            <div className="mt-0.5 flex items-center gap-2 font-mono text-[10.5px] text-ink-4">
                              <span>{row.t}</span>
                              <span>·</span>
                              <span className="text-brand-soft">{row.cmd}</span>
                            </div>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              ) : null}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
