import { useCallback, useEffect, useRef, useState } from "react";
import { MessageSquare, Pencil, Plus, RefreshCw, Send, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { FeishuIntegrationModal } from "@/components/agents/FeishuIntegrationModal";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot, Tag, type PillTone } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { Agent } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import {
  deleteAgentIntegration,
  listAgentIntegrations,
  reconnectAgentIntegration,
  testAgentIntegration,
  updateAgentIntegration,
  type AgentIntegration,
  type IntegrationProviderDescriptor,
} from "@/lib/integrations";
import { useSession } from "@/lib/session";

function statusTone(status: AgentIntegration["status"], enabled: boolean): PillTone {
  if (!enabled) return "neutral";
  if (status === "connected") return "ok";
  if (status === "connecting") return "info";
  if (status === "error") return "err";
  return "neutral";
}

function dotTone(status: AgentIntegration["status"], enabled: boolean): "ok" | "warn" | "err" | "off" {
  if (!enabled) return "off";
  if (status === "connected") return "ok";
  if (status === "connecting") return "warn";
  if (status === "error") return "err";
  return "off";
}

/**
 * Extensible Agent Integrations Hub rendered inside AgentConfigSheet.
 * Lists live connected channels with status/actions and offers the extensible provider catalog below.
 */
