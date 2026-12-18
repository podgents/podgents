import { memo, useMemo } from "react";
import { Bell, Inbox, Pencil, Plus, Send, Trash2 } from "lucide-react";

import type { AlertTargetsCatalog } from "@/components/alerting/AlertRuleSheet";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import type {
  AlertChannel,
  AlertChannelDescriptor,
  AlertScopeKind,
  AlertSubscription,
} from "@/lib/alerting";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";

interface AlertSubscriptionsPanelProps {
  subscriptions: AlertSubscription[];
  channels: AlertChannel[];
  channelCatalog: AlertChannelDescriptor[];
  targets: AlertTargetsCatalog;
  subScopeKind: AlertScopeKind;
  subScopeId: string;
  canEdit: boolean;
  testingChannelId: string | null;
  onSubScopeKindChange: (kind: AlertScopeKind) => void;
  onSubScopeIdChange: (id: string) => void;
  onAddSubscription: () => void;
  onDeleteSubscription: (subId: string) => void;
  onToggleChannel: (ch: AlertChannel, enabled: boolean) => void;
  onTestChannel: (ch: AlertChannel) => void;
  onEditChannel: (ch: AlertChannel, desc: AlertChannelDescriptor | null) => void;
  onDeleteChannel: (ch: AlertChannel) => void;
  onAddChannel: (desc: AlertChannelDescriptor) => void;
}

