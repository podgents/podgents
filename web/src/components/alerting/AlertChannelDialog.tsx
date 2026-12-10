import { useEffect, useState } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import {
  createAlertChannel,
  updateAlertChannel,
  type AlertChannel,
} from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

function strCfg(cfg: Record<string, unknown> | undefined, key: string, fallback = ""): string {
  const v = cfg?.[key];
  return typeof v === "string" && v.trim() ? v.trim() : fallback;
}

/**
 * Modal for creating or editing a workspace Feishu / Lark alert notification channel.
 * Supports both Custom Bot Webhook and Feishu App Bot modes with write-only secret storage.
 */
export function AlertChannelDialog({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AlertChannel | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const isEdit = editing !== null;
  const [name, setName] = useState("");
  const [mode, setMode] = useState<"webhook" | "app">("webhook");
  const [region, setRegion] = useState<"feishu" | "lark">("feishu");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [signSecret, setSignSecret] = useState("");
  const [appId, setAppId] = useState("");
  const [appSecret, setAppSecret] = useState("");
  const [chatId, setChatId] = useState("");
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
    } else {
      setName("");
      setMode("webhook");
      setRegion("feishu");
      setAppId("");
      setChatId("");
      setWebhookUrl("");
      setSignSecret("");
      setAppSecret("");
    }
  }, [open, editing]);

  const hasWebhookSecret = Boolean(editing?.secret_fields?.includes("webhook_url"));
  const hasSignSecret = Boolean(editing?.secret_fields?.includes("sign_secret"));
  const hasAppSecret = Boolean(editing?.secret_fields?.includes("app_secret"));

  const canSave =
    Boolean(name.trim()) &&
    (mode === "webhook"
      ? Boolean(webhookUrl.trim() || hasWebhookSecret)
      : Boolean(appId.trim() && chatId.trim() && (appSecret.trim() || hasAppSecret)));

  const handleSave = async () => {
    if (!ws || !canSave || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const channelCfg: Record<string, unknown> =
        mode === "app"
          ? { mode: "app", region, app_id: appId.trim(), chat_id: chatId.trim() }
          : { mode: "webhook" };
      const secrets: Record<string, string> = {};
      if (mode === "webhook") {
        if (webhookUrl.trim()) secrets.webhook_url = webhookUrl.trim();
        if (signSecret.trim()) secrets.sign_secret = signSecret.trim();
      } else {
        if (appSecret.trim()) secrets.app_secret = appSecret.trim();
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
          channel_type: "feishu",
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

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("alerting.channels.title")}
      title={isEdit ? t("alerting.channels.edit") : t("alerting.channels.new")}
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
      </div>
    </Modal>
  );
}
