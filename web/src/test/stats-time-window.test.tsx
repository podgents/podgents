import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { ResourceCard } from "@/components/stats/ResourceCard";
import { StatCards } from "@/components/stats/StatCards";
import { TokenStackChart } from "@/components/stats/TokenStackChart";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { parseRoute } from "@/lib/router";
import {
  localDayKey,
  rangeDays,
  resolveStatsRange,
  statsCsvFilename,
  statsSearchParams,
  zonedDayStart,
  type StatsOverview,
  type StatsSeries,
  type StatsTokens,
} from "@/lib/stats";
import { MISSING_VALUE, formatStatsPercent, formatTokenAmount, niceAxisMax, tokenChartData } from "@/lib/statsFormat";

/**
 * Automated checks for the web stats page.
 *
 * Verify invariants: absolute UTC half-open ranges, no cache double-counting,
 * timezone/language-invariant results, and routability; missing values are not zero.
 */

function tokens(partial: Partial<StatsTokens> = {}): StatsTokens {
  return {
    input_including_cache: null,
    output: null,
    total: null,
    cache_read: null,
    cache_creation: null,
    attempts: 0,
    usage_samples: 0,
    completeness: "complete",
    ...partial,
  };
}

function overview(partial: Partial<StatsOverview> = {}): StatsOverview {
  const runsBase = {
    total: 0,
    succeeded: 0,
    failed: 0,
    unknown: 0,
    in_flight: 0,
    waiting: 0,
    terminal: 0,
    success_rate: null,
    wait_ms: { ms: null, sample: 0 },
    run_ms: { ms: null, sample: 0 },
    no_reply: 0,
    tokens: tokens(),
    completeness: "complete" as const,
  };
  return {
    generated_at: "2026-11-03T02:45:00Z",
    range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
    filters: {},
    scope: { runs: "member_visible_topics", delivery: "all_apps" },
    runs: runsBase,
    releases: {
      total: 0,
      succeeded: 0,
      partial: 0,
      failed: 0,
      in_flight: 0,
      terminal: 0,
      rollbacks: 0,
      retries: 0,
      success_rate: null,
      duration_ms: { ms: null, sample: 0 },
      completeness: "complete",
    },
    resources: resources(),
    attention: [],
    completeness: "complete",
    ...partial,
  };
}

function resources(partial: Partial<StatsOverview["resources"]> = {}): StatsOverview["resources"] {
  return {
    machines_total: 5,
    machines_online: 4,
    instances: { total: 10, healthy: 9, stale: false, completeness: "complete" },
    cpu_cores_used: null,
    memory_bytes_used: null,
    cpu_unit: "cores",
    memory_unit: "bytes",
    sample_stale: false,
    sample_reason: "not_sampled",
    sample_targets_total: 0,
    sample_targets_sampled: 0,
    completeness: "missing",
    ...partial,
  };
}

