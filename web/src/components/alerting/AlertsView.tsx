import { Plus } from "lucide-react";

import { AlertChannelDialog } from "@/components/alerting/AlertChannelDialog";
import { AlertDetailSheet } from "@/components/alerting/AlertDetailSheet";
import { AlertEventsPanel } from "@/components/alerting/AlertEventsPanel";
import { AlertRuleSheet, type AlertTargetsCatalog } from "@/components/alerting/AlertRuleSheet";
import { AlertRulesPanel } from "@/components/alerting/AlertRulesPanel";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { AlertSilencesPanel } from "@/components/alerting/AlertSilencesPanel";
import { AlertSubscriptionsPanel } from "@/components/alerting/AlertSubscriptionsPanel";
import { AlertKpiStrip } from "@/components/alerting/alertViewHelpers";
import { useAlertsController, type AlertSubView } from "@/components/alerting/useAlertsController";
import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { Segmented } from "@/components/ui/segmented";
import { LoadingPanel } from "@/components/ui/state-panel";
import type { AlertSummary } from "@/lib/alerting";
import { useI18n } from "@/lib/i18n";
import type { MetricDescriptor } from "@/lib/monitoring";
import { replaceHash } from "@/lib/router";

/** Manages workspace alert events, rules, silences, subscriptions, and channels. */
export function AlertsView({
  initialEventId,
  initialScopeKind,
  initialScopeId,
  refreshTick,
  canEdit,
  targets,
  observedMetrics,
  onSummaryChange,
}: {
  initialEventId?: string;
  initialScopeKind?: string;
  initialScopeId?: string;
  refreshTick: number;
  canEdit: boolean;
  targets: AlertTargetsCatalog;
  observedMetrics: MetricDescriptor[];
  onSummaryChange?: (summary: AlertSummary) => void;
}) {
  const { t } = useI18n();
  const ctrl = useAlertsController({
    initialEventId,
    initialScopeKind,
    initialScopeId,
    refreshTick,
    onSummaryChange,
  });

  return (
    <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
      {ctrl.failure ? <ErrorNotice failure={ctrl.failure} onRetry={() => void ctrl.loadAll(false)} /> : null}

      <AlertKpiStrip summary={ctrl.summary} />

      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented
          size="sm"
          value={ctrl.subView}
          label={t("alerting.title")}
          options={[
            { value: "events", label: t("alerting.sub.events") },
            { value: "rules", label: t("alerting.sub.rules") },
            { value: "silences", label: t("alerting.sub.silences") },
            { value: "subscriptions", label: t("alerting.sub.subscriptions") },
          ]}
          onValueChange={(v) => ctrl.setSubView(v as AlertSubView)}
        />

        <div className="flex items-center gap-2">
          {ctrl.subView === "silences" && canEdit ? (
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                ctrl.setSilencingEvent(null);
                ctrl.setSilenceOpen(true);
              }}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("alerting.silences.add")}
            </Button>
          ) : ctrl.subView !== "silences" && canEdit ? (
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                ctrl.setEditingRule(null);
                ctrl.setRuleSheetOpen(true);
              }}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("alerting.rules.add")}
            </Button>
          ) : null}
        </div>
      </div>

      {ctrl.loading && !ctrl.summary ? (
        <LoadingPanel label={t("common.loading")} className="min-h-[300px]" />
      ) : ctrl.subView === "events" ? (
        <AlertEventsPanel
          events={ctrl.filteredEvents}
          eventStatus={ctrl.eventStatus}
          eventSeverity={ctrl.eventSeverity}
          eventScope={ctrl.eventScope}
          eventSearch={ctrl.eventSearch}
          canEdit={canEdit}
          canRespond={ctrl.canRespond}
          onStatusChange={ctrl.setEventStatus}
          onSeverityChange={ctrl.setEventSeverity}
          onScopeChange={ctrl.handleEventScopeChange}
          onSearchChange={ctrl.setEventSearch}
          onSelectEvent={ctrl.setDetailEventId}
          onAck={(ev) => void ctrl.quickAck(ev)}
          onResolve={(ev) => void ctrl.quickResolve(ev)}
          onSilence={ctrl.handleOpenSilence}
        />
      ) : ctrl.subView === "rules" ? (
        <AlertRulesPanel
          rules={ctrl.filteredRules}
          ruleScope={ctrl.ruleScope}
          ruleSource={ctrl.ruleSource}
          ruleSearch={ctrl.ruleSearch}
          selectedRuleIds={ctrl.selectedRuleIds}
          allFilteredRulesSelected={ctrl.allFilteredRulesSelected}
          canEdit={canEdit}
          onScopeChange={ctrl.handleRuleScopeChange}
          onSourceChange={ctrl.setRuleSource}
          onSearchChange={ctrl.setRuleSearch}
          onToggleSelectAll={ctrl.toggleSelectAllRules}
          onToggleSelectRule={ctrl.toggleSelectRule}
          onBatchSubscribe={(action) => void ctrl.handleBatchSubscribe(action)}
          onToggleRule={(rule, checked) => void ctrl.handleToggleRule(rule, checked)}
          onEditRule={ctrl.handleEditRule}
          onDeleteRule={ctrl.setDeletingRule}
        />
      ) : ctrl.subView === "silences" ? (
        <AlertSilencesPanel
          silences={ctrl.silences}
          canEdit={canEdit}
          onExpireSilence={(id) => void ctrl.handleExpireSilence(id)}
        />
      ) : (
        <AlertSubscriptionsPanel
          subscriptions={ctrl.subscriptions}
          channels={ctrl.channels}
          channelCatalog={ctrl.channelCatalog}
          targets={targets}
          subScopeKind={ctrl.subScopeKind}
          subScopeId={ctrl.subScopeId}
          canEdit={canEdit}
          testingChannelId={ctrl.testingChannelId}
          onSubScopeKindChange={ctrl.handleSubScopeKindChange}
          onSubScopeIdChange={ctrl.setSubScopeId}
          onAddSubscription={() => void ctrl.handleAddObjectSubscription()}
          onDeleteSubscription={(id) => void ctrl.handleDeleteSubscription(id)}
          onToggleChannel={(ch, v) => void ctrl.handleToggleChannel(ch, v)}
          onTestChannel={(ch) => void ctrl.handleTestChannel(ch)}
          onEditChannel={ctrl.handleEditChannel}
          onDeleteChannel={ctrl.setDeletingChannel}
          onAddChannel={ctrl.handleAddChannel}
        />
      )}

      <AlertRuleSheet
        open={ctrl.ruleSheetOpen}
        editing={ctrl.editingRule}
        presets={ctrl.presets}
        observedMetrics={observedMetrics}
        targets={targets}
        onClose={() => {
          ctrl.setRuleSheetOpen(false);
          ctrl.setEditingRule(null);
        }}
        onSaved={() => void ctrl.loadAll(true)}
      />

      <AlertDetailSheet
        eventId={ctrl.detailEventId}
        onClose={() => {
          ctrl.setDetailEventId(null);
          if (initialEventId) replaceHash("monitoring/alerts");
        }}
        onChanged={() => void ctrl.loadAll(true)}
        onSilence={canEdit ? ctrl.handleOpenSilence : undefined}
      />

      <AlertSilenceDialog
        open={ctrl.silenceOpen}
        event={ctrl.silencingEvent}
        onClose={() => {
          ctrl.setSilenceOpen(false);
          ctrl.setSilencingEvent(null);
        }}
        onSaved={() => void ctrl.loadAll(true)}
      />

      <AlertChannelDialog
        open={ctrl.channelDialogOpen}
        editing={ctrl.editingChannel}
        channelDescriptor={ctrl.selectedChannelDesc}
        onClose={() => {
          ctrl.setChannelDialogOpen(false);
          ctrl.setEditingChannel(null);
          ctrl.setSelectedChannelDesc(null);
        }}
        onSaved={() => void ctrl.loadAll(true)}
      />

      <Modal
        open={ctrl.deletingChannel !== null}
        onClose={() => ctrl.setDeletingChannel(null)}
        parent={t("alerting.channels.title")}
        title={t("alerting.channels.deleteConfirm", { name: ctrl.deletingChannel?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => ctrl.setDeletingChannel(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void ctrl.handleDeleteChannel()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="text-small text-ink-3">{ctrl.deletingChannel?.name}</div>
      </Modal>

      <Modal
        open={ctrl.deletingRule !== null}
        onClose={() => ctrl.setDeletingRule(null)}
        parent={t("alerting.title")}
        title={t("alerting.rules.deleteConfirm", { name: ctrl.deletingRule?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => ctrl.setDeletingRule(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void ctrl.handleDeleteRule()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="font-mono text-tiny text-ink-3">{ctrl.deletingRule?.compiled_promql}</div>
      </Modal>
    </div>
  );
}
