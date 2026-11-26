import { useMemo, useState } from "react";

import { ErrorNotice, describeFailure } from "@/components/ErrorNotice";
import { PageScaffold } from "@/components/shell/AppShell";
import { AgentAvatar, AgentPresence } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Gent } from "@/components/gent/Gent";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyHint } from "@/components/ui/empty";
import { Pill, StatusDot } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { clearRuntimeConfig, saveRuntimeConfig, type Plane } from "@/hooks/useControlPlane";
import { getJson } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import { shortId } from "@/lib/ids";
import { deriveMessages, derivePresence, deriveRound, PRESENCE_RULES, PRESENCE_STATES, transitionFor } from "@/lib/presence";
import { usePreferences, type ThemePreference } from "@/providers/preferences";

/**
 * Development baseline page, outside the product navigation.
 *
 * It proves the token and motion work, that Gent state comes from the contract,
 * and that the meta plus SSE read path reports stable error codes.
 */
export function BaselinePage({ plane }: { plane: Plane }) {
  const { t, locale, available, setLocale } = useI18n();
  const preferences = usePreferences();
  const { config, meta, stream } = plane;

  const presence = useMemo(() => derivePresence(stream.events), [stream.events]);
  const round = useMemo(() => deriveRound(stream.events), [stream.events]);
  const messages = useMemo(() => deriveMessages(stream.events), [stream.events]);
  const recent = stream.events.slice(-8).reverse();

  const [probe, setProbe] = useState<ApiFailure | null>(null);
  const [draft, setDraft] = useState({
    baseUrl: plane.baseUrl,
    workspaceId: config.workspaceId ?? "",
    token: config.token ?? "",
  });
  const [connecting, setConnecting] = useState(false);

  const configured = Boolean(config.workspaceId && config.token);

  const runProbe = async () => {
    setProbe(null);
    try {
      await getJson<unknown>(config, "/api/v1/workspaces");
      setProbe(null);
    } catch (error) {
      setProbe(error instanceof ApiFailure ? error : new ApiFailure({ code: "internal_error", message_key: "error.internal_error", retryable: true, schema_version: "v1" }));
    }
  };

  return (
    <>
      <PageScaffold wide>

        <div className="grid gap-4">
          <Card>
            <CardHeader>
              <CardTitle>{t("baseline.appearance")}</CardTitle>
              <span className="ml-auto text-tiny text-ink-4">{preferences.motion === "reduced" ? t("gent.motionReduce") : t("gent.motionFull")}</span>
            </CardHeader>
            <CardContent className="grid gap-4">
              <Row label={t("gent.theme")}>
                <Segmented<ThemePreference>
                  value={preferences.theme}
                  onValueChange={preferences.setTheme}
                  size="sm"
                  options={[
                    { value: "light", label: t("gent.light") },
                    { value: "dark", label: t("gent.dark") },
                    { value: "system", label: t("gent.system") },
                  ]}
                />
              </Row>
              <Row label={t("gent.motionReduce")}>
                <div className="flex items-center gap-3">
                  <Gent expression="thinking" animation="thinking" className="h-8 w-8" />
                  <Switch checked={preferences.reduceMotion} onCheckedChange={preferences.setReduceMotion} aria-label={t("gent.motionReduce")} />
                </div>
              </Row>
              <Row label={t("baseline.locales")}>
                <Segmented
                  value={locale}
                  onValueChange={setLocale}
                  size="sm"
                  options={available.map((item) => ({ value: item, label: item }))}
                />
              </Row>
            </CardContent>
          </Card>

          <Card id="gent-states">
            <CardHeader>
              <CardTitle>{t("gent.states")}</CardTitle>
              <span className="ml-auto text-tiny text-ink-4">presence-map.json</span>
            </CardHeader>
            <CardContent className="grid grid-cols-2 gap-3 desk:grid-cols-4">
              {PRESENCE_STATES.map((state) => {
                const rule = PRESENCE_RULES[state];
                return (
                  <div
                    key={state}
                    data-state={state}
                    className="flex flex-col items-center gap-2 rounded-lg border border-line-soft bg-surface-2 px-3 py-4"
                  >
                    <AgentAvatar who="beacon" size={54} state={state} />
                    <b className="text-body font-semibold text-ink">{t(rule.labelKey)}</b>
                    <code className="text-micro text-ink-4">{rule.animationId}</code>
                  </div>
                );
              })}
            </CardContent>
          </Card>

          <div className="grid gap-4 desk:grid-cols-2">
            <Card id="gent-loader">
              <CardHeader>
                <CardTitle>{t("baseline.loader")}</CardTitle>
                <span className="ml-auto text-tiny text-ink-4">loader.assemble · 2200ms</span>
              </CardHeader>
              <CardContent className="grid place-items-center gap-4 py-6">
                <GentLoader size={96} label={t("gent.loading")} />
                <div className="flex items-center gap-2">
                  <Button variant="primary" disabled className="opacity-100">
                    <MosaicSpinner size={14} />
                    {t("gent.inlineLoading")}
                  </Button>
                  <Button>
                    <MosaicSpinner size={14} />
                    {t("gent.inlineLoading")}
                  </Button>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>{t("baseline.instance")}</CardTitle>
                <span className="ml-auto text-tiny text-ink-4">GET /api/v1/meta</span>
              </CardHeader>
              <CardContent className="grid gap-2 text-body">
                {meta.meta ? (
                  <>
                    <KeyValue
                      label={t("baseline.instanceMode")}
                      value={t(meta.meta.instance_mode === "hosted" ? "baseline.modeHosted" : "baseline.modeSelfHosted")}
                    />
                    <KeyValue label={t("baseline.locales")} value={meta.meta.locales.join(" · ")} />
                    <KeyValue label={t("baseline.retryMax")} value={String(meta.meta.limits.run_retry_max_attempts ?? "—")} />
                    <KeyValue label={t("baseline.replayMax")} value={String(meta.meta.limits.event_replay_max ?? "—")} />
                    <KeyValue label={t("baseline.heartbeatTimeout")} value={`${meta.meta.limits.run_heartbeat_timeout_seconds ?? "—"} s`} />
                  </>
                ) : meta.loading ? (
                  <span className="text-ink-3">{t("gent.inlineLoading")}</span>
                ) : (
                  <span className="text-ink-3">{t("baseline.notConnected.title")}</span>
                )}
                {meta.failure ? <ErrorNotice failure={meta.failure} onRetry={meta.reload} /> : null}
              </CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader>
              <CardTitle>{t("baseline.connection")}</CardTitle>
              <span className="ml-auto flex items-center gap-2 text-tiny text-ink-3">
                <StatusDot tone={stream.status === "open" ? "ok" : stream.status === "error" ? "err" : "idle"} />
                {stream.status}
                <code className="text-micro">{`#${stream.cursor}`}</code>
              </span>
            </CardHeader>
            <CardContent className="grid gap-3">
              <div className="flex flex-wrap items-center gap-2">
                <Pill tone="outline">{`${t("baseline.cursor")} ${stream.cursor}`}</Pill>
                <Pill tone="outline">{`${t("baseline.heartbeat")} ${stream.heartbeatAt ? new Date(stream.heartbeatAt).toLocaleTimeString() : "—"}`}</Pill>
                {stream.resetReason ? <Pill tone="warn">{`${t("baseline.reset")} · ${stream.resetReason}`}</Pill> : null}
                <Pill tone="outline">{`${t("baseline.events")} ${stream.events.length}`}</Pill>
              </div>

              {presence.agents.size > 0 ? (
                <div className="presence">
                  {[...presence.agents.values()].map((entry) => (
                    <AgentPresence key={entry.agentId} who="gent" name={shortId(entry.agentId)} state={entry.state} />
                  ))}
                </div>
              ) : null}

              {round ? (
                <div className="flex flex-wrap items-center gap-2 text-body">
                  <Pill tone="brand">{t(round.mode === "free" ? "round.mode.free" : "round.mode.directed")}</Pill>
                  <Pill tone={round.status === "open" ? "info" : "neutral"}>{t(round.status === "open" ? "round.state.open" : "round.state.ended")}</Pill>
                  {round.silent ? <Pill tone="neutral">{t("round.state.silent")}</Pill> : null}
                  <code className="text-micro text-ink-4">{shortId(round.roundId)}</code>
                </div>
              ) : null}

              {messages.size > 0 ? (
                <div className="flex flex-wrap items-center gap-2">
                  {[...messages.values()].slice(-4).map((message) => (
                    <Pill key={message.messageId} tone={message.status === "failed" ? "err" : message.status === "processed" ? "ok" : "outline"}>
                      {`${shortId(message.messageId)} · ${t(`message.state.${message.status}`)}`}
                    </Pill>
                  ))}
                </div>
              ) : null}

              {stream.failure ? <ErrorNotice failure={stream.failure} onRetry={stream.retry} /> : null}

              <div className="divide-y divide-line-soft rounded-lg border border-line-soft">
                {recent.length === 0 ? (
                  <EmptyHint className="py-5" title={t("baseline.eventsEmpty.title")} />
                ) : (
                  recent.map((envelope) => {
                    const transition = transitionFor(envelope);
                    return (
                      <div key={envelope.event_id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-mini">
                        <code className="text-micro text-ink-4">{`#${envelope.sequence}`}</code>
                        <span className="font-medium text-ink">{envelope.type}</span>
                        <span className="text-ink-4">{shortId(envelope.subject?.agent_id ?? envelope.subject?.run_id ?? envelope.subject?.topic_id)}</span>
                        <span className="ml-auto flex items-center gap-2">
                          {transition ? <Pill tone="outline">{t(PRESENCE_RULES[transition.state].labelKey)}</Pill> : null}
                          <span className="text-micro text-ink-4">{envelope.occurred_at}</span>
                        </span>
                      </div>
                    );
                  })
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" onClick={runProbe} disabled={!config.baseUrl}>
                  GET /workspaces
                </Button>
                {probe ? (
                  <span className="text-tiny text-ink-3">
                    <code className="mr-1.5 rounded-xs bg-surface-3 px-1.5 py-0.5 text-micro">{probe.code}</code>
                    {describeFailure(probe, t).title}
                    {describeFailure(probe, t).phase ? ` · ${t("baseline.phase")} ${describeFailure(probe, t).phase}` : ""}
                  </span>
                ) : null}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>{t("baseline.connectionSettings")}</CardTitle>
              <span className="ml-auto text-tiny text-ink-4">
                <code>VITE_PODGENTS_API_BASE</code> · <code>VITE_PODGENTS_WORKSPACE_ID</code> · <code>VITE_PODGENTS_TOKEN</code>
              </span>
            </CardHeader>
            <CardContent className="grid gap-3">
              <form
                className="grid gap-3"
                onSubmit={(event) => {
                  event.preventDefault();
                  void (async () => {
                    setConnecting(true);
                    try {
                      await plane.connect(draft.baseUrl);
                      saveRuntimeConfig({ workspaceId: draft.workspaceId, token: draft.token });
                      window.location.reload();
                    } finally {
                      setConnecting(false);
                    }
                  })();
                }}
              >
                <Field label="Base URL" value={draft.baseUrl} onChange={(value) => setDraft({ ...draft, baseUrl: value })} />
                <Field label="Workspace ID" value={draft.workspaceId} onChange={(value) => setDraft({ ...draft, workspaceId: value })} />
                <Field label="Token" value={draft.token} onChange={(value) => setDraft({ ...draft, token: value })} type="password" />
              </form>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  variant="primary"
                  disabled={connecting}
                  onClick={() => {
                    void (async () => {
                      setConnecting(true);
                      try {
                        await plane.connect(draft.baseUrl);
                        saveRuntimeConfig({ workspaceId: draft.workspaceId, token: draft.token });
                        window.location.reload();
                      } finally {
                        setConnecting(false);
                      }
                    })();
                  }}
                >
                  {t("baseline.save")}
                </Button>
                <Button
                  size="sm"
                  onClick={() => {
                    clearRuntimeConfig();
                    plane.reset();
                    window.location.reload();
                  }}
                >
                  {t("baseline.clear")}
                </Button>
                <span className="text-tiny text-ink-4">{configured ? `override · ${shortId(config.workspaceId)}` : t("baseline.notConnected.title")}</span>
              </div>
            </CardContent>
          </Card>
        </div>
      </PageScaffold>
    </>
  );
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-center gap-4">
      <span className="w-32 flex-none text-body text-ink-2">{label}</span>
      <div className="flex-1">{children}</div>
    </div>
  );
}

function KeyValue({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center gap-3">
      <span className="w-32 flex-none text-tiny text-ink-3">{label}</span>
      <span className="truncate font-mono text-mini text-ink">{value}</span>
    </div>
  );
}

function Field({
  label,
  value,
  onChange,
  type = "text",
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  type?: string;
}) {
  return (
    <label className="flex items-center gap-3">
      <span className="w-32 flex-none text-tiny text-ink-3">{label}</span>
      <input
        type={type}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        className={cn(
          "h-8 w-full min-w-0 flex-1 rounded-sm border border-line-2 bg-surface px-2.5 font-mono text-mini text-ink",
          "outline-none transition-colors duration-150 focus:border-brand-400 focus:shadow-ring",
        )}
      />
    </label>
  );
}