/** Renders alert subscriptions and notification channel configuration side by side. */
export const AlertSubscriptionsPanel = memo(function AlertSubscriptionsPanel({
  subscriptions,
  channels,
  channelCatalog,
  targets,
  subScopeKind,
  subScopeId,
  canEdit,
  testingChannelId,
  onSubScopeKindChange,
  onSubScopeIdChange,
  onAddSubscription,
  onDeleteSubscription,
  onToggleChannel,
  onTestChannel,
  onEditChannel,
  onDeleteChannel,
  onAddChannel,
}: AlertSubscriptionsPanelProps) {
  const { t, locale } = useI18n();

  const subTargetChoices = useMemo(() => {
    if (subScopeKind === "machine") return targets.machines;
    if (subScopeKind === "cluster") return targets.clusters;
    if (subScopeKind === "environment") return targets.environments;
    if (subScopeKind === "app") return targets.apps;
    return [];
  }, [subScopeKind, targets]);

  const enabledChannelCount = useMemo(
    () => channels.filter((c) => c.enabled).length,
    [channels],
  );

  const catalogByType = useMemo(
    () => new Map(channelCatalog.map((d) => [d.type, d])),
    [channelCatalog],
  );

  const externalCatalog = useMemo(
    () => channelCatalog.filter((desc) => !desc.built_in),
    [channelCatalog],
  );

  return (
    <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
      <SectionCard
        title={t("alerting.subs.title")}
        count={subscriptions.length}
        bodyClassName="flex flex-col gap-3 p-4"
      >
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface-2/60 p-2.5">
          <Select
            value={subScopeKind}
            onValueChange={(v) => onSubScopeKindChange(v as AlertScopeKind)}
          >
            <SelectTrigger className="h-8 w-[112px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>

          {subScopeKind !== "system" ? (
            <Select value={subScopeId || "__scope__"} onValueChange={onSubScopeIdChange}>
              <SelectTrigger className="h-8 min-w-[148px] flex-1">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="__scope__">{t("alerting.rule.allTargets")}</SelectItem>
                  {subTargetChoices.map((opt) => (
                    <SelectItem key={opt.id} value={opt.id}>
                      {opt.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : (
            <span className="flex-1 px-2 text-small text-ink-3">PodGents</span>
          )}

          <Button size="sm" variant="primary" onClick={onAddSubscription}>
            <Bell className="ic" aria-hidden="true" />
            {t("alerting.subs.subscribe")}
          </Button>
        </div>

        {subscriptions.length === 0 ? (
          <div className="py-8 text-center text-small text-ink-4">{t("alerting.subs.empty")}</div>
        ) : (
          <div className="flex flex-col divide-y divide-line-soft rounded-lg border border-line">
            {subscriptions.map((sub) => (
              <div key={sub.id} className="flex items-center justify-between gap-2 px-3 py-2.5">
                <div className="flex min-w-0 items-center gap-2">
                  <Tag>{t(`alerting.subType.${sub.target_type}`)}</Tag>
                  {sub.scope_kind ? <Tag>{t(`alerting.scope.${sub.scope_kind}`)}</Tag> : null}
                  {sub.target_type === "object" && sub.scope_kind && sub.scope_kind !== "system" && sub.scope_id ? (
                    <EntityLink
                      kind={sub.scope_kind as EntityKind}
                      id={sub.scope_id}
                      name={sub.target_name || sub.scope_id.slice(0, 8)}
                      className="truncate text-small font-medium text-ink"
                    />
                  ) : (
                    <span className="truncate text-small font-medium text-ink">
                      {sub.target_type === "rule"
                        ? sub.rule_name || sub.rule_id?.slice(0, 8)
                        : sub.target_type === "object"
                          ? sub.target_name || sub.scope_id?.slice(0, 8)
                          : t("alerting.rule.allTargets")}
                    </span>
                  )}
                </div>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("common.delete")}
                  onClick={() => onDeleteSubscription(sub.id)}
                >
                  <Trash2 className="ic" aria-hidden="true" />
                </Button>
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      <SectionCard
        title={t("alerting.channels.title")}
        count={enabledChannelCount}
        bodyClassName="flex flex-col gap-3 p-4"
      >
        <div className="flex flex-col gap-2">
          {channels.map((ch) => (
            <AlertChannelRow
              key={ch.id}
              channel={ch}
              desc={catalogByType.get(ch.channel_type) ?? null}
              canEdit={canEdit}
              testing={testingChannelId === ch.id}
              onTest={onTestChannel}
              onEdit={onEditChannel}
              onDelete={onDeleteChannel}
              onToggle={onToggleChannel}
            />
          ))}
        </div>

        <div className="grid grid-cols-1 gap-2 pt-1 sm:grid-cols-2 desk:grid-cols-3">
          {externalCatalog.map((desc) =>
            desc.available ? (
              <button
                key={desc.type}
                type="button"
                disabled={!canEdit}
                onClick={() => onAddChannel(desc)}
                className="flex items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2.5 text-left transition-colors hover:border-line-2 hover:bg-surface-2/60 disabled:cursor-not-allowed disabled:opacity-60"
              >
                <span className="flex min-w-0 items-center gap-2">
                  <ProviderMark provider={desc.type} size="sm" />
                  <span className="truncate text-small font-medium text-ink">
                    {desc.name[locale] ?? desc.name.en}
                  </span>
                </span>
                <span className="inline-flex flex-none items-center gap-0.5 text-tiny font-medium text-ink-2">
                  <Plus className="size-3.5" aria-hidden="true" />
                  {t("alerting.channels.add")}
                </span>
              </button>
            ) : (
              <div
                key={desc.type}
                className="flex items-center justify-between gap-2 rounded-lg border border-dashed border-line bg-surface-2/40 px-3 py-2.5"
              >
                <span className="truncate text-small font-medium text-ink-2">
                  {desc.name[locale] ?? desc.name.en}
                </span>
                <Tag>{t("alerting.channels.comingSoon")}</Tag>
              </div>
            ),
          )}
        </div>
      </SectionCard>
    </div>
  );
});

const AlertChannelRow = memo(function AlertChannelRow({
  channel: ch,
  desc,
  canEdit,
  testing,
  onTest,
  onEdit,
  onDelete,
  onToggle,
}: {
  channel: AlertChannel;
  desc: AlertChannelDescriptor | null;
  canEdit: boolean;
  testing: boolean;
  onTest: (ch: AlertChannel) => void;
  onEdit: (ch: AlertChannel, desc: AlertChannelDescriptor | null) => void;
  onDelete: (ch: AlertChannel) => void;
  onToggle: (ch: AlertChannel, enabled: boolean) => void;
}) {
  const { t, locale } = useI18n();
  const isExternal = ch.channel_type !== "in_app";
  const channelMode = typeof ch.config?.mode === "string" ? ch.config.mode : "webhook";
  const channelTag =
    ch.channel_type === "feishu"
      ? t(channelMode === "app" ? "alerting.channels.mode.app" : "alerting.channels.mode.webhook")
      : (desc?.name[locale] ?? desc?.name.en ?? ch.channel_type);

  return (
    <div className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface px-3.5 py-3">
      <div className="flex min-w-0 items-center gap-2.5">
        {ch.channel_type === "in_app" ? (
          <span className="grid size-8 flex-none place-items-center rounded-lg bg-brand/10 text-brand">
            <Inbox className="size-4" aria-hidden="true" />
          </span>
        ) : (
          <ProviderMark provider={ch.channel_type} size="md" />
        )}
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="truncate font-medium text-ink">{ch.name}</span>
          {ch.is_default ? <Pill tone="ok" size="sm">{t("alerting.channels.default")}</Pill> : null}
          {isExternal ? <Tag>{channelTag}</Tag> : null}
        </div>
      </div>
      <div className="flex flex-none items-center gap-1">
        {canEdit && isExternal ? (
          <>
            <Button
              size="icon-sm"
              variant="ghost"
              disabled={testing}
              aria-label={t("alerting.channels.test")}
              title={t("alerting.channels.test")}
              onClick={() => onTest(ch)}
            >
              <Send className="ic h-3.5 w-3.5" aria-hidden="true" />
            </Button>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={t("alerting.channels.edit")}
              title={t("alerting.channels.edit")}
              onClick={() => onEdit(ch, desc)}
            >
              <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
            </Button>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={t("common.delete")}
              title={t("common.delete")}
              onClick={() => onDelete(ch)}
            >
              <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </>
        ) : null}
        {canEdit ? (
          <Switch
            checked={ch.enabled}
            aria-label={ch.name}
            onCheckedChange={(v) => onToggle(ch, v)}
            className="ml-1"
          />
        ) : (
          <StatusDot tone={ch.enabled ? "ok" : "off"} />
        )}
      </div>
    </div>
  );
});
