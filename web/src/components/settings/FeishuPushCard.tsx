import { useCallback, useEffect, useState } from "react";
import { Pencil, Send, Unlink } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, type PillTone } from "@/components/ui/pill";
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
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteMyExternalIdentity,
  getMyPushChannel,
  saveMyPushChannel,
  testMyPushChannel,
  type UserPushChannel,
} from "@/lib/integrations";
import { useSession } from "@/lib/session";

const PUSH_CATEGORIES = ["collaboration", "runs", "alert", "security", "system"] as const;

function stringField(cfg: Record<string, unknown> | undefined, key: string, fallback = ""): string {
  const v = cfg?.[key];
  return typeof v === "string" && v.trim() ? v.trim() : fallback;
}

function stringListField(cfg: Record<string, unknown> | undefined, key: string): string[] {
  const v = cfg?.[key];
  if (!Array.isArray(v)) return [];
  return v.filter((item): item is string => typeof item === "string" && item.trim().length > 0);
}

/**
 * Personal Feishu notification push card inside Settings -> Notifications.
 * Mirrors the layout of the System Notifications card right above it: status pill, quick Test, Configure, and toggle.
 */
export function FeishuPushCard() {
  const { t } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [channel, setChannel] = useState<UserPushChannel | null>(null);
  const [loading, setLoading] = useState(true);
  const [modalOpen, setModalOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [toggling, setToggling] = useState(false);
  const [unbinding, setUnbinding] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  // Modal form state.
  const [mode, setMode] = useState<"webhook" | "dm">("webhook");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [signSecret, setSignSecret] = useState("");
  const [integrationId, setIntegrationId] = useState("__auto__");
  const [minSeverity, setMinSeverity] = useState<"info" | "warning" | "critical">("info");
  const [categories, setCategories] = useState<string[]>([]);

  const load = useCallback(async (silent = false) => {
    if (!ws || !config.token) return;
    if (!silent) setLoading(true);
    try {
      const data = await getMyPushChannel(config, ws, "feishu");
      setChannel(data);
    } catch {
      // Optional channel read failure does not block in-app notification preferences.
    } finally {
      setLoading(false);
    }
  }, [config, ws]);

  useEffect(() => {
    void load();
  }, [load]);

  const openConfig = () => {
    setFailure(null);
    const currentMode = channel?.mode === "dm" ? "dm" : "webhook";
    setMode(currentMode);
    setWebhookUrl("");
    setSignSecret("");
    setIntegrationId(stringField(channel?.config, "integration_id", "") || "__auto__");
    const sev = stringField(channel?.config, "min_severity", "info");
    setMinSeverity(sev === "warning" ? "warning" : sev === "critical" || sev === "error" ? "critical" : "info");
    setCategories(stringListField(channel?.config, "categories"));
    setModalOpen(true);
  };

  const configured = Boolean(
    channel?.id &&
      (channel.mode === "dm"
        ? Boolean(channel.bound_identity)
        : Boolean(channel.secret_fields ? channel.secret_fields.includes("webhook_url") : channel.secret_configured)),
  );
  const enabled = Boolean(channel?.enabled && configured);

  const showStatusPill = !enabled;
  const statusMeta: { tone: PillTone; label: string } = configured
    ? { tone: "neutral", label: t("integrations.push.status.off") }
    : { tone: "neutral", label: t("integrations.push.status.unset") };

  const handleToggle = async (next: boolean) => {
    if (toggling || !ws) return;
    if (next && !configured) {
      openConfig();
      return;
    }
    setToggling(true);
    try {
      const saved = await saveMyPushChannel(config, ws, "feishu", {
        name: channel?.name || t("integrations.push.title"),
        enabled: next,
        mode: channel?.mode ?? "webhook",
        config: channel?.config ?? {},
        secret_operation: "keep",
      });
      setChannel(saved);
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setToggling(false);
    }
  };

  const handleTest = async () => {
    if (testing || !ws) return;
    setTesting(true);
    try {
      await testMyPushChannel(config, ws, "feishu");
      toast({ message: t("integrations.push.testSent") });
      await load(true);
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.unavailable"), tone: "error" });
    } finally {
      setTesting(false);
    }
  };

  const handleSave = async () => {
    if (saving || !ws) return;
    setSaving(true);
    setFailure(null);
    try {
      const secrets: Record<string, string> = {};
      if (webhookUrl.trim()) secrets.webhook_url = webhookUrl.trim();
      if (signSecret.trim()) secrets.sign_secret = signSecret.trim();

      const saved = await saveMyPushChannel(config, ws, "feishu", {
        name: channel?.name || t("integrations.push.title"),
        enabled: true,
        mode,
        config: {
          min_severity: minSeverity,
          categories,
          integration_id: integrationId === "__auto__" ? "" : integrationId,
        },
        ...(Object.keys(secrets).length > 0 ? { secrets, secret_operation: "set" } : { secret_operation: "keep" }),
      });
      setChannel(saved);
      setModalOpen(false);
      toast({ message: t("integrations.push.saved") });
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

  const handleUnbind = async () => {
    if (!channel?.bound_identity || unbinding || !ws) return;
    setUnbinding(true);
    try {
      await deleteMyExternalIdentity(config, ws, channel.bound_identity.id);
      toast({ message: t("integrations.push.unbound") });
      await load(true);
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setUnbinding(false);
    }
  };

  const toggleCategory = (cat: string) => {
    setCategories((prev) => {
      const current = prev.length === 0 ? [...PUSH_CATEGORIES] : prev;
      if (current.includes(cat)) {
        const next = current.filter((item) => item !== cat);
        return next.length === 0 ? current : next;
      }
      const next = [...current, cat];
      return next.length === PUSH_CATEGORIES.length ? [] : next;
    });
  };

  const hasWebhookSecret = Boolean(channel?.secret_fields?.includes("webhook_url"));
  const hasSignSecret = Boolean(channel?.secret_fields?.includes("sign_secret"));
  const canSave =
    mode === "webhook"
      ? Boolean(webhookUrl.trim() || hasWebhookSecret)
      : Boolean(channel?.bound_identity && (channel?.available_integrations?.length ?? 0) > 0);

  if (loading && !channel) return null;

  return (
    <>
      <div className="overflow-hidden rounded-[10px] border border-line bg-surface">
        <div className="flex flex-wrap items-center gap-3 px-4 py-3">
          <ProviderMark provider="feishu" size="md" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <b className="text-base font-semibold text-ink">{t("integrations.push.title")}</b>
              {showStatusPill ? (
                <Pill tone={statusMeta.tone} size="sm">
                  {statusMeta.label}
                </Pill>
              ) : null}
              {configured ? (
                <span className="text-micro text-ink-4">
                  {t(channel?.mode === "dm" ? "integrations.push.mode.dm" : "integrations.push.mode.webhook")}
                </span>
              ) : null}
            </div>
            {channel?.last_error ? (
              <small className="mt-0.5 block truncate text-tiny text-err">{channel.last_error}</small>
            ) : null}
          </div>

          <div className="flex flex-none items-center gap-2">
            {configured ? (
              <Button size="sm" variant="ghost" disabled={testing} onClick={() => void handleTest()}>
                {testing ? <MosaicSpinner size={12} /> : <Send className="ic h-3.5 w-3.5" aria-hidden="true" />}
                {t("integrations.push.test")}
              </Button>
            ) : null}
            <Button size="sm" variant="ghost" onClick={openConfig}>
              <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("integrations.push.configure")}
            </Button>
            <Switch
              checked={enabled}
              disabled={toggling}
              aria-label={t("integrations.push.title")}
              onCheckedChange={(v) => void handleToggle(v)}
            />
          </div>
        </div>
      </div>

      {channel?.bound_identity ? (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-[10px] border border-line bg-surface px-4 py-3">
          <div className="flex min-w-0 items-center gap-3">
            <ProviderMark provider="feishu" size="md" />
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <b className="text-base font-semibold text-ink">{t("integrations.push.accountTitle")}</b>
              <StatusDot tone="ok" />
              <span className="truncate text-small text-ink-2">
                {channel.bound_identity.display_name || channel.bound_identity.external_user_id}
              </span>
            </div>
          </div>
          <Button size="sm" variant="ghost" disabled={unbinding} onClick={() => void handleUnbind()}>
            <Unlink className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("integrations.push.unbind")}
          </Button>
        </div>
      ) : null}

      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        parent={t("settings.notifications.title")}
        title={t("integrations.push.title")}
        footer={
          <>
            <Button onClick={() => setModalOpen(false)}>{t("common.cancel")}</Button>
            <Button variant="primary" disabled={!canSave || saving} onClick={() => void handleSave()}>
              {saving ? <MosaicSpinner size={12} /> : null}
              {t("common.save")}
            </Button>
          </>
        }
      >
        {failure ? <ErrorNotice failure={failure} /> : null}

        <div className="flex flex-col gap-3.5">
          <div className="flex flex-col gap-1.5">
            <span className="text-small font-medium text-ink-2">{t("integrations.push.mode")}</span>
            <Segmented
              value={mode}
              label={t("integrations.push.mode")}
              options={[
                { value: "webhook", label: t("integrations.push.mode.webhook") },
                { value: "dm", label: t("integrations.push.mode.dm") },
              ]}
              onValueChange={(v) => setMode(v as "webhook" | "dm")}
            />
          </div>

          {mode === "webhook" ? (
            <div className="flex flex-col gap-3">
              <label className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink-2">{t("integrations.push.webhookUrl")}</span>
                <Input
                  type="password"
                  value={webhookUrl}
                  placeholder={hasWebhookSecret ? t("integrations.feishu.secretKeepPlaceholder") : t("integrations.push.webhookPlaceholder")}
                  autoComplete="new-password"
                  onChange={(e) => setWebhookUrl(e.target.value)}
                />
              </label>

              <label className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink-2">
                  {t("integrations.push.signSecret")}
                  <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span>
                </span>
                <Input
                  type="password"
                  value={signSecret}
                  placeholder={hasSignSecret ? t("integrations.feishu.secretKeepPlaceholder") : ""}
                  autoComplete="new-password"
                  onChange={(e) => setSignSecret(e.target.value)}
                />
              </label>
            </div>
          ) : (
            <div className="flex flex-col gap-3">
              <div className="flex items-center justify-between gap-2 rounded-lg border border-line bg-surface-2/50 px-3 py-2.5 text-small">
                <span className="text-ink-3">{t("integrations.push.boundLabel")}</span>
                {channel?.bound_identity ? (
                  <span className="inline-flex items-center gap-1.5 font-medium text-ink">
                    <StatusDot tone="ok" />
                    {channel.bound_identity.display_name || channel.bound_identity.external_user_id}
                  </span>
                ) : (
                  <span className="text-warn">{t("integrations.push.notBound")}</span>
                )}
              </div>

              <div className="flex flex-col gap-1.5">
                <span className="text-small font-medium text-ink-2">{t("integrations.push.botSelect")}</span>
                {(channel?.available_integrations?.length ?? 0) === 0 ? (
                  <div className="rounded-lg border border-dashed border-line px-3 py-2.5 text-small text-ink-4">
                    {t("integrations.push.noBots")}
                  </div>
                ) : (
                  <Select value={integrationId} onValueChange={setIntegrationId}>
                    <SelectTrigger><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="__auto__">{t("integrations.push.botAuto")}</SelectItem>
                        {(channel?.available_integrations ?? []).map((opt) => (
                          <SelectItem key={opt.id} value={opt.id}>
                            {opt.external_name || opt.name} · {opt.agent_name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                )}
              </div>
            </div>
          )}

          <div className="flex flex-col gap-3 border-t border-line-soft pt-3">
            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.push.minSeverity")}</span>
              <Segmented
                size="sm"
                value={minSeverity}
                label={t("integrations.push.minSeverity")}
                options={[
                  { value: "info", label: t("integrations.push.severity.info") },
                  { value: "warning", label: t("integrations.push.severity.warning") },
                  { value: "critical", label: t("integrations.push.severity.critical") },
                ]}
                onValueChange={(v) => setMinSeverity(v as "info" | "warning" | "critical")}
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("integrations.push.categories")}</span>
              <div className="flex flex-wrap gap-1.5">
                {PUSH_CATEGORIES.map((cat) => {
                  const active = categories.length === 0 || categories.includes(cat);
                  return (
                    <button
                      key={cat}
                      type="button"
                      aria-pressed={active}
                      onClick={() => toggleCategory(cat)}
                      className={cn(
                        "rounded-[8px] border px-2.5 py-1 text-small font-medium transition-colors",
                        active
                          ? "border-brand-500/40 bg-sage-100 text-brand-500"
                          : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                      )}
                    >
                      {t(`integrations.push.cat.${cat}`)}
                    </button>
                  );
                })}
              </div>
            </div>
          </div>
        </div>
      </Modal>
    </>
  );
}
