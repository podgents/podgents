import { KeyRound, Plus, Trash2, X } from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Switch } from "@/components/ui/switch";
import { Pill, Tag } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import type { AgentMcpRef, RuntimeMCPServer } from "@/lib/catalog";
import type { Connection } from "@/lib/identity";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import type { ApiFailure } from "@/lib/errors";
import type { VariableDraft } from "./draft";
import { variableIssues } from "./draft";

export interface ExtensionsPaneProps {
  mcp: string[];
  onMcpChange: (ids: string[]) => void;
  connections: Connection[] | null;
  connectionsLoading: boolean;
  connectionsFailure: ApiFailure | null;
  onConnectionsReload: () => void;
  boundRefs: AgentMcpRef[];
  /** Runtime MCP servers discovered on this machine (read-only list; secrets never leave the machine). */
  tool?: string;
  runtimeMcpServers?: RuntimeMCPServer[] | null;
  runtimeMcpLoading?: boolean;
  runtimeMcpFailure?: ApiFailure | null;
  onRuntimeMcpReload?: () => void;
  variables: VariableDraft[];
  onVariablesChange: (next: VariableDraft[]) => void;
  readOnly?: boolean;
}


/**
 * MCP and runtime variables.
 *
 * MCP lists only real connections with kind=mcp in the space. Variables use keep / set / clear;
 * existing secret values are never echoed back and masks are never written. Stale bindings stay
 * visible with a warning and must be removed explicitly before saving.
 */
