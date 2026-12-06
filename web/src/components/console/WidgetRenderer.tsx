import { LayoutGrid, List, SlidersHorizontal } from "lucide-react";

import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { UnavailableWidgetBody, WidgetShell } from "@/components/console/WidgetShell";
import { AgentWidget } from "@/components/console/widgets/AgentWidget";
import { AppWidget } from "@/components/console/widgets/AppWidget";
import { AutomationWidget } from "@/components/console/widgets/AutomationWidget";
import {
  AgentsCollectionWidget,
  AppsCollectionWidget,
  AutomationsCollectionWidget,
  InfraCollectionWidget,
  TopicsCollectionWidget,
} from "@/components/console/widgets/CollectionWidgets";
import { ClusterWidget, EnvironmentWidget, MachineWidget } from "@/components/console/widgets/InfraWidgets";
import { MonitoringWidget } from "@/components/console/widgets/MonitoringWidget";
import { ProjectWidget, WorkGroupWidget } from "@/components/console/widgets/OrgWidgets";
import { StatsWidget } from "@/components/console/widgets/StatsWidget";
import { TopicWidget } from "@/components/console/widgets/TopicWidget";
import { MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { WIDGET_SPECS, type DesktopWidget, type DesktopZone, type WidgetOptions, type WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import {
  normalizeMonitoringPanel,
  type MonitoringFilterState,
  type MonitoringRangePreset,
} from "@/lib/monitoringPanels";

export interface WidgetRendererProps {
  widget: DesktopWidget;
  zoneId: string;
  zones: DesktopZone[];
  editing: boolean;
  locked?: boolean;
  monitoringRange?: MonitoringRangePreset;
  monitoringFilter?: MonitoringFilterState;
  onResize: (size: WidgetSize) => void;
  onMoveToZone: (targetZoneId: string) => void;
  onRemove: () => void;
  onPatchOptions: (patch: Partial<WidgetOptions>) => void;
  onConfigureMonitoring?: () => void;
}

/**
 * Resolves a desktop widget entry to its live single-object or collection renderer
 * wrapped in the unified WidgetShell.
 */
export function WidgetRenderer({
  widget,
  zoneId,
  zones,
  editing,
  locked = false,
  monitoringRange,
  monitoringFilter,
  onResize,
  onMoveToZone,
  onRemove,
  onPatchOptions,
  onConfigureMonitoring,
}: WidgetRendererProps) {
  const { t } = useI18n();
  const data = useConsoleData();
  const fallbackLabel = t(WIDGET_SPECS[widget.kind].labelKey);

  let label = fallbackLabel;
  let body = null;

  switch (widget.kind) {
    case "topic": {
      const topic = widget.targetId ? data.topicsById.get(widget.targetId) : undefined;
      if (topic) {
        label = topic.title;
        body = <TopicWidget topic={topic} size={widget.size} locked={locked} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "app": {
      const app = widget.targetId ? data.appsById.get(widget.targetId) : undefined;
      if (app) {
        label = app.name;
        body = <AppWidget app={app} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "automation": {
      const workflow = widget.targetId ? data.workflowsById.get(widget.targetId) : undefined;
      if (workflow) {
        label = workflow.name;
        body = <AutomationWidget workflow={workflow} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "agent": {
      const agent = widget.targetId ? data.agentsById.get(widget.targetId) : undefined;
      if (agent) {
        label = agent.name;
        body = <AgentWidget agent={agent} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "machine": {
      const machine = widget.targetId ? data.machinesById.get(widget.targetId) : undefined;
      if (machine) {
        label = machine.name;
        body = <MachineWidget machine={machine} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "cluster": {
      const cluster = widget.targetId ? data.clustersById.get(widget.targetId) : undefined;
      if (cluster) {
        label = cluster.name;
        body = <ClusterWidget cluster={cluster} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "environment": {
      const environment = widget.targetId ? data.environmentsById.get(widget.targetId) : undefined;
      if (environment) {
        label = environment.name;
        body = <EnvironmentWidget environment={environment} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "project": {
      const project = widget.targetId ? data.projectsById.get(widget.targetId) : undefined;
      if (project) {
        label = project.name;
        body = <ProjectWidget project={project} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "group": {
      const group = widget.targetId ? data.groupsById.get(widget.targetId) : undefined;
      if (group) {
        label = group.name;
        body = <WorkGroupWidget group={group} size={widget.size} />;
      } else {
        body = <UnavailableWidgetBody onRemove={onRemove} />;
      }
      break;
    }
    case "stats":
      body = <StatsWidget size={widget.size} options={widget.options} onPatchOptions={onPatchOptions} />;
      break;
    case "monitoring":
      label = widget.options?.monitoring?.title || fallbackLabel;
      body = (
        <MonitoringWidget
          size={widget.size}
          options={widget.options}
          globalRange={monitoringRange}
          globalFilter={monitoringFilter}
          onConfigure={locked ? undefined : onConfigureMonitoring}
        />
      );
      break;
    case "list_topics":
      body = <TopicsCollectionWidget size={widget.size} options={widget.options} onPatchOptions={onPatchOptions} />;
      break;
    case "list_apps":
      body = <AppsCollectionWidget options={widget.options} onPatchOptions={onPatchOptions} />;
      break;
    case "list_automations":
      body = <AutomationsCollectionWidget options={widget.options} onPatchOptions={onPatchOptions} />;
      break;
    case "list_infra":
      body = <InfraCollectionWidget options={widget.options} onPatchOptions={onPatchOptions} />;
      break;
    case "list_agents":
      body = <AgentsCollectionWidget />;
      break;
  }

  const extraMenu =
    widget.kind === "list_topics" && widget.size === "6x4"
      ? (close: () => void) => (
          <>
            <MenuLabel>{t("console.view")}</MenuLabel>
            <MenuItem
              icon={<LayoutGrid className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onPatchOptions({ view: "board" });
              }}
            >
              {t("console.view.board")}
            </MenuItem>
            <MenuItem
              icon={<List className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onPatchOptions({ view: "list" });
              }}
            >
              {t("console.view.list")}
            </MenuItem>
          </>
        )
      : widget.kind === "monitoring"
        ? (close: () => void) => {
            const currentPanel = normalizeMonitoringPanel(widget.options?.monitoring);
            const ranges: MonitoringRangePreset[] = ["15m", "1h", "6h", "24h", "7d"];
            return (
              <>
                {onConfigureMonitoring ? (
                  <MenuItem
                    icon={<SlidersHorizontal className="h-3.5 w-3.5" />}
                    onSelect={() => {
                      close();
                      onConfigureMonitoring();
                    }}
                  >
                    {t("monitoring.panel.configure")}
                  </MenuItem>
                ) : null}
                <MenuSeparator />
                <MenuLabel>{t("monitoring.panel.range")}</MenuLabel>
                <div className="flex flex-wrap gap-1 px-2 pb-1.5 pt-0.5">
                  {ranges.map((r) => (
                    <button
                      key={r}
                      type="button"
                      onClick={() => {
                        onPatchOptions({ monitoring: { ...currentPanel, range: r } });
                        close();
                      }}
                      className={
                        currentPanel.range === r
                          ? "rounded-md border border-brand bg-brand-solid px-2 py-0.5 font-mono text-[11px] text-on-brand"
                          : "rounded-md border border-line bg-surface px-2 py-0.5 font-mono text-[11px] text-ink-2 hover:border-line-2"
                      }
                    >
                      {r}
                    </button>
                  ))}
                </div>
              </>
            );
          }
        : undefined;

  const canPin = locked && (WIDGET_SPECS[widget.kind].singleObject || widget.kind === "monitoring");
  const pinnedInCustom = canPin ? (data.isPinnedInCustomZone?.(widget) ?? false) : false;

  return (
    <WidgetShell
      widget={widget}
      zoneId={zoneId}
      zones={zones}
      label={label}
      editing={editing}
      locked={locked}
      pinned={pinnedInCustom}
      extraMenu={extraMenu}
      onPin={canPin ? () => data.pinToCustomZone(widget, label) : undefined}
      onResize={onResize}
      onMoveToZone={onMoveToZone}
      onRemove={onRemove}
    >
      {body}
    </WidgetShell>
  );
}
