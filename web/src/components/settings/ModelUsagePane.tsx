import { useEffect, useState } from "react";
import { Pencil, Save } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { formatTokens } from "@/lib/conversationFormat";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import {
  getModelUsage,
  saveModelQuota,
  type ModelQuotaMode,
  type ModelQuotaOverride,
  type ModelQuotaPeriod,
  type ModelUsage,
  type ModelUsageMember,
} from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { limitReached, limitShare, memberLimit, tokenDigits } from "@/lib/modelUsage";
import { cn } from "@/lib/cn";

const MODES: ModelQuotaMode[] = ["per_member", "shared"];
const PERIODS: ModelQuotaPeriod[] = ["day", "week", "month"];

/**
 * Official model usage and limits.
 *
 * Usage comes from attempts on the official machine, grouped by the member who started the work
 * and by the model actually used. Limits are rolling-window caps: per member (with optional
 * exceptions) or one shared workspace pool. Saving replaces the whole policy, so per-member
 * limits are edited in place and persisted with the same button.
 */
export function ModelUsagePane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const format = useFormat();
  const workspaceId = session.workspace?.id ?? "";

  const [loading, setLoading] = useState(true);
  const [loadFailure, setLoadFailure] = useState<ApiFailure | null>(null);
  const [usage, setUsage] = useState<ModelUsage | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [saving, setSaving] = useState(false);

  const [enabled, setEnabled] = useState(false);
  const [mode, setMode] = useState<ModelQuotaMode>("per_member");
  const [period, setPeriod] = useState<ModelQuotaPeriod>("month");
  const [limit, setLimit] = useState("");
  const [overrides, setOverrides] = useState<ModelQuotaOverride[]>([]);
  const [editing, setEditing] = useState<ModelUsageMember | null>(null);
  const [draftLimit, setDraftLimit] = useState("");

  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);

  const apply = (view: ModelUsage) => {
    setUsage(view);
    setEnabled(view.policy.enabled);
    setMode(view.policy.mode);
    setPeriod(view.policy.period);
    setLimit(view.policy.token_limit ? String(view.policy.token_limit) : "");
    setOverrides(view.policy.overrides ?? []);
  };

  useEffect(() => {
    if (!workspaceId || !session.config.token) return;
    const controller = new AbortController();
    setLoading(true);
    setLoadFailure(null);
    getModelUsage(session.config, workspaceId, controller.signal)
      .then((view) => {
        if (controller.signal.aborted) return;
        apply(view);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setLoadFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [workspaceId, session.config.token, session.config.baseUrl]);

  const policyLimit = Number(limit || "0");
  const overrideFor = (userId: string) => overrides.find((item) => item.user_id === userId);
  const effectiveLimit = (member: ModelUsageMember) =>
    memberLimit(mode, policyLimit, overrides, member.user_id);

  const sharedUsed = usage?.totals.total_tokens ?? 0;
  // A disabled policy is measurement only: the same usage must not look like an active block.
  const sharedReached = enabled && mode === "shared" && limitReached(sharedUsed, policyLimit);

  const save = async () => {
    if (saving || loading) return;
    setSaving(true);
    setFailure(null);
    try {
      const view = await saveModelQuota(session.config, workspaceId, {
        enabled,
        mode,
        period,
        token_limit: policyLimit,
        overrides,
      });
      apply(view);
      toast({ message: t("settings.modelUsage.saved") });
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const openOverride = (member: ModelUsageMember) => {
    setEditing(member);
    const existing = overrideFor(member.user_id)?.token_limit;
    setDraftLimit(existing !== undefined ? String(existing) : policyLimit > 0 ? String(policyLimit) : "");
  };

  const applyOverride = (next: number | null) => {
    if (!editing) return;
    setOverrides((current) => {
      const rest = current.filter((item) => item.user_id !== editing.user_id);
      return next === null ? rest : [...rest, { user_id: editing.user_id, token_limit: next }];
    });
    setEditing(null);
  };

  if (loadFailure) {
    return <ErrorNotice failure={loadFailure} />;
  }

  const periodLabel = t(`settings.modelUsage.period.${period}`);
  const windowLabel = usage
    ? `${format.date(usage.window.from)} – ${format.date(usage.window.to)}`
    : "";

  return (
    <>
      <Card>
        <CardHeader className="justify-between">
          <CardTitle>{t("settings.modelUsage.title")}</CardTitle>
          <label className="flex items-center gap-2 text-small text-ink-2">
            <Switch
              checked={enabled}
              disabled={loading || saving}
              aria-label={t("settings.modelUsage.enabled")}
              onCheckedChange={setEnabled}
            />
            {t("settings.modelUsage.enabled")}
          </label>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          {failure ? <ErrorNotice failure={failure} /> : null}

          <div className="grid gap-4 desk:grid-cols-3">
            <FormField label={t("settings.modelUsage.mode")} htmlFor="model-quota-mode">
              <Select value={mode} disabled={loading} onValueChange={(next) => setMode(next as ModelQuotaMode)}>
                <SelectTrigger id="model-quota-mode">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {MODES.map((item) => (
                      <SelectItem key={item} value={item}>
                        {t(`settings.modelUsage.mode.${item === "per_member" ? "perMember" : "shared"}`)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>
            <FormField label={t("settings.modelUsage.period")} htmlFor="model-quota-period">
              <Select value={period} disabled={loading} onValueChange={(next) => setPeriod(next as ModelQuotaPeriod)}>
                <SelectTrigger id="model-quota-period">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {PERIODS.map((item) => (
                      <SelectItem key={item} value={item}>
                        {t(`settings.modelUsage.period.${item}`)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>
            <FormField
              label={mode === "shared" ? t("settings.modelUsage.sharedLimit") : t("settings.modelUsage.memberLimit")}
              htmlFor="model-quota-limit"
              hint={policyLimit > 0 ? formatTokens(policyLimit) : t("settings.modelUsage.unlimited")}
            >
              <Input
                id="model-quota-limit"
                inputMode="numeric"
                value={limit}
                disabled={loading}
                placeholder={t("settings.modelUsage.unlimited")}
                onChange={(event) => setLimit(tokenDigits(event.target.value))}
              />
            </FormField>
          </div>

          <section className="flex flex-col gap-3 border-t border-line-soft pt-4">
            <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
              <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className="text-lg font-semibold tabular-nums text-ink">
                  {formatTokens(usage?.totals.total_tokens ?? 0)}
                </span>
                <span className="text-small text-ink-3">
                  {t("settings.modelUsage.input")} {formatTokens(usage?.totals.input_tokens ?? 0)}
                  {" · "}
                  {t("settings.modelUsage.output")} {formatTokens(usage?.totals.output_tokens ?? 0)}
                  {" · "}
                  {t("settings.modelUsage.attempts", { count: usage?.totals.attempts ?? 0 })}
                </span>
              </div>
              {windowLabel ? (
                <span className="text-small text-ink-3">
                  {periodLabel} · {windowLabel}
                </span>
              ) : null}
            </div>

            {mode === "shared" ? (
              <div className="flex flex-col gap-1.5">
                <div className="flex items-baseline justify-between gap-3 text-small">
                  <span className="text-ink-3">{t("settings.modelUsage.total")}</span>
                  <span className="font-mono text-ink-2">
                    {policyLimit > 0
                      ? `${formatTokens(sharedUsed)} / ${formatTokens(policyLimit)}`
                      : t("settings.modelUsage.unlimited")}
                  </span>
                </div>
                {policyLimit > 0 ? (
                  <Meter used={sharedUsed} limit={policyLimit} exceeded={sharedReached} muted={!enabled} />
                ) : null}
              </div>
            ) : null}

            <MembersTable
              usage={usage}
              loading={loading}
              enabled={enabled}
              mode={mode}
              limitOf={effectiveLimit}
              onEdit={openOverride}
            />

            {usage && usage.totals.attempts > usage.totals.usage_samples ? (
              <p className="m-0 text-tiny text-ink-3">
                {t("settings.modelUsage.coverage", {
                  count: usage.totals.attempts - usage.totals.usage_samples,
                })}
              </p>
            ) : null}

            {usage && usage.models.length > 0 ? (
              <div className="flex flex-col gap-1.5 border-t border-line-soft pt-3">
                <span className="text-small text-ink-3">{t("settings.modelUsage.byModel")}</span>
                {usage.models.map((item) => (
                  <div key={item.model || "-"} className="flex items-baseline justify-between gap-3 text-mini">
                    <span className="min-w-0 truncate font-mono text-ink-2" title={item.model}>
                      {item.model || "—"}
                    </span>
                    <span className="flex-none font-mono tabular-nums text-ink-3">
                      {formatTokens(item.total_tokens)}
                    </span>
                  </div>
                ))}
              </div>
            ) : null}
          </section>

          <div className="flex items-center justify-end">
            <Button variant="primary" size="sm" disabled={loading || saving} onClick={() => void save()}>
              {savingVisible ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
              {t("settings.modelUsage.save")}
            </Button>
          </div>
        </CardContent>
      </Card>

      <Modal
        open={Boolean(editing)}
        onClose={() => setEditing(null)}
        parent={t("settings.modelUsage.title")}
        title={editing ? t("settings.modelUsage.overrideTitle", { name: editing.name }) : ""}
        footer={
          <>
            <Button
              variant="ghost"
              className="mr-auto"
              onClick={() => applyOverride(null)}
            >
              {t("settings.modelUsage.useDefault")}
            </Button>
            <Button onClick={() => setEditing(null)}>{t("common.cancel")}</Button>
            <Button variant="primary" onClick={() => applyOverride(Number(draftLimit || "0"))}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <FormField
          label={t("settings.modelUsage.overrideLabel")}
          htmlFor="model-quota-override"
          hint={t("settings.modelUsage.limitHint")}
        >
          <Input
            id="model-quota-override"
            inputMode="numeric"
            value={draftLimit}
            placeholder={t("settings.modelUsage.unlimited")}
            onChange={(event) => setDraftLimit(tokenDigits(event.target.value))}
          />
        </FormField>
      </Modal>
    </>
  );
}

function MembersTable({
  usage,
  loading,
  enabled,
  mode,
  limitOf,
  onEdit,
}: {
  usage: ModelUsage | null;
  loading: boolean;
  enabled: boolean;
  mode: ModelQuotaMode;
  limitOf: (member: ModelUsageMember) => number;
  onEdit: (member: ModelUsageMember) => void;
}) {
  const { t } = useI18n();
  const members = usage?.members ?? [];
  const total = usage?.totals.total_tokens ?? 0;
  const shared = mode === "shared";

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className="min-w-[160px]">{t("settings.modelUsage.col.member")}</TableHead>
          <TableHead className="w-[46%]">{t("settings.modelUsage.col.usage")}</TableHead>
          <TableHead className="w-[92px] text-right">
            {t(shared ? "settings.modelUsage.col.share" : "settings.modelUsage.col.limit")}
          </TableHead>
          {shared ? null : <TableHead className="w-10" />}
        </TableRow>
      </TableHeader>
      <TableBody>
        {members.length === 0 ? (
          <TableRow>
            <TableCell colSpan={shared ? 3 : 4} className="text-small text-ink-3">
              {loading ? t("common.loading") : t("settings.modelUsage.empty")}
            </TableCell>
          </TableRow>
        ) : null}
        {members.map((member) => {
          const cap = limitOf(member);
          const over = enabled && !shared && cap > 0 && member.total_tokens >= cap;
          return (
            <TableRow key={member.user_id}>
              <TableCell className="text-small text-ink">
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className="truncate">{member.name}</span>
                  {over ? (
                    <Pill tone="err" size="sm">
                      {t("settings.modelUsage.exceeded")}
                    </Pill>
                  ) : null}
                </span>
              </TableCell>
              <TableCell>
                <div className="flex items-center gap-2.5">
                  {shared ? (
                    <Meter used={member.total_tokens} limit={total} />
                  ) : (
                    <Meter used={member.total_tokens} limit={cap} exceeded={over} muted={!enabled} />
                  )}
                  <span className="w-16 flex-none text-right font-mono text-mini tabular-nums text-ink-2">
                    {formatTokens(member.total_tokens)}
                  </span>
                </div>
              </TableCell>
              <TableCell className="text-right font-mono text-mini tabular-nums text-ink-3">
                {shared
                  ? total > 0
                    ? `${Math.round((member.total_tokens / total) * 100)}%`
                    : "—"
                  : cap > 0
                    ? formatTokens(cap)
                    : t("settings.modelUsage.unlimited")}
              </TableCell>
              {shared ? null : (
                <TableCell className="text-right">
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    disabled={loading}
                    aria-label={`${t("settings.modelUsage.editLimit")} · ${member.name}`}
                    title={t("settings.modelUsage.editLimit")}
                    onClick={() => onEdit(member)}
                  >
                    <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </TableCell>
              )}
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

/** Usage meter: share of a cap, or of the workspace total when shared. */
function Meter({ used, limit, exceeded, muted }: { used: number; limit: number; exceeded?: boolean; muted?: boolean }) {
  const ratio = limitShare(used, limit);
  const tone = muted ? "bg-ink-3" : exceeded ? "bg-err" : ratio >= 0.8 ? "bg-amber" : "bg-brand-500";
  return (
    <div className="h-1.5 min-w-16 flex-1 overflow-hidden rounded-pill bg-line-soft" aria-hidden="true">
      <div
        className={cn("h-full rounded-pill transition-[width] duration-300", tone)}
        style={{ width: `${Math.max(ratio > 0 ? 2 : 0, Math.round(ratio * 100))}%` }}
      />
    </div>
  );
}