function wrap(node: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("统计时间窗", () => {
  it("近 7 天是含今天在内的 7 个本地日历日，上界取现在", () => {
    const now = new Date("2026-11-03T02:45:00Z"); // Asia/Shanghai 10:45
    const range = resolveStatsRange("7d", "Asia/Shanghai", now);
    expect(range.from.toISOString()).toBe("2026-10-27T16:00:00.000Z"); // 10/28 00:00 +08
    expect(range.to.toISOString()).toBe("2026-11-03T02:45:00.000Z");
    expect(range.bucket).toBe("day");
  });

  it("同样的范围换时区只改边界，不改变时长", () => {
    const now = new Date("2026-11-03T02:45:00Z");
    const shanghai = resolveStatsRange("7d", "Asia/Shanghai", now);
    const utc = resolveStatsRange("7d", "UTC", now);
    expect(shanghai.from.toISOString()).not.toBe(utc.from.toISOString());
    expect(rangeDays({ from: shanghai.from.toISOString(), to: shanghai.to.toISOString() })).toBe(7);
    expect(rangeDays({ from: utc.from.toISOString(), to: utc.to.toISOString() })).toBe(7);
  });

  it("自定义范围是半开区间：包含结束当天，且今天是小时桶", () => {
    const range = resolveStatsRange("custom", "Asia/Shanghai", new Date(), { from: "2026-10-28", to: "2026-10-31" });
    expect(range.from.toISOString()).toBe("2026-10-27T16:00:00.000Z");
    expect(range.to.toISOString()).toBe("2026-10-31T16:00:00.000Z");
    expect(range.bucket).toBe("day");
    const single = resolveStatsRange("custom", "Asia/Shanghai", new Date(), { from: "2026-10-28", to: "2026-10-28" });
    expect(single.bucket).toBe("hour");
  });

  it("夏令时切换日仍落在真实的本地零点", () => {
    // 2026-03-08: US DST starts; the day has only 23 hours.
    const start = zonedDayStart("2026-03-08", "America/New_York");
    const next = zonedDayStart("2026-03-09", "America/New_York");
    expect(start.toISOString()).toBe("2026-03-08T05:00:00.000Z");
    expect(next.toISOString()).toBe("2026-03-09T04:00:00.000Z");
    expect((next.getTime() - start.getTime()) / 3_600_000).toBe(23);
  });

  it("今天按显示时区的日历日计算", () => {
    const now = new Date("2026-11-03T02:45:00Z");
    expect(localDayKey(now, "Asia/Shanghai")).toBe("2026-11-03");
    expect(localDayKey(now, "America/Los_Angeles")).toBe("2026-11-02");
    // 2026-11-03: Los Angeles is on standard time (UTC-8), so local midnight is 08:00Z.
    expect(resolveStatsRange("today", "America/Los_Angeles", now).from.toISOString()).toBe("2026-11-02T08:00:00.000Z");
  });
});

describe("统计查询与导出", () => {
  it("查询参数带绝对时间、时区与筛选，空筛选不出现", () => {
    const range = resolveStatsRange("7d", "Asia/Shanghai", new Date("2026-11-03T02:45:00Z"));
    const params = statsSearchParams({ range, timeZone: "Asia/Shanghai", filters: {}, bucket: "day" });
    expect(params.get("from")).toBe("2026-10-27T16:00:00.000Z");
    expect(params.get("to")).toBe("2026-11-03T02:45:00.000Z");
    expect(params.get("tz")).toBe("Asia/Shanghai");
    expect(params.get("bucket")).toBe("day");
    expect(params.get("project_id")).toBeNull();

    const filtered = statsSearchParams({ range, timeZone: "UTC", filters: { agentId: "a-1", tool: "codex" } });
    expect(filtered.get("agent_id")).toBe("a-1");
    expect(filtered.get("tool")).toBe("codex");
    expect(filtered.get("bucket")).toBeNull();
  });

  it("导出文件名只带日期，不含毫秒时间戳", () => {
    const range = resolveStatsRange("7d", "UTC", new Date("2026-11-03T02:45:00Z"));
    expect(statsCsvFilename("runs", range)).toBe("podgents-stats-runs-2026-10-28_2026-11-03.csv");
  });
});

describe("用量与缺失值", () => {
  it("缓存是输入的子项，合计 = 输入 + 输出，不重复加缓存", () => {
    const data = tokenChartData([
      {
        start: "2026-11-01T16:00:00Z",
        end: "2026-11-02T16:00:00Z",
        label: "2026-11-02",
        runs: 3,
        succeeded: 3,
        failed: 0,
        in_flight: 0,
        tokens: tokens({ input_including_cache: 2_310_000, cache_read: 2_000_000, output: 190_000, total: 2_500_000, attempts: 3, usage_samples: 3 }),
        completeness: "complete",
      },
    ]);
    expect(data[0]?.cacheRead).toBe(2_000_000);
    expect(data[0]?.otherInput).toBe(310_000);
    expect(data[0]?.total).toBe(2_500_000);
  });

  it("没有回报的桶不当零，也不画成 0", () => {
    const data = tokenChartData([
      {
        start: "2026-11-01T16:00:00Z",
        end: "2026-11-02T16:00:00Z",
        label: "2026-11-02",
        runs: 2,
        succeeded: 1,
        failed: 1,
        in_flight: 0,
        tokens: tokens({ attempts: 2, usage_samples: 0, completeness: "missing" }),
        completeness: "missing",
      },
    ]);
    expect(data[0]?.missing).toBe(true);
    expect(data[0]?.total).toBeNull();
    expect(data[0]?.cacheRead).toBeNull();
  });

  it('零分母显示「—」而不是 0%', () => {
    expect(formatStatsPercent(null, "zh-CN")).toBe(MISSING_VALUE);
    expect(formatStatsPercent(0, "zh-CN")).toBe("0%");
    expect(formatStatsPercent(94.2, "zh-CN")).toBe("94.2%");
  });

  it("Token 数量按百万/千分挡，0 是真实 0", () => {
    expect(formatTokenAmount(18_600_000, "zh-CN")).toBe("18.6M");
    expect(formatTokenAmount(3_310_000, "zh-CN")).toBe("3.31M");
    expect(formatTokenAmount(0, "zh-CN")).toBe("0");
    expect(formatTokenAmount(null, "zh-CN")).toBe(MISSING_VALUE);
  });

  it("坐标轴上限是可读的整倍数", () => {
    const { max, ticks } = niceAxisMax([3.31, 2.5, 0.19]);
    expect(max).toBe(4);
    expect(ticks).toEqual([0, 1, 2, 3, 4]);
    expect(niceAxisMax([]).ticks).toEqual([0, 0.25, 0.5, 0.75, 1]);
  });
});

describe("统计页渲染", () => {
  it("零分母与无权限分别呈现，不填 0", () => {
    render(wrap(<StatCards overview={overview({ resources: { ...overview().resources, instances: { total: null, healthy: null, stale: false, completeness: "missing", reason: "no_app_access" } }, scope: { runs: "member_visible_topics", delivery: "no_app_access" } })} />));
    expect(screen.getByText("运行成功率")).toBeInTheDocument();
    expect(screen.getByText("尚无终态运行，分母为空")).toBeInTheDocument();
    expect(screen.getByText("无应用授权")).toBeInTheDocument();
  });

  it("较前 N 天取服务端 previous，上期为 0 时不显示增长率", () => {
    render(
      wrap(
        <StatCards
          overview={overview({
            runs: { ...overview().runs, total: 1284 },
            previous: {
              range: { from: "2026-10-20T16:00:00Z", to: "2026-10-27T16:00:00Z" },
              runs_total: 0,
              runs_total_percent: null,
              runs_success_rate: null,
              releases_total: null,
              releases_total_percent: null,
            },
          })}
        />,
      ),
    );
    expect(screen.getByText("较前 7 天")).toBeInTheDocument();
    expect(screen.getAllByText(MISSING_VALUE).length).toBeGreaterThan(0);
  });

  it("Token 卡片显示缓存子项占比", () => {
    render(
      wrap(
        <StatCards
          overview={overview({
            runs: {
              ...overview().runs,
              tokens: tokens({ input_including_cache: 18_600_000, cache_read: 13_900_000, output: 1_500_000, total: 20_100_000, attempts: 5, usage_samples: 5 }),
            },
          })}
        />,
      ),
    );
    expect(screen.getByText("18.6")).toBeInTheDocument();
    expect(screen.getByText(/含缓存读取 13\.9M（74\.7%）/)).toBeInTheDocument();
  });
});

describe("资源卡片", () => {
  it("无应用授权时实例/CPU/内存显示无授权，机器计数仍是真实值", () => {
    const base = overview();
    render(
      wrap(
        <ResourceCard
          overview={overview({
            scope: { runs: "member_visible_topics", delivery: "no_app_access" },
            resources: resources({
              instances: { total: null, healthy: null, stale: false, completeness: "missing", reason: "no_app_access" },
              sample_reason: "no_app_access",
            }),
          })}
          environments={null}
        />,
      ),
    );
    expect(screen.getByText("4 / 5")).toBeInTheDocument();
    expect(screen.getAllByText("无授权")).toHaveLength(3);
    expect(base.resources.machines_total).toBe(5);
  });

  it("有终态发布但没有回滚时显示真实的 0%（与缺数分开）", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview()}
          environments={{
            range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
            filters: {},
            dimension: "environment",
            scope: { runs: "member_visible_topics", delivery: "all_apps" },
            total: overview().runs,
            rows: [
              {
                key: "env-1",
                name: "staging",
                runs: 0,
                succeeded: 0,
                failed: 0,
                unknown: 0,
                in_flight: 0,
                terminal: 3,
                success_rate: 100,
                tokens: tokens(),
                releases: 3,
                rollbacks: 0,
              },
            ],
            completeness: "complete",
          }}
        />,
      ),
    );
    expect(screen.getByText("staging 回滚率")).toBeInTheDocument();
    expect(screen.getByText("0%")).toBeInTheDocument();
  });

  it("只有在途发布的环境回滚率是「—」而不是 0%（分母只用终态数）", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview()}
          environments={{
            range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
            filters: {},
            dimension: "environment",
            scope: { runs: "member_visible_topics", delivery: "all_apps" },
            total: overview().runs,
            rows: [
              {
                key: "env-inflight",
                name: "dev-shared",
                runs: 0,
                succeeded: 0,
                failed: 0,
                unknown: 0,
                in_flight: 2,
                terminal: 0,
                success_rate: null,
                tokens: tokens(),
                releases: 2,
                rollbacks: 0,
              },
            ],
            completeness: "complete",
          }}
        />,
      ),
    );
    expect(screen.getByText("dev-shared 回滚率")).toBeInTheDocument();
    // Row shows only "—" (no terminal denominator), never 0%.
    expect(screen.queryByText("0%")).toBeNull();
    expect(screen.getAllByText(MISSING_VALUE).length).toBeGreaterThan(0);
  });

  it("回滚率用终态数作分母：2 次回滚 / 4 次终态 = 50%（在途不计入）", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview()}
          environments={{
            range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
            filters: {},
            dimension: "environment",
            scope: { runs: "member_visible_topics", delivery: "all_apps" },
            total: overview().runs,
            rows: [
              {
                key: "env-prod",
                name: "production",
                runs: 0,
                succeeded: 0,
                failed: 0,
                unknown: 0,
                in_flight: 3,
                terminal: 4,
                success_rate: 50,
                tokens: tokens(),
                releases: 7,
                rollbacks: 2,
              },
            ],
            completeness: "complete",
          }}
        />,
      ),
    );
    expect(screen.getByText("50%")).toBeInTheDocument();
  });
});

