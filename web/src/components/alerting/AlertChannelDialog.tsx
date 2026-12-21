import { useEffect, useState } from "react";

import { AlertModal, INTERNAL_FAILURE, useAlertSubmit } from "@/components/alerting/alertPrimitives";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { createAlertChannel, updateAlertChannel, type AlertChannel, type AlertChannelDescriptor } from "@/lib/alerting";

interface ChannelFieldSpec { key: string; label: string; type: "string" | "secret" | "boolean"; required?: boolean; placeholder?: string }
const strCfg = (cfg: Record<string, unknown> | undefined, k: string, fb = "") => (typeof cfg?.[k] === "string" && (cfg[k] as string).trim() ? (cfg[k] as string).trim() : fb);

/** Modal for creating or editing external workspace alert notification channels. */
export function AlertChannelDialog({ open, editing, channelDescriptor, onClose, onSaved }: {
  open: boolean; editing: AlertChannel | null; channelDescriptor?: AlertChannelDescriptor | null; onClose: () => void; onSaved: () => void;
}) {
  const { t, locale, config, busy: saving, failure, setFailure, submit } = useAlertSubmit();
  const channelType = editing?.channel_type ?? channelDescriptor?.type ?? "feishu";
  const isFeishu = channelType === "feishu";
  const [st, setSt] = useState({ name: "", mode: "webhook" as "webhook" | "app", region: "feishu" as "feishu" | "lark", vals: {} as Record<string, string | boolean> });

  const activeFields: ChannelFieldSpec[] = isFeishu
    ? st.mode === "webhook"
      ? [{ key: "webhook_url", label: t("integrations.push.webhookUrl"), type: "secret", required: true, placeholder: t("integrations.push.webhookPlaceholder") }, { key: "sign_secret", label: t("integrations.push.signSecret"), type: "secret" }]
      : [{ key: "app_id", label: t("integrations.feishu.appId"), type: "string", required: true, placeholder: "cli_..." }, { key: "app_secret", label: t("integrations.feishu.appSecret"), type: "secret", required: true, placeholder: "••••••••" }, { key: "chat_id", label: t("alerting.channels.chatId"), type: "string", required: true, placeholder: t("alerting.channels.chatIdPlaceholder") }]
    : (channelDescriptor?.fields ?? []).map((f) => ({ key: f.key, label: f.label[locale] ?? f.label.en ?? f.key, required: f.required, placeholder: f.placeholder, type: f.type === "boolean" || f.type === "secret" ? f.type : "string" }));

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    const vals: Record<string, string | boolean> = isFeishu ? { app_id: strCfg(editing?.config, "app_id"), chat_id: strCfg(editing?.config, "chat_id") } : {};
    if (!isFeishu) for (const f of channelDescriptor?.fields ?? []) if (f.type !== "secret") vals[f.key] = f.type === "boolean" ? Boolean(editing?.config?.[f.key]) : strCfg(editing?.config, f.key);
    setSt({ name: editing?.name ?? "", mode: strCfg(editing?.config, "mode", "webhook") === "app" ? "app" : "webhook", region: strCfg(editing?.config, "region", "feishu") === "lark" ? "lark" : "feishu", vals });
  }, [open, editing, isFeishu, channelDescriptor, setFailure]);

  const hasSecret = (k: string) => Boolean(editing?.secret_fields?.includes(k));
  const strVal = (k: string) => (typeof st.vals[k] === "string" ? (st.vals[k] as string) : "");
  const canSave = Boolean(st.name.trim()) && activeFields.every((f) => !f.required || f.type === "boolean" || Boolean(strVal(f.key).trim() || (f.type === "secret" && hasSecret(f.key))));

  const handleSave = () => {
    if (!canSave) return;
    const cfg: Record<string, unknown> = isFeishu ? (st.mode === "app" ? { mode: "app", region: st.region } : { mode: "webhook" }) : {};
    const sec: Record<string, string> = {};
    for (const f of activeFields) {
      if (f.type === "boolean") cfg[f.key] = Boolean(st.vals[f.key]);
      else { const v = strVal(f.key).trim(); if (v) (f.type === "secret" ? sec : cfg)[f.key] = v; }
    }
    void submit(async (ws) => {
      if (editing) await updateAlertChannel(config, ws, editing.id, { name: st.name.trim(), enabled: editing.enabled, config: cfg, ...(Object.keys(sec).length ? { secrets: sec, secret_operation: "set" } : { secret_operation: "keep" }) });
      else await createAlertChannel(config, ws, { channel_type: channelType, name: st.name.trim(), enabled: true, config: cfg, secrets: sec });
      return true;
    }, editing ? "alerting.channels.saved" : "alerting.channels.created", () => { onSaved(); onClose(); }, INTERNAL_FAILURE);
  };

  const provider = channelDescriptor ? (channelDescriptor.name[locale] ?? channelDescriptor.name.en ?? channelType) : "";
  const title = editing ? t("alerting.channels.edit") : provider ? `${t("alerting.channels.add")} · ${provider}` : t("alerting.channels.new");
  const segs = isFeishu ? [
    { key: "mode", label: t("alerting.channels.mode"), value: st.mode, options: [{ value: "webhook", label: t("alerting.channels.mode.webhook") }, { value: "app", label: t("alerting.channels.mode.app") }], onChange: (v: string) => setSt((p) => ({ ...p, mode: v as "webhook" | "app" })) },
    ...(st.mode === "app" ? [{ key: "region", size: "sm" as const, label: t("integrations.feishu.region"), value: st.region, options: [{ value: "feishu", label: t("integrations.feishu.region.feishu") }, { value: "lark", label: t("integrations.feishu.region.lark") }], onChange: (v: string) => setSt((p) => ({ ...p, region: v as "feishu" | "lark" })) }] : []),
  ] : [];

  return (
    <AlertModal open={open} onClose={onClose} parent={t("alerting.channels.title")} title={title} saving={saving} disabled={!canSave} submitLabel={t("common.save")} failure={failure} spinner onSubmit={handleSave}>
      <div className="flex flex-col gap-3.5">
        <label className="flex flex-col gap-1.5"><span className="text-small font-medium text-ink-2">{t("alerting.channels.name")}</span><Input value={st.name} placeholder={t("alerting.channels.namePlaceholder")} onChange={(e) => setSt((p) => ({ ...p, name: e.target.value }))} /></label>
        {segs.map((s) => <div key={s.key} className="flex flex-col gap-1.5"><span className="text-small font-medium text-ink-2">{s.label}</span><Segmented size={s.size} value={s.value} label={s.label} options={s.options} onValueChange={s.onChange} /></div>)}
        <div className="flex flex-col gap-3">
          {activeFields.map((f) => f.type === "boolean" ? (
            <div key={f.key} className="flex items-center justify-between gap-3"><span className="text-small font-medium text-ink-2">{f.label}</span><Switch checked={Boolean(st.vals[f.key])} onCheckedChange={(v) => setSt((p) => ({ ...p, vals: { ...p.vals, [f.key]: v } }))} /></div>
          ) : (
            <label key={f.key} className="flex flex-col gap-1.5">
              <span className="text-small font-medium text-ink-2">{f.label}{!f.required ? <span className="ml-1 text-micro font-normal text-ink-4">({t("integrations.feishu.optional")})</span> : null}</span>
              <Input type={f.type === "secret" ? "password" : undefined} autoComplete={f.type === "secret" ? "new-password" : undefined} value={strVal(f.key)}
                placeholder={f.type === "secret" && hasSecret(f.key) ? t("integrations.feishu.secretKeepPlaceholder") : (f.placeholder ?? "")}
                onChange={(e) => setSt((p) => ({ ...p, vals: { ...p.vals, [f.key]: e.target.value } }))} />
            </label>
          ))}
        </div>
      </div>
    </AlertModal>
  );
}