export function ExtensionsPane({
  mcp,
  onMcpChange,
  connections,
  connectionsLoading,
  connectionsFailure,
  onConnectionsReload,
  boundRefs,
  tool,
  runtimeMcpServers,
  runtimeMcpLoading,
  runtimeMcpFailure,
  onRuntimeMcpReload,
  variables,
  onVariablesChange,
  readOnly,
}: ExtensionsPaneProps) {
  const { t } = useI18n();
  const mcpConnections = (connections ?? []).filter((connection) => connection.kind === "mcp");
  const mcpRuntime = (runtimeMcpServers ?? []).filter((server) => !tool || server.tool === tool);
  const selected = new Set(mcp);
  const catalogIds = new Set(mcpConnections.map((connection) => connection.id));
  const missing = boundRefs.filter((ref) => !catalogIds.has(ref.connection_id));
  const issues = variableIssues(variables);
  const issueFor = (index: number) => issues.find((issue) => issue.index === index);

  const toggleMcp = (id: string) => {
    const next = new Set(selected);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    onMcpChange([...next]);
  };

  const updateVariable = (index: number, patch: Partial<VariableDraft>) => {
    onVariablesChange(variables.map((variable, current) => (current === index ? { ...variable, ...patch } : variable)));
  };

  return (
    <div className="flex flex-col gap-4" inert={readOnly ? true : undefined}>
      <Card>
        <CardHeader>
          <CardTitle>{t("agent.mcp.title")}</CardTitle>
          <span className="text-mini text-ink-3">{t("agent.mcp.hint")}</span>
          <a href="#/settings/connections" className="ml-auto text-small font-medium text-brand-500 hover:underline">
            {t("agent.mcp.manage")}
          </a>
        </CardHeader>
        <CardContent className="p-0">
          {connectionsFailure ? (
            <div className="p-4">
              <ErrorNotice failure={connectionsFailure} onRetry={onConnectionsReload} />
            </div>
          ) : connectionsLoading ? (
            <StatePanel kind="loading" title={t("common.loading")} />
          ) : mcpConnections.length === 0 && missing.length === 0 ? (
            <EmptyState size="sm" prop="plug" className="py-8" title={t("agent.mcp.empty")} />
          ) : (
            <ul className="m-0 flex list-none flex-col p-0">
              {mcpConnections.map((connection) => {
                const checked = selected.has(connection.id);
                return (
                  <li key={connection.id} className="border-b border-line-soft last:border-b-0">
                    <label className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left transition-colors duration-150 hover:bg-surface-2 focus-within:shadow-ring">
                      <Checkbox checked={checked} onCheckedChange={() => toggleMcp(connection.id)} />
                      <span className="min-w-0 flex-1">
                        <b className="block truncate text-body font-semibold text-ink">{connection.name}</b>
                        <span className="block truncate font-mono text-tiny text-ink-3">
                          {connection.endpoint || connection.id}
                        </span>
                      </span>
                      {!connection.secret_configured ? null : (
                        <Pill tone="outline" size="sm">
                          {t("agent.mcp.secretSet")}
                        </Pill>
                      )}
                    </label>
                  </li>
                );
              })}
              {missing.map((ref) => (
                <li key={ref.connection_id} className="border-b border-line-soft last:border-b-0">
                  <div className="flex items-center gap-3 bg-err-bg/40 px-4 py-3">
                    <span className="min-w-0 flex-1">
                      <b className="block truncate text-body font-semibold text-ink">{ref.name || ref.connection_id}</b>
                      <span className="block text-tiny text-err">{t("agent.mcp.unavailable")}</span>
                    </span>
                    <Button size="sm" onClick={() => onMcpChange(mcp.filter((id) => id !== ref.connection_id))}>
                      {t("agent.skills.remove")}
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("agent.runtimeMcp.title")}</CardTitle>
          <span className="text-mini text-ink-3">{t("agent.runtimeMcp.hint")}</span>
          {onRuntimeMcpReload ? (
            <Button
              size="sm"
              variant="ghost"
              className="ml-auto"
              onClick={onRuntimeMcpReload}
              disabled={runtimeMcpLoading}
            >
              {t("settings.skills.runtimeReprobe")}
            </Button>
          ) : null}
        </CardHeader>
        <CardContent className="p-0">
          {runtimeMcpFailure ? (
            <div className="p-4">
              <ErrorNotice failure={runtimeMcpFailure} onRetry={onRuntimeMcpReload} />
            </div>
          ) : runtimeMcpLoading ? (
            <StatePanel kind="loading" title={t("common.loading")} />
          ) : mcpRuntime.length === 0 ? (
            <p className="m-0 px-4 py-3 text-mini text-ink-3">{t("agent.runtimeMcp.empty")}</p>
          ) : (
            <ul className="m-0 flex list-none flex-col p-0">
              {mcpRuntime.map((server) => (
                <li key={`${server.tool}:${server.name}`} className="border-b border-line-soft last:border-b-0">
                  <div className="flex items-center gap-3 px-4 py-3">
                    <span className="min-w-0 flex-1">
                      <b className="block truncate text-body font-semibold text-ink">{server.name}</b>
                      <span className="block truncate text-tiny text-ink-3">{server.tool}</span>
                    </span>
                    {server.transport ? <Tag className="font-mono">{server.transport}</Tag> : null}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("agent.vars.title")}</CardTitle>
          <span className="text-mini text-ink-3">{t("agent.vars.hint")}</span>
          <Button
            size="sm"
            className="ml-auto"
            onClick={() =>
              onVariablesChange([
                ...variables,
                { key: "", secret: true, configured: false, mode: "set", value: "" },
              ])
            }
          >
            <Plus className="ic" aria-hidden="true" />
            {t("agent.vars.add")}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-2.5">
          {variables.length === 0 ? (
            <p className="m-0 text-body text-ink-3">{t("agent.vars.empty")}</p>
          ) : null}
          {variables.map((variable, index) => {
            const issue = issueFor(index);
            return (
              <div
                key={`${variable.key}-${index}`}
                className={cn(
                  "rounded-[10px] border border-line bg-surface-2 p-3",
                  issue && "border-err-line bg-err-bg/40",
                )}
              >
                <div className="flex flex-wrap items-center gap-2.5">
                  <Input
                    aria-label={t("agent.vars.key")}
                    value={variable.key}
                    onChange={(event) => updateVariable(index, { key: event.target.value })}
                    placeholder={t("agent.vars.keyPlaceholder")}
                    className="h-8 w-full font-mono text-mini sm:w-[200px]"
                    disabled={variable.configured}
                  />
                  <label className="flex items-center gap-2 text-small text-ink-2">
                    <Switch
                      checked={variable.secret}
                      disabled={variable.configured}
                      onCheckedChange={(checked) => updateVariable(index, { secret: checked })}
                      aria-label={t("agent.vars.secret")}
                      title={variable.configured ? t("agent.vars.secretLocked") : undefined}
                    />
                    {t("agent.vars.secret")}
                  </label>
                  <div className="ml-auto flex flex-none items-center gap-1.5">
                    {variable.configured ? (
                      <Tag className="gap-1">
                        <KeyRound className="ic h-3 w-3" aria-hidden="true" />
                        {t("agent.vars.configured")}
                      </Tag>
                    ) : (
                      // Sensitive values are write-only: restored ciphertext may be unusable, so prompt for a value.
                      <Pill tone="warn" size="sm">{t("agent.vars.needsValue")}</Pill>
                    )}
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={t("agent.vars.remove")}
                      title={t("agent.vars.remove")}
                      onClick={() => onVariablesChange(variables.filter((_, current) => current !== index))}
                    >
                      <Trash2 className="ic" aria-hidden="true" />
                    </Button>
                  </div>
                </div>

                <div className="mt-2 flex flex-wrap items-center gap-2 pl-0">
                  {variable.mode === "keep" ? (
                    <>
                      <span className="text-small text-ink-3">
                        {variable.secret ? t("agent.vars.secretKeep") : t("agent.vars.valueKeep")}
                      </span>
                      <span className="flex-1" />
                      <Button size="sm" onClick={() => updateVariable(index, { mode: "set", value: "" })}>
                        {t("agent.vars.replace")}
                      </Button>
                      <Button size="sm" onClick={() => updateVariable(index, { mode: "clear", value: "" })}>
                        {t("agent.vars.clear")}
                      </Button>
                    </>
                  ) : variable.mode === "clear" ? (
                    <>
                      <span className="text-small text-warn">{t("agent.vars.willClear")}</span>
                      <span className="flex-1" />
                      <Button
                        size="sm"
                        onClick={() => updateVariable(index, { mode: "keep", value: "" })}
                      >
                        <X className="ic" aria-hidden="true" />
                        {t("common.cancel")}
                      </Button>
                    </>
                  ) : (
                    <>
                      <RichTextInput
                        ariaLabel={t("agent.vars.value")}
                        rows={2}
                        plain
                        value={variable.value}
                        onChange={(value) => updateVariable(index, { value })}
                        placeholder={t("agent.vars.valuePlaceholder")}
                        className="w-full min-w-0 flex-1"
                        textareaClassName="text-mini"
                      />
                      {variable.configured ? (
                        <Button size="sm" onClick={() => updateVariable(index, { mode: "keep", value: "" })}>
                          {t("common.cancel")}
                        </Button>
                      ) : null}
                    </>
                  )}
                </div>
                {issue ? (
                  <p className="m-0 mt-1.5 text-small text-err">
                    {t(
                      issue.reason === "invalid_key"
                        ? "agent.vars.invalidKey"
                        : issue.reason === "duplicate_key"
                          ? "agent.vars.duplicateKey"
                          : "agent.vars.valueRequired",
                    )}
                  </p>
                ) : null}
              </div>
            );
          })}
          <p className="m-0 text-small text-ink-3">{t("agent.vars.publicNote")}</p>
        </CardContent>
      </Card>
    </div>
  );
}
