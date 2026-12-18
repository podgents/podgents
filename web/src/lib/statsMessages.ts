import { useCallback } from "react";
import { useI18n } from "./i18n";

const MESSAGES = {
  "stats.title": ["统计", "Statistics"], "stats.scope": ["按你的可见范围统计", "Scoped to what you can see"], "stats.scope.allApps": ["交付与资源：全部应用", "Delivery and resources: all apps"],
  "stats.scope.authorizedApps": ["交付与资源：已授权应用", "Delivery and resources: authorized apps"], "stats.scope.noAccess": ["交付与资源：无应用授权", "Delivery and resources: no app access"],
  "stats.range.today": ["今天", "Today"], "stats.range.7d": ["近 7 天", "Last 7 days"], "stats.range.30d": ["近 30 天", "Last 30 days"], "stats.range.custom": ["自定义", "Custom"],
  "stats.range.customTitle": ["自定义时间范围", "Custom range"], "stats.range.from": ["开始日期", "Start date"], "stats.range.to": ["结束日期", "End date"], "stats.range.apply": ["应用", "Apply"], "stats.range.cancel": ["取消", "Cancel"],
  "stats.range.invalid": ["结束日期不能早于开始日期", "End date cannot be before the start date"], "stats.filter.project": ["项目", "Project"], "stats.filter.agent": ["Agent", "Agent"], "stats.filter.tool": ["工具", "Tool"],
  "stats.filter.app": ["应用", "App"], "stats.filter.environment": ["环境", "Environment"], "stats.filter.all": ["全部", "All"], "stats.filter.chip": ["{label}：{value}", "{label}: {value}"], "stats.filter.unavailable": ["不可用", "Unavailable"],
  "stats.timezone": ["时区", "Time zone"], "stats.export": ["导出 CSV", "Export CSV"], "stats.export.done": ["已导出 {rows} 行", "Exported {rows} rows"], "stats.export.doneUnknown": ["已导出 CSV", "CSV exported"],
  "stats.export.truncated": ["已达 {rows} 行上限，导出文件为前 {rows} 行", "Export capped at {rows} rows"], "stats.export.failed": ["导出失败，稍后重试", "Export failed. Try again."],
  "stats.card.runs": ["Agent 运行", "Agent runs"], "stats.card.compare": ["较前 {days} 天", "vs previous {days} days"], "stats.card.compareNone": ["上期没有运行，无法计算增长率", "No runs in the previous window"],
  "stats.card.successRate": ["运行成功率", "Run success rate"], "stats.card.runsDetail": ["已终态 {terminal} 次 · 在途 {inFlight} 次另计", "{terminal} completed · {inFlight} in flight"],
  "stats.card.noTerminal": ["尚无终态运行，分母为空", "No completed runs yet"], "stats.card.latency": ["平均等待 / 执行", "Median wait / run"], "stats.card.waitDetail": ["等待：入队到开始", "Wait: queued to first attempt"],
  "stats.card.noSamples": ["没有可用样本", "No samples"], "stats.card.inputTokens": ["输入 Token", "Input tokens"], "stats.card.cacheDetail": ["含缓存读取 {cached}（{percent}）", "Includes {cached} cached ({percent})"],
  "stats.card.usageMissing": ["本次没有回报用量", "No usage reported"], "stats.card.releases": ["发布", "Releases"], "stats.card.releaseDetail": ["成功率 {rate} · 回滚 {rollbacks} 次", "{rate} success · {rollbacks} rollbacks"],
  "stats.card.releaseNoTerminal": ["尚无终态发布，分母为空", "No completed releases yet"], "stats.card.noAppAccess": ["无应用授权", "No app access"],
  "stats.chart.title.day": ["每日 Token", "Daily tokens"], "stats.chart.title.hour": ["每小时 Token", "Hourly tokens"], "stats.chart.subtitle": ["百万 · 输入（含缓存读取）+ 输出", "Millions · input (incl. cache) + output"],
  "stats.chart.legend.cache": ["缓存读取", "Cache read"], "stats.chart.legend.rest": ["其余输入", "Other input"], "stats.chart.legend.output": ["输出", "Output"],
  "stats.chart.note": ["缓存读取属于输入，不重复计入合计", "Cache reads are part of input and never counted twice"], "stats.chart.view.chart": ["图表", "Chart"], "stats.chart.view.table": ["表格", "Table"], "stats.chart.total": ["合计", "Total"],
  "stats.chart.empty": ["该时段没有运行", "No runs in this period"], "stats.chart.notReported": ["未回报", "Not reported"], "stats.chart.column.bucket": ["时段", "Period"],
  "stats.chart.aria": ["{label}：合计 {total} Token，运行 {runs} 次", "{label}: {total} tokens total, {runs} runs"], "stats.agents.title": ["各 Agent 运行次数", "Runs by agent"], "stats.agents.subtitle": ["按运行计数 · 重试合并计入", "Counted per run · retries merged"],
  "stats.agents.noReply": ["判断后不发言的 {count} 次调用已计入运行与用量", "{count} no-reply calls still counted in runs and usage"],
  "stats.agents.waiting": ["{count} 次运行仍在等待外部条件，等待时间单独统计", "{count} runs are still waiting on external conditions"], "stats.agents.empty": ["该时段没有 Agent 运行", "No agent runs in this period"], "stats.agents.unassigned": ["未分配", "Unassigned"],
  "stats.drilldown.runs": ["失败与重试的运行", "Failed and retried runs"], "stats.drilldown.releases": ["部分或失败的发布", "Partial or failed releases"],
  "stats.attention.title": ["需要关注", "Needs attention"], "stats.attention.subtitle": ["点击下钻到原始记录", "Open the source record"], "stats.attention.empty": ["没有需要关注的记录", "Nothing needs attention"],
  "stats.attention.run_failed": ["运行失败", "Run failed"], "stats.attention.run_retried": ["运行重试 {count} 次后成功", "Run succeeded after {count} retries"], "stats.attention.release_not_succeeded": ["发布未完全成功", "Release did not fully succeed"],
  "stats.attention.release_partial": ["发布部分成功", "Release partially succeeded"], "stats.attention.release_failed": ["发布失败", "Release failed"], "stats.attention.open": ["打开原始记录", "Open source record"],
  "stats.resources.title": ["资源与机器", "Resources and machines"], "stats.resources.machines": ["在线机器", "Machines online"], "stats.resources.instances": ["实例健康", "Instances healthy"], "stats.resources.cpu": ["CPU", "CPU"], "stats.resources.memory": ["内存", "Memory"],
  "stats.resources.stale": ["证据已过期", "Evidence is stale"], "stats.resources.observedAt": ["采样于 {time}", "Sampled at {time}"],
  "stats.resources.note": ["未采集、无权限、空分母与真实 0 分开显示。", "Not sampled, unauthorized and empty denominators stay distinct from a real zero."],
  "stats.resources.rollbackRate": ["{name} 回滚率", "{name} rollback rate"], "stats.resources.noDenominator": ["无终态发布，分母为空", "No completed releases"],
  "stats.sample.stale": ["样本已过期", "Sample is stale"], "stats.sample.partial": ["部分样本 {sampled}/{total}", "Partial {sampled}/{total}"],
  "stats.reason.not_sampled": ["未采集", "Not sampled"], "stats.reason.no_app_access": ["无授权", "No access"], "stats.reason.usage_not_reported": ["未回报", "Not reported"], "stats.reason.no_samples": ["无样本", "No samples"],
  "stats.reason.zero_denominator": ["空分母", "Empty denominator"], "stats.reason.stale": ["已过期", "Stale"], "stats.reason.metrics_unavailable": ["指标不可用", "Metrics unavailable"], "stats.reason.partial_sample": ["部分样本", "Partial sample"],
  "stats.unit.runs": ["次", "runs"], "stats.unit.releases": ["次", "releases"], "stats.unit.cores": ["核", "cores"], "stats.unit.gib": ["GiB", "GiB"], "stats.unit.days": ["天", "days"], "stats.loading": ["正在读取统计", "Loading statistics"],
  "stats.empty.title": ["这段时间还没有运行", "No runs in this period"], "stats.empty.body": ["换个时间范围，或在话题里发起一次运行。", "Try another range, or start a run from a topic."],
  "stats.unavailable.title": ["这个实例还没有统计端点", "This instance has no statistics endpoint"], "stats.unavailable.body": ["控制端未提供 stats 接口，页面不展示占位数据。", "The control plane does not expose stats, so the page shows no placeholder data."],
} as const;

export type StatsMessageKey = keyof typeof MESSAGES;
export function useStatsT(): (key: StatsMessageKey, params?: Record<string, string | number>) => string {
  const { locale } = useI18n();
  return useCallback((key: StatsMessageKey, params?: Record<string, string | number>) => {
    const tpl = MESSAGES[key][locale === "zh-CN" ? 0 : 1];
    return params ? tpl.replace(/\{(\w+)\}/g, (m, k: string) => (params[k] === undefined ? m : String(params[k]))) : tpl;
  }, [locale]);
}
