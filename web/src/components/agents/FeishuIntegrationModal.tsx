import { useCallback, useEffect, useRef, useState } from "react";
import { Check, Copy, ExternalLink, MessageSquare, QrCode, RefreshCw, Send, Unlink } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { copyTextToClipboard } from "@/lib/clipboard";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { QrCodeSvg } from "@/components/integrations/QrCodeSvg";
import { memberName } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import {
  beginFeishuQR,
  createAgentIntegration,
  listAgentIntegrationThreads,
  pollFeishuQR,
  testAgentIntegration,
  unbindAgentIntegrationThread,
  updateAgentIntegration,
  type AgentIntegration,
  type FeishuQRBeginResult,
  type IntegrationThreadBinding,
} from "@/lib/integrations";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

type CreateTab = "qr" | "credentials";
type EditTab = "settings" | "threads";

function strCfg(cfg: Record<string, unknown> | undefined, key: string, fallback: string): string {
  const v = cfg?.[key];
  return typeof v === "string" && v.trim() ? v.trim() : fallback;
}

function boolCfg(cfg: Record<string, unknown> | undefined, key: string, fallback: boolean): boolean {
  const v = cfg?.[key];
  return typeof v === "boolean" ? v : fallback;
}

export function FeishuIntegrationModal({
  open,
  agentId,
  agentName,
  editing,
  initialTab,
  members,
  onClose,
  onSaved,
}: {
  open: boolean;
  agentId: string;
  agentName: string;
  editing: AgentIntegration | null;
  initialTab?: EditTab;
  members: Member[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config, user } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const isEdit = editing !== null;
  const [createTab, setCreateTab] = useState<CreateTab>("qr");
  const [editTab, setEditTab] = useState<EditTab>(initialTab ?? "settings");

  // Credentials & behavior fields.
  const [region, setRegion] = useState<"feishu" | "lark">("feishu");
  const [name, setName] = useState("");
  const [connectionMode, setConnectionMode] = useState<"websocket" | "webhook">("websocket");
  const [appId, setAppId] = useState("");
  const [appSecret, setAppSecret] = useState("");
  const [encryptKey, setEncryptKey] = useState("");
  const [verifyToken, setVerifyToken] = useState("");
  const [sessionMode, setSessionMode] = useState<"per_chat" | "bot_home">("per_chat");
  const [groupPolicy, setGroupPolicy] = useState<"mention_only" | "all">("mention_only");
  const [replyFormat, setReplyFormat] = useState<"card" | "text">("card");
  const [replyInThread, setReplyInThread] = useState(true);
  const [identityMode, setIdentityMode] = useState<"delegated_fallback" | "bound_only">("delegated_fallback");
  const [delegatedBy, setDelegatedBy] = useState("");

  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [copiedUrl, setCopiedUrl] = useState(false);

  // QR flow state.
  const [qrState, setQrState] = useState<FeishuQRBeginResult | null>(null);
  const [qrStatus, setQrStatus] = useState<"idle" | "loading" | "pending" | "approved" | "expired" | "denied">("idle");
  const [qrRemaining, setQrRemaining] = useState(0);
  const [qrFailure, setQrFailure] = useState<ApiFailure | null>(null);
  const qrTimerRef = useRef<number | null>(null);
  const qrExpiresAtRef = useRef(0);
  const qrBeginSeqRef = useRef(0);
  const qrBeginAbortRef = useRef<AbortController | null>(null);

  // Keep latest client config, form fields, and callbacks in a ref so parent re-renders
  // never restart the active QR session or cancel an in-flight poll request.
  const qrLiveRef = useRef({
    config,
    ws,
    agentId,
    region,
    name,
    agentName,
    sessionMode,
    groupPolicy,
    replyFormat,
    replyInThread,
    identityMode,
    onSaved,
    onClose,
    toast,
    t,
  });
  qrLiveRef.current = {
    config,
    ws,
    agentId,
    region,
    name,
    agentName,
    sessionMode,
    groupPolicy,
    replyFormat,
    replyInThread,
    identityMode,
    onSaved,
    onClose,
    toast,
    t,
  };

  // Bound threads state (edit mode).
  const [threads, setThreads] = useState<IntegrationThreadBinding[]>([]);
  const [threadsLoading, setThreadsLoading] = useState(false);

  // Sync form state whenever modal opens or target changes.
  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setQrFailure(null);
    setCopiedUrl(false);
    if (editing) {
      setEditTab(initialTab ?? "settings");
      setRegion(strCfg(editing.config, "region", "feishu") === "lark" ? "lark" : "feishu");
      setName(editing.name);
      setConnectionMode(editing.connection_mode === "webhook" ? "webhook" : "websocket");
      setAppId(strCfg(editing.config, "app_id", ""));
      setAppSecret("");
      setEncryptKey("");
      setVerifyToken("");
      setSessionMode(strCfg(editing.config, "session_mode", "per_chat") === "bot_home" ? "bot_home" : "per_chat");
      setGroupPolicy(strCfg(editing.config, "group_policy", "mention_only") === "all" ? "all" : "mention_only");
      setReplyFormat(strCfg(editing.config, "reply_format", "card") === "text" ? "text" : "card");
      setReplyInThread(boolCfg(editing.config, "reply_in_thread", true));
      setIdentityMode(strCfg(editing.config, "identity_mode", "delegated_fallback") === "bound_only" ? "bound_only" : "delegated_fallback");
      setDelegatedBy(editing.delegated_by || user?.id || "");
    } else {
      setCreateTab("qr");
      setRegion("feishu");
      setName(`${agentName} · Feishu`);
      setConnectionMode("websocket");
      setAppId("");
      setAppSecret("");
      setEncryptKey("");
      setVerifyToken("");
      setSessionMode("per_chat");
      setGroupPolicy("mention_only");
      setReplyFormat("card");
      setReplyInThread(true);
      setIdentityMode("delegated_fallback");
      setDelegatedBy(user?.id || "");
    }
  }, [open, editing, initialTab, agentName, user?.id]);

  // Start Feishu QR provisioning session when create modal opens on QR tab.
  const startQR = useCallback(async (targetRegion: "feishu" | "lark") => {
    const { config: liveConfig, ws: liveWs, agentId: liveAgentId } = qrLiveRef.current;
    if (!liveWs || !liveAgentId) return;
    qrBeginAbortRef.current?.abort();
    const controller = new AbortController();
    qrBeginAbortRef.current = controller;
    const seq = ++qrBeginSeqRef.current;

    setQrStatus("loading");
    setQrFailure(null);
    setQrState(null);
    try {
      const res = await beginFeishuQR(liveConfig, liveWs, liveAgentId, targetRegion, controller.signal);
      if (seq !== qrBeginSeqRef.current || controller.signal.aborted) return;
      qrExpiresAtRef.current = Date.now() + res.expires_in * 1000;
      setQrState(res);
      setQrRemaining(res.expires_in);
      setQrStatus("pending");
    } catch (err) {
      if (seq !== qrBeginSeqRef.current || controller.signal.aborted) return;
      setQrStatus("idle");
      setQrFailure(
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
    }
  }, []);

  useEffect(() => {
    if (!open || isEdit || createTab !== "qr") {
      qrBeginSeqRef.current += 1;
      qrBeginAbortRef.current?.abort();
      qrBeginAbortRef.current = null;
      if (!open) {
        setQrState(null);
        setQrStatus("idle");
        setQrRemaining(0);
        setQrFailure(null);
      }
      return;
    }
    void startQR(region);
    return () => {
      qrBeginSeqRef.current += 1;
      qrBeginAbortRef.current?.abort();
      qrBeginAbortRef.current = null;
    };
  }, [open, isEdit, createTab, region, ws, agentId, startQR]);

  // Countdown + polling for active QR session; depends only on QR session lifecycle
  // so unrelated parent re-renders cannot starve polling or discard an approval response.
  useEffect(() => {
    if (!open || isEdit || createTab !== "qr" || qrStatus !== "pending" || !qrState) return;
    let cancelled = false;
    let settled = false;
    const controller = new AbortController();
    const deviceCode = qrState.device_code;
    const sessionRegion = qrState.region === "lark" ? "lark" : "feishu";
    const expiresAt = qrExpiresAtRef.current || Date.now() + qrState.expires_in * 1000;

    const countdown = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((expiresAt - Date.now()) / 1000));
      setQrRemaining(left);
      if (left <= 0 && !settled) {
        settled = true;
        setQrStatus("expired");
      }
    }, 1000);

    const pollIntervalMs = Math.max(2, qrState.interval || 3) * 1000;
    const runPoll = async () => {
      if (cancelled || settled) return;
      const live = qrLiveRef.current;
      try {
        const res = await pollFeishuQR(
          live.config,
          live.ws,
          live.agentId,
          {
            region: sessionRegion,
            device_code: deviceCode,
            name: live.name.trim() || `${live.agentName} · Feishu`,
            session_mode: live.sessionMode,
            group_policy: live.groupPolicy,
            reply_format: live.replyFormat,
            reply_in_thread: live.replyInThread,
            identity_mode: live.identityMode,
          },
          controller.signal,
        );
        if (cancelled || settled) return;
        if (res.status === "approved") {
          settled = true;
          const after = qrLiveRef.current;
          setQrStatus("approved");
          after.toast({ message: after.t("integrations.toast.created") });
          after.onSaved();
          after.onClose();
          return;
        }
        if (res.status === "expired" || res.status === "denied") {
          settled = true;
          setQrStatus(res.status);
          return;
        }
      } catch {
        // Keep polling transiently until user refreshes or code expires.
      }
      if (!cancelled && !settled) {
        qrTimerRef.current = window.setTimeout(() => void runPoll(), pollIntervalMs);
      }
    };
    qrTimerRef.current = window.setTimeout(() => void runPoll(), pollIntervalMs);

    return () => {
      cancelled = true;
      controller.abort();
      window.clearInterval(countdown);
      if (qrTimerRef.current !== null) {
        window.clearTimeout(qrTimerRef.current);
        qrTimerRef.current = null;
      }
    };
  }, [open, isEdit, createTab, qrStatus, qrState]);

  // Load bound threads when switching to Threads tab in edit mode.
  const loadThreads = useCallback(async () => {
    if (!editing || !ws) return;
    setThreadsLoading(true);
    try {
      const res = await listAgentIntegrationThreads(config, ws, agentId, editing.id);
      setThreads(res.items ?? []);
    } catch {
      setThreads([]);
    } finally {
      setThreadsLoading(false);
    }
  }, [config, ws, agentId, editing]);

  useEffect(() => {
    if (open && editing && editTab === "threads") {
      void loadThreads();
    }
  }, [open, editing, editTab, loadThreads]);

  const handleSave = async () => {
    if (!ws || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const cfgPayload: Record<string, unknown> = {
        region,
        app_id: appId.trim(),
        session_mode: sessionMode,
        group_policy: groupPolicy,
        reply_format: replyFormat,
        reply_in_thread: replyInThread,
        identity_mode: identityMode,
      };
      const secrets: Record<string, string> = {};
      if (appSecret.trim()) secrets.app_secret = appSecret.trim();
      if (encryptKey.trim()) secrets.encrypt_key = encryptKey.trim();
      if (verifyToken.trim()) secrets.verification_token = verifyToken.trim();

      if (editing) {
        await updateAgentIntegration(
          config,
          ws,
          agentId,
          editing.id,
          {
            name: name.trim(),
            connection_mode: connectionMode,
            config: cfgPayload,
            ...(Object.keys(secrets).length > 0 ? { secrets, secret_operation: "set" } : {}),
            delegated_by: delegatedBy,
          },
          editing.version,
        );
        toast({ message: t("integrations.toast.saved") });
      } else {
        await createAgentIntegration(config, ws, agentId, {
          provider: "feishu",
          name: name.trim() || `${agentName} · Feishu`,
          connection_mode: connectionMode,
          config: cfgPayload,
          secrets,
          delegated_by: delegatedBy,
        });
        toast({ message: t("integrations.toast.created") });
      }
      onSaved();
      onClose();
    } catch (err) {
      setFailure(
        err instanceof ApiFailure
          ? err
          : new ApiFailure({
              code: "internal_error",
              message_key: "error.internal_error",
              retryable: false,
              schema_version: "v1",
              details: {},
            }),
      );
    } finally {
      setSaving(false);
    }
  };

  const handleTest = async () => {
    if (!editing || !ws || testing) return;
    setTesting(true);
    setFailure(null);
    try {
      const res = await testAgentIntegration(config, ws, agentId, editing.id);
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
      onSaved();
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
      setTesting(false);
    }
  };

  const handleUnbindThread = async (threadId: string) => {
    if (!editing || !ws) return;
    try {
      await unbindAgentIntegrationThread(config, ws, agentId, editing.id, threadId);
      toast({ message: t("integrations.toast.unbound") });
      void loadThreads();
      onSaved();
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.internal_error"), tone: "error" });
    }
  };

  const callbackDisplay = editing?.callback_url || (editing?.callback_path ? `${window.location.origin}${editing.callback_path}` : "");
  const copyCallback = async () => {
    if (!callbackDisplay) return;
    const ok = await copyTextToClipboard(callbackDisplay);
    if (!ok) {
      toast({ message: t("common.copyFailed"), tone: "error" });
      return;
    }
    setCopiedUrl(true);
    toast({ message: t("integrations.action.copied") });
    window.setTimeout(() => setCopiedUrl(false), 1800);
  };

  const hasAppSecret = Boolean(editing?.secret_fields?.includes("app_secret"));
  const hasEncryptKey = Boolean(editing?.secret_fields?.includes("encrypt_key"));
  const hasVerifyToken = Boolean(editing?.secret_fields?.includes("verification_token"));
  const canSubmit = Boolean(appId.trim()) && (isEdit ? true : Boolean(appSecret.trim()));

  const showFormFooter = isEdit ? editTab === "settings" : createTab === "credentials";

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={agentName}
      title={isEdit ? editing.name : t("integrations.feishu.setupTitle")}
      description={editing?.external_name || undefined}
      size="wide"
      footer={
        showFormFooter ? (
          <>
            {editing ? (
              <Button variant="ghost" disabled={testing || saving} onClick={() => void handleTest()} className="mr-auto">
                {testing ? <MosaicSpinner size={12} /> : <Send className="ic h-3.5 w-3.5" aria-hidden="true" />}
                {t("integrations.action.test")}
              </Button>
            ) : null}
            <Button onClick={onClose}>{t("common.cancel")}</Button>
            <Button variant="primary" disabled={!canSubmit || saving} onClick={() => void handleSave()}>
              {saving ? <MosaicSpinner size={12} /> : null}
              {isEdit ? t("common.save") : t("integrations.add")}
            </Button>
          </>
        ) : undefined
      }
    >
      <div className="flex items-center justify-between gap-2">
        {isEdit ? (
          <Segmented
            size="sm"
            value={editTab}
            label={t("integrations.feishu.editTitle")}
            options={[
              { value: "settings", label: t("integrations.feishu.tab.settings") },
              { value: "threads", label: `${t("integrations.feishu.tab.threads")} (${editing.thread_count})` },
            ]}
            onValueChange={(v) => setEditTab(v as EditTab)}
          />
        ) : (
          <Segmented
            size="sm"
            value={createTab}
            label={t("integrations.feishu.setupTitle")}
            options={[
              { value: "qr", label: t("integrations.feishu.tab.qr") },
              { value: "credentials", label: t("integrations.feishu.tab.credentials") },
            ]}
            onValueChange={(v) => setCreateTab(v as CreateTab)}
          />
        )}

        {(!isEdit || editTab === "settings") ? (
          <Segmented
            size="sm"
            value={region}
            label={t("integrations.feishu.region")}
            options={[
              { value: "feishu", label: t("integrations.feishu.region.feishu") },
              { value: "lark", label: t("integrations.feishu.region.lark") },
            ]}
            onValueChange={(v) => setRegion(v as "feishu" | "lark")}
          />
        ) : null}
      </div>

      {failure ? <ErrorNotice failure={failure} /> : null}

      {!isEdit && createTab === "qr" ? (
        <div className="flex flex-col items-center gap-4 rounded-xl border border-line bg-surface-2/50 px-6 py-6">
          <div className="flex items-center gap-2.5">
            <ProviderMark provider="feishu" size="md" />
            <span className="text-base font-medium text-ink">{t("integrations.feishu.qr.waiting")}</span>
          </div>

          {qrFailure ? (
            <div className="flex w-full max-w-md flex-col items-center gap-3">
              <ErrorNotice failure={qrFailure} onRetry={() => void startQR(region)} />
            </div>
          ) : qrStatus === "loading" ? (
            <div className="grid size-[208px] place-items-center rounded-xl border border-line bg-surface">
              <MosaicSpinner size={24} />
            </div>
          ) : qrState ? (
            <div className="relative rounded-xl border border-line bg-white p-2.5 shadow-sm">
              <QrCodeSvg value={qrState.verification_uri_complete} size={188} label={t("integrations.feishu.tab.qr")} />
              {(qrStatus === "expired" || qrStatus === "denied") ? (
                <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 rounded-xl bg-surface/90 backdrop-blur-[2px]">
                  <span className="text-small font-medium text-ink">
                    {t(qrStatus === "expired" ? "integrations.feishu.qr.expired" : "integrations.feishu.qr.denied")}
                  </span>
                  <Button size="sm" variant="primary" onClick={() => void startQR(region)}>
                    <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t("integrations.feishu.qr.refresh")}
                  </Button>
                </div>
              ) : null}
            </div>
          ) : (
            <div className="grid size-[208px] place-items-center rounded-xl border border-dashed border-line-2 bg-surface">
              <QrCode className="size-8 text-ink-4" aria-hidden="true" />
            </div>
          )}

          <div className="flex flex-wrap items-center justify-center gap-3 text-small text-ink-3">
            {qrStatus === "pending" && qrRemaining > 0 ? (
              <span className="inline-flex items-center gap-1.5 font-mono text-tiny">
                <StatusDot tone="ok" />
                {t("integrations.feishu.qr.expires", { seconds: qrRemaining })}
              </span>
            ) : qrStatus === "approved" ? (
              <Pill tone="ok" size="sm">{t("integrations.feishu.qr.approved")}</Pill>
            ) : null}

            {qrState?.verification_uri_complete && qrStatus === "pending" ? (
              <a
                href={qrState.verification_uri_complete}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 text-small font-medium text-brand hover:underline"
              >
                {t("integrations.feishu.qr.openLink")}
                <ExternalLink className="size-3.5" aria-hidden="true" />
              </a>
            ) : null}
          </div>
        </div>
      ) : null}

      {(isEdit && editTab === "settings") || (!isEdit && createTab === "credentials") ? (
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.name")}</span>
              <Input
                value={name}
                placeholder={t("integrations.feishu.namePlaceholder")}
                onChange={(e) => setName(e.target.value)}
              />
            </label>

            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.connectionMode")}</span>
              <Segmented
                value={connectionMode}
                label={t("integrations.feishu.connectionMode")}
                options={[
                  { value: "websocket", label: t("integrations.mode.websocket") },
                  { value: "webhook", label: t("integrations.mode.webhook") },
                ]}
                onValueChange={(v) => setConnectionMode(v as "websocket" | "webhook")}
              />
            </div>

            <label className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.appId")}</span>
              <Input
                value={appId}
                placeholder="cli_a1b2c3..."
                autoComplete="off"
                onChange={(e) => setAppId(e.target.value)}
              />
            </label>

            <label className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.appSecret")}</span>
              <Input
                type="password"
                value={appSecret}
                placeholder={hasAppSecret ? t("integrations.feishu.secretKeepPlaceholder") : "••••••••"}
                autoComplete="new-password"
                onChange={(e) => setAppSecret(e.target.value)}
              />
            </label>
          </div>

          {connectionMode === "webhook" ? (
            <div className="flex flex-col gap-3 rounded-lg border border-line bg-surface-2/50 p-3">
              {callbackDisplay ? (
                <div className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">{t("integrations.feishu.callbackUrl")}</span>
                  <div className="flex items-center gap-2">
                    <Input value={callbackDisplay} readOnly className="min-w-0 flex-1 truncate pr-3 font-mono text-tiny" />
                    <Button size="sm" variant="ghost" onClick={copyCallback} className="flex-none">
                      {copiedUrl ? <Check className="ic h-3.5 w-3.5 text-ok" /> : <Copy className="ic h-3.5 w-3.5" />}
                      {t(copiedUrl ? "integrations.action.copied" : "integrations.action.copy")}
                    </Button>
                  </div>
                </div>
              ) : null}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">
                    {t("integrations.feishu.verificationToken")}
                    <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span>
                  </span>
                  <Input
                    type="password"
                    value={verifyToken}
                    placeholder={hasVerifyToken ? t("integrations.feishu.secretKeepPlaceholder") : ""}
                    autoComplete="new-password"
                    onChange={(e) => setVerifyToken(e.target.value)}
                  />
                </label>

                <label className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">
                    {t("integrations.feishu.encryptKey")}
                    <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span>
                  </span>
                  <Input
                    type="password"
                    value={encryptKey}
                    placeholder={hasEncryptKey ? t("integrations.feishu.secretKeepPlaceholder") : ""}
                    autoComplete="new-password"
                    onChange={(e) => setEncryptKey(e.target.value)}
                  />
                </label>
              </div>
            </div>
          ) : null}

          <div className="grid grid-cols-1 gap-3 border-t border-line-soft pt-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.sessionMode")}</span>
              <Select value={sessionMode} onValueChange={(v) => setSessionMode(v as "per_chat" | "bot_home")}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="per_chat">{t("integrations.feishu.sessionMode.per_chat")}</SelectItem>
                    <SelectItem value="bot_home">{t("integrations.feishu.sessionMode.bot_home")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.groupPolicy")}</span>
              <Select value={groupPolicy} onValueChange={(v) => setGroupPolicy(v as "mention_only" | "all")}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="mention_only">{t("integrations.feishu.groupPolicy.mention_only")}</SelectItem>
                    <SelectItem value="all">{t("integrations.feishu.groupPolicy.all")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.replyFormat")}</span>
              <Select value={replyFormat} onValueChange={(v) => setReplyFormat(v as "card" | "text")}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="card">{t("integrations.feishu.replyFormat.card")}</SelectItem>
                    <SelectItem value="text">{t("integrations.feishu.replyFormat.text")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.identityMode")}</span>
              <Select value={identityMode} onValueChange={(v) => setIdentityMode(v as "delegated_fallback" | "bound_only")}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="delegated_fallback">{t("integrations.feishu.identityMode.delegated_fallback")}</SelectItem>
                    <SelectItem value="bound_only">{t("integrations.feishu.identityMode.bound_only")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            {identityMode === "delegated_fallback" && members.length > 0 ? (
              <div className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink-2">{t("integrations.feishu.delegatedBy")}</span>
                <Select value={delegatedBy} onValueChange={setDelegatedBy}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {members.map((m) => (
                        <SelectItem key={m.user_id} value={m.user_id}>
                          {memberName(m)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
            ) : null}

            <div className="flex h-9 items-center justify-between self-end rounded-lg border border-line bg-surface px-3">
              <span className="text-small font-medium text-ink-2">{t("integrations.feishu.replyInThread")}</span>
              <Switch
                checked={replyInThread}
                onCheckedChange={setReplyInThread}
                aria-label={t("integrations.feishu.replyInThread")}
              />
            </div>
          </div>
        </div>
      ) : null}

      {isEdit && editTab === "threads" ? (
        threadsLoading ? (
          <div className="flex items-center justify-center py-10">
            <MosaicSpinner size={20} />
          </div>
        ) : threads.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 py-10 text-small text-ink-4">
            <MessageSquare className="size-5" aria-hidden="true" />
            <span>{t("integrations.feishu.threads.empty")}</span>
          </div>
        ) : (
          <div className="flex flex-col divide-y divide-line-soft rounded-lg border border-line">
            {threads.map((th) => (
              <div key={th.id} className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                <div className="flex min-w-0 items-center gap-2">
                  <Tag>{t(th.chat_type === "group" ? "integrations.feishu.threads.group" : "integrations.feishu.threads.p2p")}</Tag>
                  <span className="truncate font-medium text-ink">
                    {th.topic_title || th.chat_name || th.external_chat_id}
                  </span>
                  <span className="hidden font-mono text-micro text-ink-4 sm:inline">
                    {format.relative(th.last_activity_at)}
                  </span>
                </div>
                <div className="flex flex-none items-center gap-1.5">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      onClose();
                      navigate(`topics/${th.topic_id}`);
                    }}
                  >
                    <ExternalLink className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t("integrations.feishu.threads.openTopic")}
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    aria-label={t("integrations.action.unbind")}
                    title={t("integrations.action.unbind")}
                    onClick={() => void handleUnbindThread(th.id)}
                  >
                    <Unlink className="ic h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )
      ) : null}
    </Modal>
  );
}
