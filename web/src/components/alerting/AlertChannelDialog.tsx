import { useEffect, useMemo, useState } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import {
  createAlertChannel,
  updateAlertChannel,
  type AlertChannel,
  type AlertChannelDescriptor,
} from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

function strCfg(cfg: Record<string, unknown> | undefined, key: string, fallback = ""): string {
  const v = cfg?.[key];
  return typeof v === "string" && v.trim() ? v.trim() : fallback;
}

/**
 * Modal for creating or editing workspace external alert notification channels.
 * Supports Feishu (Webhook and App Bot modes) plus descriptor-driven providers such as WeCom, Webhook, and Email.
 */
export function AlertChannelDialog({
  open,
  editing,
  channelDescriptor,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AlertChannel | null;
  channelDescriptor?: AlertChannelDescriptor | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const isEdit = editing !== null;
  const channelType = editing?.channel_type ?? channelDescriptor?.type ?? "feishu";
  const isFeishu = channelType === "feishu";
  const fields = useMemo(() => channelDescriptor?.fields ?? [], [channelDescriptor]);

  const [name, setName] = useState("");
  const [mode, setMode] = useState<"webhook" | "app">("webhook");
  const [region, setRegion] = useState<"feishu" | "lark">("feishu");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [signSecret, setSignSecret] = useState("");
  const [appId, setAppId] = useState("");
  const [appSecret, setAppSecret] = useState("");
  const [chatId, setChatId] = useState("");
  const [configValues, setConfigValues] = useState<Record<string, string | boolean>>({});
  const [secretValues, setSecretValues] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    if (editing) {
      setName(editing.name);
      setMode(strCfg(editing.config, "mode", "webhook") === "app" ? "app" : "webhook");
      setRegion(strCfg(editing.config, "region", "feishu") === "lark" ? "lark" : "feishu");
      setAppId(strCfg(editing.config, "app_id", ""));
      setChatId(strCfg(editing.config, "chat_id", ""));
      setWebhookUrl("");
      setSignSecret("");
      setAppSecret("");
      const nextCfg: Record<string, string | boolean> = {};
      for (const f of fields) {
        if (f.type === "secret") continue;
        if (f.type === "boolean") {
          nextCfg[f.key] = Boolean(editing.config?.[f.key]);
        } else {
          nextCfg[f.key] = strCfg(editing.config, f.key, "");
        }
      }
      setConfigValues(nextCfg);
      setSecretValues({});
    } else {
      setName("");
      setMode("webhook");
      setRegion("feishu");
      setAppId("");
      setChatId("");
      setWebhookUrl("");
      setSignSecret("");
      setAppSecret("");
      const nextCfg: Record<string, string | boolean> = {};
      for (const f of fields) {
        if (f.type === "secret") continue;
        nextCfg[f.key] = f.type === "boolean" ? false : "";
      }
      setConfigValues(nextCfg);
      setSecretValues({});
    }
  }, [open, editing, fields]);

  const hasSecret = (key: string) => Boolean(editing?.secret_fields?.includes(key));
  const hasWebhookSecret = hasSecret("webhook_url");
  const hasSignSecret = hasSecret("sign_secret");
  const hasAppSecret = hasSecret("app_secret");

  const canSave = useMemo(() => {
    if (!name.trim()) return false;
    if (isFeishu) {
      return mode === "webhook"
        ? Boolean(webhookUrl.trim() || hasWebhookSecret)
        : Boolean(appId.trim() && chatId.trim() && (appSecret.trim() || hasAppSecret));
    }
    for (const f of fields) {
      if (!f.required) continue;
      if (f.type === "secret") {
        if (!(secretValues[f.key]?.trim() || hasSecret(f.key))) return false;
      } else if (f.type !== "boolean") {
        const val = configValues[f.key];
        if (typeof val !== "string" || !val.trim()) return false;
      }
    }
    return true;
  }, [name, isFeishu, mode, webhookUrl, hasWebhookSecret, appId, chatId, appSecret, hasAppSecret, fields, secretValues, configValues, editing]);

  const handleSave = async () => {
    if (!ws || !canSave || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      let channelCfg: Record<string, unknown> = {};
      const secrets: Record<string, string> = {};

      if (isFeishu) {
        channelCfg =
          mode === "app"
            ? { mode: "app", region, app_id: appId.trim(), chat_id: chatId.trim() }
            : { mode: "webhook" };
        if (mode === "webhook") {
          if (webhookUrl.trim()) secrets.webhook_url = webhookUrl.trim();
          if (signSecret.trim()) secrets.sign_secret = signSecret.trim();
        } else {
          if (appSecret.trim()) secrets.app_secret = appSecret.trim();
        }
      } else {
        for (const f of fields) {
          if (f.type === "secret") {
            const val = secretValues[f.key]?.trim();
            if (val) secrets[f.key] = val;
          } else if (f.type === "boolean") {
            channelCfg[f.key] = Boolean(configValues[f.key]);
          } else {
            const val = typeof configValues[f.key] === "string" ? (configValues[f.key] as string).trim() : "";
            if (val) channelCfg[f.key] = val;
          }
        }
      }

      if (editing) {
        await updateAlertChannel(config, ws, editing.id, {
          name: name.trim(),
          enabled: editing.enabled,
          config: channelCfg,
          ...(Object.keys(secrets).length > 0 ? { secrets, secret_operation: "set" } : { secret_operation: "keep" }),
        });
        toast({ message: t("alerting.channels.saved") });
      } else {
        await createAlertChannel(config, ws, {
          channel_type: channelType,
          name: name.trim(),
          enabled: true,
          config: channelCfg,
          secrets,
        });
        toast({ message: t("alerting.channels.created") });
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

  const providerLabel = channelDescriptor ? (channelDescriptor.name[locale] ?? channelDescriptor.name.en ?? channelType) : "";
  const modalTitle = isEdit
    ? t("alerting.channels.edit")
    : providerLabel
      ? `${t("alerting.channels.add")} · ${providerLabel}`
      : t("alerting.channels.new");

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("alerting.channels.title")}
      title={modalTitle}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" disabled={!canSave || saving} onClick={() => void handleSave()}>
            {saving ? <MosaicSpinner size={12} /> : null}
            {t("common.save")}
          </Button>
        </>
      }
    >
      {failure ? <ErrorNotice failure={failure} /> : null}

      <div className="flex flex-col gap-3.5">
        <label className="flex flex-col gap-1.5">
          <span className="text-small font-medium text-ink-2">{t("alerting.channels.name")}</span>
          <Input
            value={name}
            placeholder={t("alerting.channels.namePlaceholder")}
            onChange={(e) => setName(e.target.value)}
          />
        </label>

        {isFeishu ? (
          <>
            <div className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{t("alerting.channels.mode")}</span>
              <Segmented
                value={mode}
                label={t("alerting.channels.mode")}
                options={[
                  { value: "webhook", label: t("alerting.channels.mode.webhook") },
                  { value: "app", label: t("alerting.channels.mode.app") },
                ]}
                onValueChange={(v) => setMode(v as "webhook" | "app")}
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
                <div className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">{t("integrations.feishu.region")}</span>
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
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="flex flex-col gap-1.5">
                    <span className="text-small font-medium text-ink-2">{t("integrations.feishu.appId")}</span>
                    <Input value={appId} placeholder="cli_..." onChange={(e) => setAppId(e.target.value)} />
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

                <label className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">{t("alerting.channels.chatId")}</span>
                  <Input
                    value={chatId}
                    placeholder={t("alerting.channels.chatIdPlaceholder")}
                    onChange={(e) => setChatId(e.target.value)}
                  />
                </label>
              </div>
            )}
          </>
        ) : (
          <div className="flex flex-col gap-3">
            {fields.map((field) => {
              const label = field.label[locale] ?? field.label.en ?? field.key;
              if (field.type === "boolean") {
                return (
                  <div key={field.key} className="flex items-center justify-between gap-3">
                    <span className="text-small font-medium text-ink-2">{label}</span>
                    <Switch
                      checked={Boolean(configValues[field.key])}
                      onCheckedChange={(checked) => setConfigValues((prev) => ({ ...prev, [field.key]: checked }))}
                    />
                  </div>
                );
              }
              if (field.type === "secret") {
                const stored = hasSecret(field.key);
                return (
                  <label key={field.key} className="flex flex-col gap-1.5">
                    <span className="text-small font-medium text-ink-2">
                      {label}
                      {!field.required ? (
                        <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span>
                      ) : null}
                    </span>
                    <Input
                      type="password"
                      value={secretValues[field.key] ?? ""}
                      placeholder={stored ? t("integrations.feishu.secretKeepPlaceholder") : (field.placeholder ?? "")}
                      autoComplete="new-password"
                      onChange={(e) => setSecretValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                    />
                  </label>
                );
              }
              return (
                <label key={field.key} className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink-2">
                    {label}
                    {!field.required ? (
                      <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span>
                    ) : null}
                  </span>
                  <Input
                    value={typeof configValues[field.key] === "string" ? (configValues[field.key] as string) : ""}
                    placeholder={field.placeholder ?? ""}
                    onChange={(e) => setConfigValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                  />
                </label>
              );
            })}
          </div>
        )}
      </div>
    </Modal>
  );
}