describe("空时间序列", () => {
  it("没有运行时不画空图，给出文字说明", () => {
    render(
      wrap(
        <TokenStackChart
          series={{
            range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
            filters: {},
            timezone: "Asia/Shanghai",
            bucket: "day",
            buckets: [],
            completeness: "complete",
          }}
        />,
      ),
    );
    expect(screen.getByText("该时段没有运行")).toBeInTheDocument();
  });
});

describe("图表表格视图", () => {
  const series: StatsSeries = {
    range: { from: "2026-10-27T16:00:00Z", to: "2026-11-03T02:45:00Z" },
    filters: {},
    timezone: "Asia/Shanghai",
    bucket: "day",
    buckets: [
      {
        start: "2026-11-01T16:00:00Z",
        end: "2026-11-02T16:00:00Z",
        label: "2026-11-02",
        runs: 2,
        succeeded: 1,
        failed: 1,
        in_flight: 0,
        tokens: tokens({ attempts: 2, usage_samples: 0, completeness: "missing" }),
        completeness: "missing",
      },
      {
        start: "2026-11-02T16:00:00Z",
        end: "2026-11-03T02:45:00Z",
        label: "2026-11-03",
        runs: 1,
        succeeded: 1,
        failed: 0,
        in_flight: 0,
        tokens: tokens({ input_including_cache: 2_310_000, cache_read: 2_000_000, output: 190_000, total: 2_500_000, attempts: 1, usage_samples: 1 }),
        completeness: "complete",
      },
    ],
    completeness: "partial",
  };

  it('图表与表格共用同一份数据，缺失桶显示「—」并标注未回报', () => {
    render(wrap(<TokenStackChart series={series} />));
    expect(screen.getByText("每日 Token")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: /合计 2\.50M Token/ })).toBeInTheDocument();
    const tableButton = screen.getByText("表格").closest("button");
    expect(tableButton).not.toBeNull();
    fireEvent.click(tableButton as HTMLElement);
    expect(screen.getByText("时段")).toBeInTheDocument();
    expect(screen.getByText("2.50M")).toBeInTheDocument();
    expect(screen.getAllByText(MISSING_VALUE).length).toBeGreaterThan(0);
  });
});

