import { memo } from "react";
import { BellOff, Check, CheckCircle2, Search } from "lucide-react";

import { eventStateTone, guessUnit, severityTone } from "@/components/alerting/alertViewHelpers";
import { formatMetricValue } from "@/components/monitoring/MetricChart";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { AlertEvent } from "@/lib/alerting";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";

export type AlertEventStatusFilter = "active" | "history" | "all";

interface AlertEventsPanelProps {
  events: AlertEvent[];
  eventStatus: AlertEventStatusFilter;
  eventSeverity: string;
  eventScope: string;
  eventSearch: string;
  canEdit: boolean;
  canRespond: boolean;
  onStatusChange: (status: AlertEventStatusFilter) => void;
  onSeverityChange: (severity: string) => void;
  onScopeChange: (scope: string) => void;
  onSearchChange: (search: string) => void;
  onSelectEvent: (eventId: string) => void;
  onAck: (ev: AlertEvent) => void;
  onResolve: (ev: AlertEvent) => void;
  onSilence: (ev: AlertEvent) => void;
}

/** Renders the alert events filter bar and table. */
export const AlertEventsPanel = memo(function AlertEventsPanel({
  events,
  eventStatus,
  eventSeverity,
  eventScope,
  eventSearch,
  canEdit,
  canRespond,
  onStatusChange,
  onSeverityChange,
  onScopeChange,
  onSearchChange,
  onSelectEvent,
  onAck,
  onResolve,
  onSilence,
}: AlertEventsPanelProps) {
  const { t } = useI18n();

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <Segmented
            size="sm"
            value={eventStatus}
            label={t("alerting.sub.events")}
            options={[
              { value: "active", label: t("alerting.filter.active") },
              { value: "history", label: t("alerting.filter.history") },
              { value: "all", label: t("monitoring.target.all") },
            ]}
            onValueChange={(v) => onStatusChange(v as AlertEventStatusFilter)}
          />
          <Select value={eventSeverity} onValueChange={onSeverityChange}>
            <SelectTrigger className="h-8 w-[124px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="all">{t("alerting.filter.allSeverities")}</SelectItem>
                <SelectItem value="critical">{t("alerting.severity.critical")}</SelectItem>
                <SelectItem value="warning">{t("alerting.severity.warning")}</SelectItem>
                <SelectItem value="info">{t("alerting.severity.info")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <Select value={eventScope} onValueChange={onScopeChange}>
            <SelectTrigger className="h-8 w-[124px]">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="all">{t("alerting.filter.allScopes")}</SelectItem>
                <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
        <div className="relative w-full sm:w-60">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
          <Input
            value={eventSearch}
            placeholder={t("alerting.events.search")}
            className="h-8 pl-8"
            onChange={(e) => onSearchChange(e.target.value)}
          />
        </div>
      </div>

      <SectionCard title={t("alerting.sub.events")} count={events.length} bodyClassName="p-0">
        {events.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center">
            <CheckCircle2 className="size-5 text-ok" aria-hidden="true" />
            <div className="text-body text-ink-3">{t("alerting.events.empty")}</div>
          </div>
        ) : (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("alerting.col.alert")}</TableHead>
                  <TableHead>{t("alerting.col.target")}</TableHead>
                  <TableHead>{t("alerting.col.value")}</TableHead>
                  <TableHead>{t("alerting.col.state")}</TableHead>
                  <TableHead>{t("alerting.col.started")}</TableHead>
                  <TableHead className="text-right">{t("alerting.col.actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((ev) => (
                  <AlertEventRow
                    key={ev.id}
                    ev={ev}
                    canEdit={canEdit}
                    canRespond={canRespond}
                    onSelect={onSelectEvent}
                    onAck={onAck}
                    onResolve={onResolve}
                    onSilence={onSilence}
                  />
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </SectionCard>
    </div>
  );
});

const AlertEventRow = memo(function AlertEventRow({
  ev,
  canEdit,
  canRespond,
  onSelect,
  onAck,
  onResolve,
  onSilence,
}: {
  ev: AlertEvent;
  canEdit: boolean;
  canRespond: boolean;
  onSelect: (eventId: string) => void;
  onAck: (ev: AlertEvent) => void;
  onResolve: (ev: AlertEvent) => void;
  onSilence: (ev: AlertEvent) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const unit = guessUnit(ev.metric_name);

  return (
    <TableRow
      className="cursor-pointer transition-colors hover:bg-surface-2/60"
      onClick={() => onSelect(ev.id)}
    >
      <TableCell>
        <div className="flex min-w-0 items-center gap-2">
          <Pill tone={severityTone(ev.severity)} size="sm">
            {t(`alerting.severity.${ev.severity}`)}
          </Pill>
          <span className="truncate font-medium text-ink">{ev.rule_name}</span>
          {ev.silenced ? (
            <Tag>
              <BellOff className="mr-1 size-3" aria-hidden="true" />
              {t("alerting.state.silenced")}
            </Tag>
          ) : null}
        </div>
      </TableCell>
      <TableCell>
        <div className="flex items-center gap-1.5">
          <Tag>{t(`alerting.scope.${ev.scope_kind}`)}</Tag>
          {ev.scope_kind !== "system" && ev.scope_id ? (
            <EntityLink
              kind={ev.scope_kind as EntityKind}
              id={ev.scope_id}
              name={ev.target_name || ev.scope_id.slice(0, 8)}
              className="truncate text-small text-ink-2"
            />
          ) : (
            <span className="truncate text-small text-ink-2">{ev.target_name || "PodGents"}</span>
          )}
        </div>
      </TableCell>
      <TableCell className="font-mono text-small">
        {formatMetricValue(ev.trigger_value, unit)} {ev.operator}{" "}
        {formatMetricValue(ev.threshold, unit)}
      </TableCell>
      <TableCell>
        <Pill tone={eventStateTone(ev.state)} size="sm">
          {t(`alerting.state.${ev.state}`)}
        </Pill>
      </TableCell>
      <TableCell className="text-tiny text-ink-4">{format.relative(ev.started_at)}</TableCell>
      <TableCell
        className="text-right"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="inline-flex items-center justify-end gap-1">
          {canRespond && ev.state === "firing" ? (
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={t("alerting.action.ack")}
              title={t("alerting.action.ack")}
              onClick={() => onAck(ev)}
            >
              <Check className="ic" aria-hidden="true" />
            </Button>
          ) : null}
          {ev.state === "firing" || ev.state === "acknowledged" ? (
            <>
              {canEdit ? (
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("alerting.action.silence")}
                  title={t("alerting.action.silence")}
                  onClick={() => onSilence(ev)}
                >
                  <BellOff className="ic" aria-hidden="true" />
                </Button>
              ) : null}
              {canRespond ? (
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("alerting.action.resolve")}
                  title={t("alerting.action.resolve")}
                  onClick={() => onResolve(ev)}
                >
                  <CheckCircle2 className="ic" aria-hidden="true" />
                </Button>
              ) : null}
            </>
          ) : null}
        </div>
      </TableCell>
    </TableRow>
  );
});