export function AgentIntegrationsPane({
  agent,
  members,
  canManage,
  onChanged,
}: {
  agent: Agent;
  members: Member[];
  canManage: boolean;
  onChanged: () => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [items, setItems] = useState<AgentIntegration[]>([]);
  const [providers, setProviders] = useState<IntegrationProviderDescriptor[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<AgentIntegration | null>(null);
  const [initialTab, setInitialTab] = useState<"settings" | "threads">("settings");
  const [deleting, setDeleting] = useState<AgentIntegration | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const onChangedRef = useRef(onChanged);
  onChangedRef.current = onChanged;

  const load = useCallback(async (silent = false) => {
    if (!ws || !agent.id) return;
    if (!silent) setLoading(true);
    setFailure(null);
    try {
      const res = await listAgentIntegrations(config, ws, agent.id);
      setItems(res.items ?? []);
      setProviders(res.providers ?? []);
    } catch (err) {
      setFailure(
        err instanceof ApiFailure
          ? err
          : new ApiFailure({
              code: "unavailable",
              message_key: "error.unavailable",
              retryable: true,
              schema_version: "v1",
              details: {},
            }),
      );
    } finally {
      setLoading(false);
    }
  }, [config, ws, agent.id]);

  useEffect(() => {
    void load();
  }, [load]);

  // Refresh silently while any enabled integration is establishing its WebSocket connection.
  const hasConnecting = items.some((item) => item.enabled && item.status === "connecting");
  useEffect(() => {
    if (!hasConnecting) return;
    const timer = window.setInterval(() => {
      void load(true);
    }, 2000);
    return () => window.clearInterval(timer);
  }, [hasConnecting, load]);

  const handleModalClose = useCallback(() => {
    setModalOpen(false);
    setEditing(null);
  }, []);

  const handleModalSaved = useCallback(() => {
    void load(true);
    onChangedRef.current();
  }, [load]);

  const handleToggle = async (item: AgentIntegration, nextEnabled: boolean) => {
    if (!canManage || busyId) return;
    setBusyId(item.id);
    try {
      await updateAgentIntegration(config, ws, agent.id, item.id, { enabled: nextEnabled }, item.version);
      await load(true);
      onChanged();
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const handleTest = async (item: AgentIntegration) => {
    if (busyId) return;
    setBusyId(item.id);
    try {
      const res = await testAgentIntegration(config, ws, agent.id, item.id);
      if (!res.ok) {
        toast({
          message: res.detail || t("integrations.toast.testFailed"),
          tone: "error",
        });
        return;
      }
      toast({
        message: res.external_name
          ? t("integrations.toast.testOk", { name: res.external_name })
          : t("integrations.toast.testOkSimple"),
      });
      await load(true);
      onChanged();
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.unavailable"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const handleReconnect = async (item: AgentIntegration) => {
    if (busyId) return;
    setBusyId(item.id);
    try {
      await reconnectAgentIntegration(config, ws, agent.id, item.id);
      toast({ message: t("integrations.toast.reconnecting") });
      await load(true);
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.unavailable"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const handleDelete = async () => {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true);
    try {
      await deleteAgentIntegration(config, ws, agent.id, deleting.id);
      toast({ message: t("integrations.toast.deleted") });
      setDeleting(null);
      await load(true);
      onChanged();
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setDeleteBusy(false);
    }
  };

  if (loading) {
    return (
      <div className="flex items-center justify-center py-12">
        <MosaicSpinner size={20} />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-5">
      {failure ? <ErrorNotice failure={failure} onRetry={() => void load()} /> : null}

      {/* Connected Integrations */}
      <section className="flex flex-col gap-2.5">
        <div className="flex items-center justify-between">
          <h3 className="m-0 text-small font-semibold text-ink">
            {t("integrations.connected")}
            {items.length > 0 ? <span className="ml-1.5 font-mono text-micro font-normal text-ink-4">{items.length}</span> : null}
          </h3>
        </div>

        {items.length === 0 ? (
          <div className="rounded-xl border border-dashed border-line-2 bg-surface-2/40 px-4 py-6 text-center text-small text-ink-4">
            {t("integrations.empty")}
          </div>
        ) : (
          <div className="flex flex-col gap-2.5">
            {items.map((item) => {
              const busy = busyId === item.id;
              return (
                <div
                  key={item.id}
                  className="overflow-hidden rounded-xl border border-line bg-surface transition-colors hover:border-line-2"
                >
                  <div className="flex flex-wrap items-center gap-3 px-4 py-3">
                    <ProviderMark provider={item.provider} size="md" />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-base font-medium text-ink">{item.name}</span>
                        <Pill tone={statusTone(item.status, item.enabled)} size="sm">
                          <StatusDot tone={dotTone(item.status, item.enabled)} />
                          {t(`integrations.status.${item.status}`)}
                        </Pill>
                        <Tag>{t(`integrations.mode.${item.connection_mode}`)}</Tag>
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-1.5 text-micro text-ink-4">
                        {item.external_name ? (
                          <>
                            <span className="text-ink-3">{item.external_name}</span>
                            <span aria-hidden="true">·</span>
                          </>
                        ) : null}
                        <span className="font-mono">{t("integrations.stats.threads", { count: item.thread_count })}</span>
                        <span aria-hidden="true">·</span>
                        <span className="font-mono">
                          {t("integrations.stats.messages", { in: item.inbound_count, out: item.outbound_count })}
                        </span>
                      </div>
                    </div>

                    <div className="flex flex-none items-center gap-1">
                      {canManage ? (
                        <>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            disabled={busy}
                            aria-label={t("integrations.action.test")}
                            title={t("integrations.action.test")}
                            onClick={() => void handleTest(item)}
                          >
                            {busy ? <MosaicSpinner size={12} /> : <Send className="ic h-3.5 w-3.5" aria-hidden="true" />}
                          </Button>
                          {item.connection_mode === "websocket" && item.enabled ? (
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              disabled={busy}
                              aria-label={t("integrations.action.reconnect")}
                              title={t("integrations.action.reconnect")}
                              onClick={() => void handleReconnect(item)}
                            >
                              <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
                            </Button>
                          ) : null}
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("integrations.action.threads")}
                            title={t("integrations.action.threads")}
                            onClick={() => {
                              setEditing(item);
                              setInitialTab("threads");
                              setModalOpen(true);
                            }}
                          >
                            <MessageSquare className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("integrations.configure")}
                            title={t("integrations.configure")}
                            onClick={() => {
                              setEditing(item);
                              setInitialTab("settings");
                              setModalOpen(true);
                            }}
                          >
                            <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("common.delete")}
                            title={t("common.delete")}
                            onClick={() => setDeleting(item)}
                          >
                            <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Switch
                            checked={item.enabled}
                            disabled={busy}
                            aria-label={item.name}
                            onCheckedChange={(v) => void handleToggle(item, v)}
                            className="ml-1"
                          />
                        </>
                      ) : null}
                    </div>
                  </div>

                  {item.status === "error" && item.status_message ? (
                    <div className="flex items-center justify-between gap-2 border-t border-err-line bg-err-bg/40 px-4 py-2 text-tiny text-err">
                      <span className="truncate">{item.status_message}</span>
                      {canManage && item.connection_mode === "websocket" ? (
                        <Button size="sm" variant="ghost" onClick={() => void handleReconnect(item)}>
                          {t("integrations.action.reconnect")}
                        </Button>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Extensible Provider Catalog */}
      <section className="flex flex-col gap-2.5">
        <h3 className="m-0 text-small font-semibold text-ink">{t("integrations.catalog")}</h3>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          {providers
            .filter((p) => p.available)
            .map((p) => {
              const label = p.name[locale] ?? p.name.en ?? p.provider;
              return (
                <div
                  key={p.provider}
                  className="flex items-center justify-between gap-3 rounded-xl border border-line bg-surface px-3.5 py-3 transition-colors hover:border-line-2"
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    <ProviderMark provider={p.provider} size="md" />
                    <span className="truncate text-body font-medium text-ink">{label}</span>
                  </div>
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={!canManage}
                    onClick={() => {
                      setEditing(null);
                      setInitialTab("settings");
                      setModalOpen(true);
                    }}
                  >
                    <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t("integrations.add")}
                  </Button>
                </div>
              );
            })}
        </div>

        {providers.some((p) => !p.available) ? (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-dashed border-line bg-surface-2/40 px-3.5 py-2.5">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
              {providers
                .filter((p) => !p.available)
                .map((p) => {
                  const label = p.name[locale] ?? p.name.en ?? p.provider;
                  return (
                    <span key={p.provider} className="inline-flex items-center gap-1.5 text-small text-ink-3">
                      <ProviderMark provider={p.provider} size="sm" />
                      <span>{label}</span>
                    </span>
                  );
                })}
            </div>
            <Tag>{t("integrations.comingSoon")}</Tag>
          </div>
        ) : null}
      </section>

      <FeishuIntegrationModal
        open={modalOpen}
        agentId={agent.id}
        agentName={agent.name}
        editing={editing}
        initialTab={initialTab}
        members={members}
        onClose={handleModalClose}
        onSaved={handleModalSaved}
      />

      <ConfirmDialog
        open={deleting !== null}
        onClose={() => setDeleting(null)}
        title={t("integrations.delete.title", { name: deleting?.name ?? "" })}
        body={t("integrations.delete.body")}
        confirmLabel={t("common.delete")}
        danger
        busy={deleteBusy}
        onConfirm={() => void handleDelete()}
      />
    </div>
  );
}
