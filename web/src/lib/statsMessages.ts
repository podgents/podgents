import { useCallback } from "react";

import { useI18n } from "./i18n";
import { DEFAULT_LOCALE, type Locale } from "./messages";

/**
 * Stats page messages (zh-CN / en).
 *
 * Kept as its own table so the shared catalog stays untouched.
 * Rules match the global catalog: `en` is a complete map, and a missing key falls back to English.
 * Stable machine codes (`reason`, `code`, state enums) map to human text here and never travel to the server.
 */
const zhCN = {
  "stats.title": "统计",
  "stats.scope": "按你的可见范围统计",
  "stats.scope.allApps": "交付与资源：全部应用",
  "stats.scope.authorizedApps": "交付与资源：已授权应用",
  "stats.scope.noAccess": "交付与资源：无应用授权",

  "stats.range.today": "今天",
  "stats.range.7d": "近 7 天",
  "stats.range.30d": "近 30 天",
  "stats.range.custom": "自定义",
  "stats.range.customTitle": "自定义时间范围",
  "stats.range.from": "开始日期",
  "stats.range.to": "结束日期",
  "stats.range.apply": "应用",
  "stats.range.cancel": "取消",
  "stats.range.invalid": "结束日期不能早于开始日期",

  "stats.filter.project": "项目",
  "stats.filter.agent": "Agent",
  "stats.filter.tool": "工具",
  "stats.filter.app": "应用",
  "stats.filter.environment": "环境",
  "stats.filter.all": "全部",
  "stats.filter.chip": "{label}：{value}",
  "stats.filter.unavailable": "不可用",

  "stats.timezone": "时区",
  "stats.export": "导出 CSV",
  "stats.export.done": "已导出 {rows} 行",
  "stats.export.doneUnknown": "已导出 CSV",
  "stats.export.truncated": "已达 {rows} 行上限，导出文件为前 {rows} 行",
  "stats.export.failed": "导出失败，稍后重试",

  "stats.card.runs": "Agent 运行",
  "stats.card.compare": "较前 {days} 天",
  "stats.card.compareNone": "上期没有运行，无法计算增长率",
  "stats.card.successRate": "运行成功率",
  "stats.card.runsDetail": "已终态 {terminal} 次 · 在途 {inFlight} 次另计",
  "stats.card.noTerminal": "尚无终态运行，分母为空",
  "stats.card.latency": "平均等待 / 执行",
  "stats.card.waitDetail": "等待：入队到开始",
  "stats.card.noSamples": "没有可用样本",
  "stats.card.inputTokens": "输入 Token",
  "stats.card.cacheDetail": "含缓存读取 {cached}（{percent}）",
  "stats.card.usageMissing": "本次没有回报用量",
  "stats.card.releases": "发布",
  "stats.card.releaseDetail": "成功率 {rate} · 回滚 {rollbacks} 次",
  "stats.card.releaseNoTerminal": "尚无终态发布，分母为空",
  "stats.card.noAppAccess": "无应用授权",

  "stats.chart.title.day": "每日 Token",
  "stats.chart.title.hour": "每小时 Token",
  "stats.chart.subtitle": "百万 · 输入（含缓存读取）+ 输出",
  "stats.chart.legend.cache": "缓存读取",
  "stats.chart.legend.rest": "其余输入",
  "stats.chart.legend.output": "输出",
  "stats.chart.note": "缓存读取属于输入，不重复计入合计",
  "stats.chart.view.chart": "图表",
  "stats.chart.view.table": "表格",
  "stats.chart.total": "合计",
  "stats.chart.empty": "该时段没有运行",
  "stats.chart.notReported": "未回报",
  "stats.chart.column.bucket": "时段",
  "stats.chart.aria": "{label}：合计 {total} Token，运行 {runs} 次",

  "stats.agents.title": "各 Agent 运行次数",
  "stats.agents.subtitle": "按运行计数 · 重试合并计入",
  "stats.agents.noReply": "判断后不发言的 {count} 次调用已计入运行与用量",
  "stats.agents.waiting": "{count} 次运行仍在等待外部条件，等待时间单独统计",
  "stats.agents.empty": "该时段没有 Agent 运行",
  "stats.agents.unassigned": "未分配",

  "stats.drilldown.runs": "失败与重试的运行",
  "stats.drilldown.releases": "部分或失败的发布",

  "stats.attention.title": "需要关注",
  "stats.attention.subtitle": "点击下钻到原始记录",
  "stats.attention.empty": "没有需要关注的记录",
  "stats.attention.run_failed": "运行失败",
  "stats.attention.run_retried": "运行重试 {count} 次后成功",
  "stats.attention.release_not_succeeded": "发布未完全成功",
  "stats.attention.release_partial": "发布部分成功",
  "stats.attention.release_failed": "发布失败",
  "stats.attention.open": "打开原始记录",

  "stats.resources.title": "资源与机器",
  "stats.resources.machines": "在线机器",
  "stats.resources.instances": "实例健康",
  "stats.resources.cpu": "CPU",
  "stats.resources.memory": "内存",
  "stats.resources.stale": "证据已过期",
  "stats.resources.observedAt": "采样于 {time}",
  "stats.resources.note": "未采集、无权限、空分母与真实 0 分开显示。",
  "stats.resources.rollbackRate": "{name} 回滚率",
  "stats.resources.noDenominator": "无终态发布，分母为空",
  "stats.sample.stale": "样本已过期",
  "stats.sample.partial": "部分样本 {sampled}/{total}",

  "stats.reason.not_sampled": "未采集",
  "stats.reason.no_app_access": "无授权",
  "stats.reason.usage_not_reported": "未回报",
  "stats.reason.no_samples": "无样本",
  "stats.reason.zero_denominator": "空分母",
  "stats.reason.stale": "已过期",
  "stats.reason.metrics_unavailable": "指标不可用",
  "stats.reason.partial_sample": "部分样本",

  "stats.unit.runs": "次",
  "stats.unit.releases": "次",
  "stats.unit.cores": "核",
  "stats.unit.gib": "GiB",
  "stats.unit.days": "天",

  "stats.loading": "正在读取统计",
  "stats.empty.title": "这段时间还没有运行",
  "stats.empty.body": "换个时间范围，或在话题里发起一次运行。",
  "stats.unavailable.title": "这个实例还没有统计端点",
  "stats.unavailable.body": "控制端未提供 stats 接口，页面不展示占位数据。",
} as const;