describe("路由", () => {
  it("统计页是真实可达路由，不会再落到未找到", () => {
    expect(parseRoute("http://localhost/#/stats")).toEqual({ name: "stats" });
    expect(parseRoute("http://localhost/#/stats?from=x")).toEqual({ name: "stats" });
  });
});

describe("资源采样（CPU/内存）", () => {
  const sampled = (extra: Partial<StatsOverview["resources"]> = {}) =>
    resources({
      cpu_cores_used: 1.75,
      memory_bytes_used: 6 * 1024 ** 3,
      sample_sampled_at: "2026-11-03T02:44:10Z",
      sample_observed_at: "2026-11-03T02:44:20Z",
      sample_stale: false,
      sample_reason: undefined,
      sample_targets_total: 3,
      sample_targets_sampled: 3,
      completeness: "complete",
      ...extra,
    });

  it("有样本：显示数值 + 契约单位 + 采样时间，无缺失标签", () => {
    render(wrap(<ResourceCard overview={overview({ resources: sampled() })} environments={null} />));
    expect(screen.getByText("1.75")).toBeInTheDocument();
    expect(screen.getByText("核")).toBeInTheDocument();
    expect(screen.getByText("6.00")).toBeInTheDocument();
    expect(screen.getByText("GiB")).toBeInTheDocument();
    expect(screen.getAllByText(/采样于/)).toHaveLength(2);
    expect(screen.queryByText("未采集")).toBeNull();
    expect(screen.queryByText("样本已过期")).toBeNull();
    expect(screen.queryByText(/部分样本/)).toBeNull();
  });

  it("sample_stale：仍显示最后一次真实值 + 过期标记，不退回缺失也不显示 0", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview({ resources: sampled({ sample_stale: true, sample_reason: "stale" }) })}
          environments={null}
        />,
      ),
    );
    expect(screen.getByText("1.75")).toBeInTheDocument();
    expect(screen.getAllByText("样本已过期")).toHaveLength(2);
    expect(screen.queryByText("0")).toBeNull();
  });

  it("partial_sample：部分目标有样本时标 部分样本 x/y，数值照常展示", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview({
            resources: sampled({ sample_targets_sampled: 2, sample_targets_total: 3, sample_reason: "partial_sample" }),
          })}
          environments={null}
        />,
      ),
    );
    expect(screen.getAllByText("部分样本 2/3")).toHaveLength(2);
    expect(screen.getByText("1.75")).toBeInTheDocument();
  });

  it("metrics_unavailable：集群指标读不到时显示缺失文案，绝不显示 0", () => {
    render(
      wrap(
        <ResourceCard
          overview={overview({ resources: resources({ sample_reason: "metrics_unavailable" }) })}
          environments={null}
        />,
      ),
    );
    expect(screen.getAllByText("指标不可用")).toHaveLength(2);
    expect(screen.queryByText("0")).toBeNull();
    expect(screen.queryByText("0.00")).toBeNull();
  });

  it("no_samples 与 not_sampled 各自用契约原因码，不共用文案", () => {
    render(
      wrap(<ResourceCard overview={overview({ resources: resources({ sample_reason: "no_samples" }) })} environments={null} />),
    );
    expect(screen.getAllByText("无样本")).toHaveLength(2);
    expect(screen.queryByText("未采集")).toBeNull();
  });
});
