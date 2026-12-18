import { useEffect, useMemo, useState } from "react";
import { KeyRound } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfigDiffPanel } from "@/components/apps/ConfigDiffPanel";
import { FormField } from "@/components/ui/form-field";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/ui/timeline";
import {
  useConfigDiff,
  useConfigKeys,
  useSecretHistory,
  useVariableHistory,
} from "@/hooks/useDelivery";
import { cn } from "@/lib/cn";
import type { ConfigVersionSummary } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

/** Drawer displaying version diffs, version timeline, and per-key variable/secret history. */
export function ConfigHistorySheet({
  open,
  onOpenChange,
  appId,
  environmentId,
  versions,
  actorNames,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  appId: string;
  environmentId: string | null;
  versions: ConfigVersionSummary[];
  actorNames: Map<string, string>;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();

  const [tab, setTab] = useState<"versions" | "keys">("versions");
  const [fromVersion, setFromVersion] = useState<number | null>(null);
  const [toVersion, setToVersion] = useState<number | null>(null);
  const [selectedKey, setSelectedKey] = useState<{ kind: "env" | "secret"; key: string } | null>(null);

  const versionNumbers = useMemo(() => versions.map((v) => v.config_version), [versions]);

  useEffect(() => {
    if (!open) return;
    if (versionNumbers.length === 0) {
      setFromVersion(null);
      setToVersion(null);
      return;
    }
    const latest = versionNumbers[0]!;
    const prev = versionNumbers[1] ?? 0;
    setToVersion((cur) => (cur !== null && versionNumbers.includes(cur) ? cur : latest));
    setFromVersion((cur) => (cur !== null && (cur === 0 || versionNumbers.includes(cur)) ? cur : prev));
  }, [open, versionNumbers]);

  const diffState = useConfigDiff(
    session.config,
    appId,
    open && tab === "versions" ? environmentId : null,
    fromVersion,
    toVersion,
  );
  const keysState = useConfigKeys(session.config, appId, open && tab === "keys" ? environmentId : null);

  useEffect(() => {
    if (!open || tab !== "keys" || !keysState.data) return;
    const vars = keysState.data.variables ?? [];
    const secrets = keysState.data.secrets ?? [];
    setSelectedKey((cur) => {
      if (cur) {
        if (cur.kind === "env" && vars.includes(cur.key)) return cur;
        if (cur.kind === "secret" && secrets.includes(cur.key)) return cur;
      }
      if (vars.length > 0) return { kind: "env", key: vars[0]! };
      if (secrets.length > 0) return { kind: "secret", key: secrets[0]! };
      return null;
    });
  }, [open, tab, keysState.data]);

  const varHistoryState = useVariableHistory(
    session.config,
    appId,
    open && tab === "keys" && selectedKey?.kind === "env" ? environmentId : null,
    selectedKey?.kind === "env" ? selectedKey.key : null,
  );
  const secretHistoryState = useSecretHistory(
    session.config,
    appId,
    open && tab === "keys" && selectedKey?.kind === "secret" ? environmentId : null,
    selectedKey?.kind === "secret" ? selectedKey.key : null,
  );

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="flex w-full flex-col gap-0 p-0 desk:w-[min(94vw,540px)]">
        <SheetHeader className="flex-col items-start gap-2.5 border-b border-line px-4 pb-3.5 pr-12 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:py-4 desk:pr-12">
          <SheetTitle>{t("apps.config.history")}</SheetTitle>
          <Segmented<"versions" | "keys">
            value={tab}
            onValueChange={setTab}
            size="sm"
            label={t("apps.config.history")}
            options={[
              { value: "versions", label: t("apps.config.historyVersions") },
              { value: "keys", label: t("apps.config.historyKeys") },
            ]}
          />
        </SheetHeader>

        <div className="flex flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
          {tab === "versions" ? (
            versions.length === 0 ? (
              <div className="py-10 text-center text-small text-ink-3">{t("apps.config.noHistory")}</div>
            ) : (
              <>
                <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
                  <div className="grid grid-cols-2 gap-2.5">
                    <FormField label={t("apps.config.compareFrom")} htmlFor="cfg-diff-from">
                      <Select
                        value={String(fromVersion ?? 0)}
                        onValueChange={(v) => setFromVersion(Number(v))}
                      >
                        <SelectTrigger id="cfg-diff-from" className="h-8 text-mini">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem value="0">{t("apps.config.diffEmptyVersion")}</SelectItem>
                            {versionNumbers.map((ver) => (
                              <SelectItem key={ver} value={String(ver)}>
                                {t("apps.config.version", { version: ver })}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </FormField>
                    <FormField label={t("apps.config.compareTo")} htmlFor="cfg-diff-to">
                      <Select
                        value={String(toVersion ?? versionNumbers[0] ?? 1)}
                        onValueChange={(v) => setToVersion(Number(v))}
                      >
                        <SelectTrigger id="cfg-diff-to" className="h-8 text-mini">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {versionNumbers.map((ver) => (
                              <SelectItem key={ver} value={String(ver)}>
                                {t("apps.config.version", { version: ver })}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </FormField>
                  </div>

                  {diffState.loading && !diffState.data ? (
                    <div className="py-3 text-center text-micro text-ink-4">{t("common.loading")}</div>
                  ) : diffState.failure ? (
                    <ErrorNotice failure={diffState.failure} onRetry={diffState.reload} />
                  ) : diffState.data ? (
                    <ConfigDiffPanel diff={diffState.data.changes} />
                  ) : null}
                </div>

                <div className="flex-none rounded-xl border border-line bg-surface px-4 py-1.5">
                  <Timeline defaultValue={0}>
                    {versions.map((entry, index) => {
                      const who = entry.saved_by ? actorNames.get(entry.saved_by) ?? entry.saved_by.slice(0, 8) : "—";
                      const added = [
                        ...(entry.change_summary?.env?.added ?? []),
                        ...(entry.change_summary?.secrets?.added ?? []),
                      ];
                      const changed = [
                        ...(entry.change_summary?.env?.changed ?? []),
                        ...(entry.change_summary?.secrets?.changed ?? []),
                        ...(entry.change_summary?.runtime ?? []),
                      ];
                      const removed = [
                        ...(entry.change_summary?.env?.removed ?? []),
                        ...(entry.change_summary?.secrets?.removed ?? []),
                      ];
                      const hasChanges = added.length > 0 || changed.length > 0 || removed.length > 0;
                      const active = toVersion === entry.config_version;
                      return (
                        <TimelineItem
                          key={entry.config_version}
                          step={index + 1}
                          className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-7 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5"
                        >
                          <TimelineHeader>
                            <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4 group-data-[orientation=vertical]/timeline:h-[calc(100%-1.125rem)] group-data-[orientation=vertical]/timeline:translate-y-[13px]" />
                            <TimelineIndicator
                              className={
                                active
                                  ? "size-2 border-0 bg-brand-500 ring-[3px] ring-sage-100 group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4"
                                  : "size-2 border-0 bg-line-2 group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-4"
                              }
                            />
                            <button
                              type="button"
                              onClick={() => {
                                const prev = versions[index + 1]?.config_version ?? 0;
                                setFromVersion(prev);
                                setToVersion(entry.config_version);
                              }}
                              className="flex w-full items-baseline justify-between gap-2 text-left text-mini hover:text-brand-600"
                            >
                              <span className="flex min-w-0 items-center gap-2">
                                <Tag className="font-mono">v{entry.config_version}</Tag>
                                <TimelineTitle className="truncate text-mini">{who}</TimelineTitle>
                              </span>
                              <TimelineDate
                                dateTime={entry.saved_at}
                                title={format.dateTime(entry.saved_at)}
                                className="mb-0 flex-none font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto"
                              >
                                {format.relative(entry.saved_at)}
                              </TimelineDate>
                            </button>
                          </TimelineHeader>
                          {hasChanges ? (
                            <TimelineContent className="mt-1.5 flex flex-wrap gap-1.5">
                              {added.map((k) => (
                                <span
                                  key={`+${k}`}
                                  className="rounded-xs bg-ok-bg px-1.5 py-0.5 font-mono text-micro text-ok"
                                >
                                  +{k}
                                </span>
                              ))}
                              {changed.map((k) => (
                                <span
                                  key={`~${k}`}
                                  className="rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-micro text-ink-2"
                                >
                                  ~{k}
                                </span>
                              ))}
                              {removed.map((k) => (
                                <span
                                  key={`-${k}`}
                                  className="rounded-xs bg-err-bg px-1.5 py-0.5 font-mono text-micro text-err"
                                >
                                  -{k}
                                </span>
                              ))}
                            </TimelineContent>
                          ) : null}
                        </TimelineItem>
                      );
                    })}
                  </Timeline>
                </div>
              </>
            )
          ) : keysState.loading && !keysState.data ? (
            <div className="py-10 text-center text-small text-ink-3">{t("common.loading")}</div>
          ) : keysState.failure ? (
            <ErrorNotice failure={keysState.failure} onRetry={keysState.reload} />
          ) : (keysState.data?.variables?.length ?? 0) === 0 && (keysState.data?.secrets?.length ?? 0) === 0 ? (
            <div className="py-10 text-center text-small text-ink-3">{t("apps.config.variableHistoryEmpty")}</div>
          ) : (
            <div className="flex flex-col gap-4">
              <div className="flex flex-wrap gap-1.5">
                {(keysState.data?.variables ?? []).map((key) => {
                  const active = selectedKey?.kind === "env" && selectedKey.key === key;
                  return (
                    <button
                      key={`env:${key}`}
                      type="button"
                      onClick={() => setSelectedKey({ kind: "env", key })}
                      className={cn(
                        "rounded-pill border px-2.5 py-1 font-mono text-micro transition-colors",
                        active
                          ? "border-brand-400 bg-sage-50 text-brand-600"
                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                      )}
                    >
                      {key}
                    </button>
                  );
                })}
                {(keysState.data?.secrets ?? []).map((key) => {
                  const active = selectedKey?.kind === "secret" && selectedKey.key === key;
                  return (
                    <button
                      key={`sec:${key}`}
                      type="button"
                      onClick={() => setSelectedKey({ kind: "secret", key })}
                      className={cn(
                        "inline-flex items-center gap-1 rounded-pill border px-2.5 py-1 font-mono text-micro transition-colors",
                        active
                          ? "border-brand-400 bg-sage-50 text-brand-600"
                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                      )}
                    >
                      <KeyRound className="h-3 w-3 opacity-70" aria-hidden="true" />
                      {key}
                    </button>
                  );
                })}
              </div>

              {selectedKey ? (
                <div className="rounded-xl border border-line bg-surface p-3.5">
                  {selectedKey.kind === "env" ? (
                    varHistoryState.loading && !varHistoryState.data ? (
                      <div className="py-4 text-center text-micro text-ink-4">{t("common.loading")}</div>
                    ) : varHistoryState.failure ? (
                      <ErrorNotice failure={varHistoryState.failure} onRetry={varHistoryState.reload} />
                    ) : (varHistoryState.data ?? []).length === 0 ? (
                      <div className="py-4 text-center text-micro text-ink-3">{t("apps.config.historyEmptyKey")}</div>
                    ) : (
                      <div className="flex flex-col divide-y divide-line-soft">
                        {(varHistoryState.data ?? []).map((rev) => {
                          const who = rev.saved_by ? actorNames.get(rev.saved_by) ?? rev.saved_by.slice(0, 8) : "—";
                          return (
                            <div key={`${rev.config_version}-${rev.operation}`} className="flex flex-col gap-1 py-2.5 first:pt-0 last:pb-0">
                              <div className="flex items-center justify-between gap-2 text-micro">
                                <div className="flex items-center gap-1.5">
                                  <Tag className="font-mono">v{rev.config_version}</Tag>
                                  <Pill tone={rev.operation === "clear" ? "err" : "ok"} size="sm">
                                    {t(`apps.config.operation.${rev.operation}`)}
                                  </Pill>
                                  <span className="text-ink-3">{who}</span>
                                </div>
                                <span className="text-ink-4">{format.relative(rev.saved_at)}</span>
                              </div>
                              {rev.operation === "set" ? (
                                <span className="break-all rounded-xs bg-surface-2 px-2 py-1 font-mono text-micro text-ink">
                                  {rev.value ?? ""}
                                </span>
                              ) : null}
                            </div>
                          );
                        })}
                      </div>
                    )
                  ) : secretHistoryState.loading && !secretHistoryState.data ? (
                    <div className="py-4 text-center text-micro text-ink-4">{t("common.loading")}</div>
                  ) : secretHistoryState.failure ? (
                    <ErrorNotice failure={secretHistoryState.failure} onRetry={secretHistoryState.reload} />
                  ) : (secretHistoryState.data ?? []).length === 0 ? (
                    <div className="py-4 text-center text-micro text-ink-3">{t("apps.config.historyEmptyKey")}</div>
                  ) : (
                    <div className="flex flex-col divide-y divide-line-soft">
                      {(secretHistoryState.data ?? []).map((rev) => {
                        const who = rev.saved_by ? actorNames.get(rev.saved_by) ?? rev.saved_by.slice(0, 8) : "—";
                        return (
                          <div key={`${rev.config_version}-${rev.operation}`} className="flex items-center justify-between gap-2 py-2.5 text-micro first:pt-0 last:pb-0">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Tag className="font-mono">v{rev.config_version}</Tag>
                              <Pill tone={rev.operation === "clear" ? "err" : rev.operation === "rotate" ? "warn" : "ok"} size="sm">
                                {t(`apps.config.operation.${rev.operation}`)}
                              </Pill>
                              {rev.secret_version ? (
                                <span className="font-mono text-ink-2">
                                  {t("apps.config.diffSecretVersion", { version: rev.secret_version })}
                                </span>
                              ) : null}
                              <span className="text-ink-3">{who}</span>
                            </div>
                            <span className="flex-none text-ink-4">{format.relative(rev.saved_at)}</span>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              ) : null}
            </div>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}