export type StatsMessageKey = keyof typeof zhCN;

const en: Record<StatsMessageKey, string> = {
  "stats.title": "Statistics",
  "stats.scope": "Scoped to what you can see",
  "stats.scope.allApps": "Delivery and resources: all apps",
  "stats.scope.authorizedApps": "Delivery and resources: authorized apps",
  "stats.scope.noAccess": "Delivery and resources: no app access",

  "stats.range.today": "Today",
  "stats.range.7d": "Last 7 days",
  "stats.range.30d": "Last 30 days",
  "stats.range.custom": "Custom",
  "stats.range.customTitle": "Custom range",
  "stats.range.from": "Start date",
  "stats.range.to": "End date",
  "stats.range.apply": "Apply",
  "stats.range.cancel": "Cancel",
  "stats.range.invalid": "End date cannot be before the start date",

  "stats.filter.project": "Project",
  "stats.filter.agent": "Agent",
  "stats.filter.tool": "Tool",
  "stats.filter.app": "App",
  "stats.filter.environment": "Environment",
  "stats.filter.all": "All",
  "stats.filter.chip": "{label}: {value}",
  "stats.filter.unavailable": "Unavailable",

  "stats.timezone": "Time zone",
  "stats.export": "Export CSV",
  "stats.export.done": "Exported {rows} rows",
  "stats.export.doneUnknown": "CSV exported",
  "stats.export.truncated": "Export capped at {rows} rows",
  "stats.export.failed": "Export failed. Try again.",

  "stats.card.runs": "Agent runs",
  "stats.card.compare": "vs previous {days} days",
  "stats.card.compareNone": "No runs in the previous window",
  "stats.card.successRate": "Run success rate",
  "stats.card.runsDetail": "{terminal} completed · {inFlight} in flight",
  "stats.card.noTerminal": "No completed runs yet",
  "stats.card.latency": "Median wait / run",
  "stats.card.waitDetail": "Wait: queued to first attempt",
  "stats.card.noSamples": "No samples",
  "stats.card.inputTokens": "Input tokens",
  "stats.card.cacheDetail": "Includes {cached} cached ({percent})",
  "stats.card.usageMissing": "No usage reported",
  "stats.card.releases": "Releases",
  "stats.card.releaseDetail": "{rate} success · {rollbacks} rollbacks",
  "stats.card.releaseNoTerminal": "No completed releases yet",
  "stats.card.noAppAccess": "No app access",

  "stats.chart.title.day": "Daily tokens",
  "stats.chart.title.hour": "Hourly tokens",
  "stats.chart.subtitle": "Millions · input (incl. cache) + output",
  "stats.chart.legend.cache": "Cache read",
  "stats.chart.legend.rest": "Other input",
  "stats.chart.legend.output": "Output",
  "stats.chart.note": "Cache reads are part of input and never counted twice",
  "stats.chart.view.chart": "Chart",
  "stats.chart.view.table": "Table",
  "stats.chart.total": "Total",
  "stats.chart.empty": "No runs in this period",
  "stats.chart.notReported": "Not reported",
  "stats.chart.column.bucket": "Period",
  "stats.chart.aria": "{label}: {total} tokens total, {runs} runs",

  "stats.agents.title": "Runs by agent",
  "stats.agents.subtitle": "Counted per run · retries merged",
  "stats.agents.noReply": "{count} no-reply calls still counted in runs and usage",
  "stats.agents.waiting": "{count} runs are still waiting on external conditions",
  "stats.agents.empty": "No agent runs in this period",
  "stats.agents.unassigned": "Unassigned",

  "stats.drilldown.runs": "Failed and retried runs",
  "stats.drilldown.releases": "Partial or failed releases",

  "stats.attention.title": "Needs attention",
  "stats.attention.subtitle": "Open the source record",
  "stats.attention.empty": "Nothing needs attention",
  "stats.attention.run_failed": "Run failed",
  "stats.attention.run_retried": "Run succeeded after {count} retries",
  "stats.attention.release_not_succeeded": "Release did not fully succeed",
  "stats.attention.release_partial": "Release partially succeeded",
  "stats.attention.release_failed": "Release failed",
  "stats.attention.open": "Open source record",

  "stats.resources.title": "Resources and machines",
  "stats.resources.machines": "Machines online",
  "stats.resources.instances": "Instances healthy",
  "stats.resources.cpu": "CPU",
  "stats.resources.memory": "Memory",
  "stats.resources.stale": "Evidence is stale",
  "stats.resources.observedAt": "Sampled at {time}",
  "stats.resources.note": "Not sampled, unauthorized and empty denominators stay distinct from a real zero.",
  "stats.resources.rollbackRate": "{name} rollback rate",
  "stats.resources.noDenominator": "No completed releases",
  "stats.sample.stale": "Sample is stale",
  "stats.sample.partial": "Partial {sampled}/{total}",

  "stats.reason.not_sampled": "Not sampled",
  "stats.reason.no_app_access": "No access",
  "stats.reason.usage_not_reported": "Not reported",
  "stats.reason.no_samples": "No samples",
  "stats.reason.zero_denominator": "Empty denominator",
  "stats.reason.stale": "Stale",
  "stats.reason.metrics_unavailable": "Metrics unavailable",
  "stats.reason.partial_sample": "Partial sample",

  "stats.unit.runs": "runs",
  "stats.unit.releases": "releases",
  "stats.unit.cores": "cores",
  "stats.unit.gib": "GiB",
  "stats.unit.days": "days",

  "stats.loading": "Loading statistics",
  "stats.empty.title": "No runs in this period",
  "stats.empty.body": "Try another range, or start a run from a topic.",
  "stats.unavailable.title": "This instance has no statistics endpoint",
  "stats.unavailable.body": "The control plane does not expose stats, so the page shows no placeholder data.",
};

const catalogs: Record<Locale, Record<StatsMessageKey, string>> = { "zh-CN": zhCN, en };

function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => {
    const value = params[name];
    return value === undefined ? match : String(value);
  });
}

/** Looks up stats text, falling back to English when the current language lacks the key. */
function statsT(locale: Locale, key: StatsMessageKey, params?: Record<string, string | number>): string {
  const template = catalogs[locale]?.[key] ?? catalogs[DEFAULT_LOCALE][key];
  return interpolate(template, params);
}

export function useStatsT(): (key: StatsMessageKey, params?: Record<string, string | number>) => string {
  const { locale } = useI18n();
  return useCallback((key: StatsMessageKey, params?: Record<string, string | number>) => statsT(locale, key, params), [locale]);
}
