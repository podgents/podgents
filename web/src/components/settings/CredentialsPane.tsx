import { useCallback, useEffect, useMemo, useState } from "react";
import { KeyRound, Plus, ShieldCheck } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { copyTextToClipboard } from "@/lib/clipboard";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { useMinimumVisible } from "@/hooks/useMinimumVisible";
import {
  AUTOMATION_SCOPES,
  createAutomationToken,
  listAutomationTokens,
  revokeAutomationToken,
  type AutomationScope,
  type AutomationToken,
  type CreatedAutomationToken,
} from "@/lib/automation";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

const EXPIRY_OPTIONS = ["24h", "168h", "720h"] as const;
type ExpiryOption = (typeof EXPIRY_OPTIONS)[number];

function useTokens(config: ClientConfig) {
  const [items, setItems] = useState<AutomationToken[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!config.token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    listAutomationTokens(config, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setItems(result.items ?? []);
        setFailure(null);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [config.token, config.baseUrl, tick]);

  // Minimum skeleton display time so fast requests do not flash.
  const loadingVisible = useMinimumVisible(loading);
  return { items, loading: loadingVisible, failure, reload: () => setTick((value) => value + 1) };
}

/**
 * Automation credentials.
 *
 * Lists only metadata (label, scopes, expiry, last use); the plaintext token appears only once in the create response.
 * Revocation uses the server `DELETE`; the UI trusts the returned state rather than faking revocation locally.
 */
export function CredentialsPane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const { items, loading, failure, reload } = useTokens(session.config);
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<CreatedAutomationToken | null>(null);
  const [revoking, setRevoking] = useState<AutomationToken | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  const workspaceName = useCallback(
    (id: string) => session.workspaces.find((entry) => entry.id === id)?.name ?? id.slice(0, 8),
    [session.workspaces],
  );

  const revoke = async () => {
    if (!revoking) return;
    setBusy(true);
    setActionFailure(null);
    try {
      await revokeAutomationToken(session.config, revoking.id);
      toast({ message: t("settings.credentials.revokedToast") });
      setRevoking(null);
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>{t("settings.credentials.title")}</CardTitle>
          <span className="text-mini text-ink-3">{t("settings.credentials.workspaceOnly")}</span>
          <div className="ml-auto">
            <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
              <Plus className="ic" aria-hidden="true" />
              {t("settings.credentials.create")}
            </Button>
          </div>
        </CardHeader>

        {actionFailure ? (
          <div className="px-4 pt-3">
            <ErrorNotice failure={actionFailure} onRetry={reload} />
          </div>
        ) : null}

        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={reload} />
          </div>
        ) : loading && items.length === 0 ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : items.length === 0 ? (
          <StatePanel
            kind="empty"
            title={t("settings.credentials.empty")}
            body={t("settings.credentials.emptyHint")}
            prop="plug"
            size="sm"
            className="py-6"
            action={
              <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
                <Plus className="ic" aria-hidden="true" />
                {t("settings.credentials.create")}
              </Button>
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("settings.credentials.label")}</TableHead>
                <TableHead>{t("settings.credentials.scopes")}</TableHead>
                <TableHead>{t("settings.credentials.expiry")}</TableHead>
                <TableHead className="w-24 text-right">
                  <span className="sr-only">{t("common.more")}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((token) => {
                const revoked = Boolean(token.revoked_at);
                const expired = !revoked && new Date(token.expires_at).getTime() <= Date.now();
                return (
                  <TableRow key={token.id}>
                    <TableCell>
                      <div className="flex items-center gap-2.5">
                        <span className="grid h-7 w-7 flex-none place-items-center rounded-[9px] bg-sage-100 text-brand-500">
                          <KeyRound className="ic h-3.5 w-3.5" aria-hidden="true" />
                        </span>
                        <div className="min-w-0">
                          <b className="block truncate text-body font-semibold text-ink">{token.label}</b>
                          <span className="font-mono text-micro text-ink-4">{token.token_hint}</span>
                          <span className="ml-2 text-micro text-ink-4">{workspaceName(token.workspace_id)}</span>
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1">
                        {token.scopes.map((scope) => (
                          <Pill key={scope} tone="outline" size="sm">
                            {t(`settings.credentials.scope.${scope}`)}
                          </Pill>
                        ))}
                      </div>
                    </TableCell>
                    <TableCell className="text-small text-ink-2">
                      <div className="flex flex-col gap-0.5">
                        <span>{t("settings.credentials.expiresAt", { time: format.dateTime(token.expires_at) })}</span>
                        <span className="text-micro text-ink-4">
                          {token.last_used_at
                            ? t("settings.credentials.lastUsed", { time: format.relative(token.last_used_at) })
                            : t("settings.credentials.neverUsed")}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell className="text-right">
                      {revoked ? (
                        <Pill tone="neutral" size="sm">{t("settings.credentials.revoked")}</Pill>
                      ) : expired ? (
                        <Pill tone="neutral" size="sm">{t("settings.credentials.expired")}</Pill>
                      ) : (
                        <Button size="sm" variant="ghost" className="text-err" onClick={() => setRevoking(token)}>
                          {t("settings.credentials.revoke")}
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Card>

      <CreateCredentialDialog
        open={creating}
        onClose={() => setCreating(false)}
        onCreated={(token) => {
          setCreating(false);
          setCreated(token);
          reload();
        }}
      />

      <Modal
        open={Boolean(created)}
        onClose={() => setCreated(null)}
        parent={t("nav.settings")}
        title={t("settings.credentials.createdTitle")}
        footer={
          <Button variant="primary" onClick={() => setCreated(null)}>
            {t("settings.credentials.done")}
          </Button>
        }
      >
        {created ? <CreatedTokenBody token={created.token} /> : null}
      </Modal>

      <ConfirmDialog
        open={Boolean(revoking)}
        onClose={() => setRevoking(null)}
        title={t("settings.credentials.revokeTitle")}
        body={t("settings.credentials.revokeBody")}
        confirmLabel={t("settings.credentials.revoke")}
        danger
        busy={busy}
        failure={actionFailure}
        onConfirm={() => void revoke()}
      />
    </>
  );
}

function CreatedTokenBody({ token }: { token: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [revealed, setRevealed] = useState(true);

  const copy = async () => {
    const ok = await copyTextToClipboard(token);
    toast(ok ? { message: t("settings.credentials.copied") } : { message: t("settings.credentials.copyFailed"), tone: "error" });
  };

  return (
    <div className="flex flex-col gap-3">
      <p className="m-0 text-small text-ink-2">{t("settings.credentials.createdBody")}</p>
      <div className="flex flex-wrap items-center gap-2">
        <code
          className={cn(
            "min-w-0 flex-1 basis-full overflow-x-auto whitespace-nowrap rounded-[10px] border border-line bg-surface-2 px-3 py-2 font-mono text-tiny sm:basis-auto",
            !revealed && "select-none blur-[3px]",
          )}
          aria-label={t("settings.credentials.copy")}
        >
          {token}
        </code>
        <Button size="sm" onClick={() => setRevealed((value) => !value)}>
          {revealed ? "•••" : "👁"}
        </Button>
        <Button size="sm" variant="primary" onClick={() => void copy()}>
          {t("settings.credentials.copy")}
        </Button>
      </div>
    </div>
  );
}

function CreateCredentialDialog({
  open,
  onClose,
  onCreated,
}: {
  open: boolean;
  onClose: () => void;
  onCreated: (token: CreatedAutomationToken) => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const [label, setLabel] = useState("");
  const [scopes, setScopes] = useState<AutomationScope[]>(["read"]);
  const [expiry, setExpiry] = useState<ExpiryOption>("720h");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [fieldError, setFieldError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      setLabel("");
      setScopes(["read"]);
      setExpiry("720h");
      setFailure(null);
      setFieldError(null);
      setBusy(false);
    }
  }, [open]);

  // The server expands scopes by closure (write ⊃ read, secrets/destructive ⊃ write); the UI mirrors that rule.
  const effective = useMemo(() => {
    const set = new Set<AutomationScope>();
    for (const scope of scopes) {
      set.add(scope);
      if (scope === "write" || scope === "secrets" || scope === "destructive") set.add("read");
      if (scope === "secrets" || scope === "destructive") set.add("write");
    }
    return set;
  }, [scopes]);

  const toggle = (scope: AutomationScope) => {
    setScopes((current) => {
      const next = new Set(current);
      if (next.has(scope)) {
        next.delete(scope);
        if (scope === "read") {
          // Unchecking read also narrows larger scopes that depend on it, avoiding a write-without-read combination.
          next.clear();
        }
      } else {
        next.add(scope);
      }
      return AUTOMATION_SCOPES.filter((entry) => next.has(entry));
    });
  };

  const submit = async () => {
    if (!label.trim()) {
      setFieldError(t("settings.credentials.labelRequired"));
      return;
    }
    if (!session.config.workspaceId) return;
    setBusy(true);
    setFailure(null);
    setFieldError(null);
    try {
      const created = await createAutomationToken(session.config, {
        label: label.trim(),
        workspace_id: session.config.workspaceId,
        scopes,
        expires_in: expiry,
      });
      onCreated(created);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.settings")}
      title={t("settings.credentials.create")}
      description={t("settings.credentials.hint")}
      footer={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busy || scopes.length === 0}>
            {busy ? t("common.saving") : t("settings.credentials.create")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <FormField label={t("settings.credentials.label")} htmlFor="credential-label">
          <Input
            id="credential-label"
            value={label}
            maxLength={80}
            placeholder={t("settings.credentials.labelPlaceholder")}
            onChange={(event) => {
              setLabel(event.target.value);
              setFieldError(null);
            }}
            aria-invalid={Boolean(fieldError)}
          />
        </FormField>
        {fieldError ? <p className="m-0 -mt-2 text-tiny text-err">{fieldError}</p> : null}

        <div className="flex flex-col gap-2">
          <div className="flex items-baseline gap-2">
            <span className="text-body font-medium text-ink">{t("settings.credentials.scopes")}</span>
            <span className="text-tiny text-ink-3">{t("settings.credentials.scopeHint")}</span>
          </div>
          <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
            {AUTOMATION_SCOPES.map((scope) => {
              const checked = effective.has(scope);
              const explicit = scopes.includes(scope);
              return (
                <label
                  key={scope}
                  className={cn(
                    "flex cursor-pointer items-center gap-2 rounded-[10px] border px-2.5 py-2 text-small",
                    explicit ? "border-brand-400 bg-sage-50 text-ink" : "border-line bg-surface text-ink-2",
                  )}
                >
                  <Checkbox checked={checked} onCheckedChange={() => toggle(scope)} aria-label={t(`settings.credentials.scope.${scope}`)} />
                  <span>{t(`settings.credentials.scope.${scope}`)}</span>
                  {!explicit && checked ? <span className="ml-auto text-micro text-ink-4">⊂</span> : null}
                </label>
              );
            })}
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-body font-medium text-ink">{t("settings.credentials.expiry")}</span>
          <div className="w-full sm:ml-auto sm:w-[160px]">
            <Select value={expiry} onValueChange={(value) => setExpiry(value as ExpiryOption)}>
              <SelectTrigger aria-label={t("settings.credentials.expiry")}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {EXPIRY_OPTIONS.map((option) => (
                    <SelectItem key={option} value={option}>
                      {t(`settings.credentials.expiry.${option}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="flex items-start gap-2 rounded-[10px] border border-line-soft bg-surface-2 px-3 py-2 text-tiny text-ink-3">
          <ShieldCheck className="ic mt-0.5 h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
          <span>{t("settings.credentials.workspaceOnly")}</span>
        </div>

        {failure ? <ErrorNotice failure={failure} /> : null}
      </div>
    </Modal>
  );
}

