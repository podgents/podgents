import { useEffect, useState } from "react";
import { Check, Copy, Send } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { BotFieldFiltersEditor, cleanFieldFilters, parseCommaList } from "@/components/bot/BotWatcherDialog";
import { Button } from "@/components/ui/button";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  createBotWebhook,
  testBotWebhook,
  updateBotWebhook,
  type BotFieldFilter,
  type BotWebhook,
  type BotWebhookWithSecret,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";

const DEFAULT_SLOT = "__default__";

export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* Fall through to textarea copy fallback. */
  }
  if (typeof document === "undefined") return false;
  const node = document.createElement("textarea");
  node.value = text;
  node.setAttribute("readonly", "");
  node.style.position = "fixed";
  node.style.opacity = "0";
  document.body.appendChild(node);
  node.select();
  try {
    return document.execCommand("copy");
  } finally {
    document.body.removeChild(node);
  }
}

export function resolveWebhookUrl(config: ClientConfig, webhook: Pick<BotWebhook, "webhook_url" | "ingest_path">): string {
  const raw = webhook.webhook_url || webhook.ingest_path || "";
  if (!raw) return "";
  if (/^https?:\/\//i.test(raw)) return raw;
  const base = config.baseUrl?.replace(/\/+$/, "") || (typeof window !== "undefined" ? window.location.origin : "");
  return base ? `${base}${raw.startsWith("/") ? raw : `/${raw}`}` : raw;
}

/**
 * Dialog for creating/editing a signed inbound Bot webhook and revealing its one-time `whsec_` secret.
 */
export function BotWebhookDialog({
  open,
  config,
  agent,
  editing,
  revealed,
  onClose,
  onSaved,
  onTested,
}: {
  open: boolean;
  config: ClientConfig;
  agent: Agent;
  editing: BotWebhook | null;
  /** Pre-populated one-time secret payload when opened directly from a secret rotation action. */
  revealed?: BotWebhookWithSecret | null;
  onClose: () => void;
  onSaved: (webhook: BotWebhook) => void;
  onTested?: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";
  const slots = agent.runtime_pool?.slots ?? [];

  const [name, setName] = useState("");
  const [eventTypes, setEventTypes] = useState("");
  const [keywords, setKeywords] = useState("");
  const [fieldFilters, setFieldFilters] = useState<BotFieldFilter[]>([]);
  const [prompt, setPrompt] = useState("");
  const [slotId, setSlotId] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [secretView, setSecretView] = useState<BotWebhookWithSecret | null>(null);
  const [copiedField, setCopiedField] = useState<"url" | "secret" | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setCopiedField(null);
    if (revealed) {
      setSecretView(revealed);
      return;
    }
    setSecretView(null);
    if (editing) {
      setName(editing.name);
      setEventTypes((editing.event_types ?? []).join(", "));
      setKeywords((editing.keywords ?? []).join(", "));
      setFieldFilters(editing.field_filters ?? []);
      setPrompt(editing.prompt ?? "");
      setSlotId(editing.slot_id ?? "");
      setEnabled(editing.enabled);
      setAdvancedOpen(
        Boolean(
          (editing.keywords?.length ?? 0) > 0 ||
            (editing.field_filters?.length ?? 0) > 0 ||
            editing.slot_id,
        ),
      );
    } else {
      setName("");
      setEventTypes("");
      setKeywords("");
      setFieldFilters([]);
      setPrompt("");
      setSlotId("");
      setEnabled(true);
      setAdvancedOpen(false);
    }
  }, [open, editing, revealed]);

  const handleCopy = async (kind: "url" | "secret", value: string) => {
    const ok = await copyToClipboard(value);
    if (!ok) return;
    setCopiedField(kind);
    toast({ message: t("bot.webhooks.copied") });
    window.setTimeout(() => {
      setCopiedField((cur) => (cur === kind ? null : cur));
    }, 1800);
  };

  const handleSendTest = async (webhook: BotWebhook) => {
    if (!workspaceId || testing) return;
    setTesting(true);
    try {
      const res = await testBotWebhook(config, workspaceId, agent.id, webhook.id);
      if (res.status === "queued") {
        toast({ message: t("bot.webhooks.testQueued") });
      } else if (res.status === "skipped_filtered") {
        toast({ message: t("bot.webhooks.testFiltered") });
      } else {
        toast({ message: t("bot.webhooks.testDone", { status: res.status }) });
      }
      onTested?.();
    } catch (error) {
      const apiErr = error instanceof ApiFailure ? error : null;
      const reason = apiErr ? errorReasonKey(apiErr.code, apiErr.details?.reason) : null;
      toast({ message: t(reason ?? apiErr?.messageKey ?? "error.internal_error"), tone: "error" });
    } finally {
      setTesting(false);
    }
  };

  const canSave = Boolean(name.trim() && !saving);

  const filterCount = parseCommaList(keywords).length + cleanFieldFilters(fieldFilters).length;
  const summaryParts: string[] = [];
  if (filterCount > 0) summaryParts.push(`${filterCount}`);
  if (slotId) summaryParts.push(slotId);

  const submit = async () => {
    if (!canSave || !workspaceId) return;
    setSaving(true);
    setFailure(null);
    const payload = {
      name: name.trim(),
      event_types: parseCommaList(eventTypes),
      keywords: parseCommaList(keywords),
      field_filters: cleanFieldFilters(fieldFilters),
      prompt: prompt.trim(),
      slot_id: slotId,
      enabled,
    };
    try {
      if (editing) {
        const saved = await updateBotWebhook(config, workspaceId, agent.id, editing.id, payload, editing.version);
        toast({ message: t("bot.webhooks.saved") });
        onSaved(saved);
        onClose();
      } else {
        const created = await createBotWebhook(config, workspaceId, agent.id, payload);
        toast({ message: t("bot.webhooks.created") });
        onSaved(created);
        setSecretView(created);
      }
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  if (secretView) {
    const fullUrl = resolveWebhookUrl(config, secretView);
    return (
      <Modal
        open={open}
        onClose={onClose}
        parent={secretView.name}
        title={t("bot.webhooks.secretTitle")}
        footer={
          <>
            <Button
              variant="default"
              className="mr-auto gap-1.5"
              disabled={testing || !secretView.enabled}
              onClick={() => void handleSendTest(secretView)}
            >
              <Send className="h-3.5 w-3.5" aria-hidden="true" />
              {t("bot.webhooks.sendTest")}
            </Button>
            <Button variant="primary" onClick={onClose}>
              {t("bot.webhooks.done")}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-3.5">
          <div className="flex items-center gap-2">
            <span className="inline-flex items-center rounded-pill bg-warn-bg px-2 py-0.5 text-micro font-medium text-warn">
              {t("bot.webhooks.shownOnce")}
            </span>
            <span className="font-mono text-micro text-ink-4 tabular-nums">v{secretView.secret_version}</span>
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-small font-medium text-ink">{t("bot.webhooks.url")}</span>
            <div className="flex items-center gap-1.5">
              <Input readOnly value={fullUrl} aria-label={t("bot.webhooks.url")} className="font-mono text-micro" />
              <Button
                type="button"
                variant="default"
                size="sm"
                className="flex-none gap-1"
                aria-label={t("bot.webhooks.copyUrl")}
                onClick={() => void handleCopy("url", fullUrl)}
              >
                {copiedField === "url" ? (
                  <Check className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                ) : (
                  <Copy className="h-3.5 w-3.5" aria-hidden="true" />
                )}
              </Button>
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-small font-medium text-ink">{t("bot.webhooks.secret")}</span>
            <div className="flex items-center gap-1.5">
              <Input
                readOnly
                value={secretView.secret}
                aria-label={t("bot.webhooks.secret")}
                className="font-mono text-micro"
              />
              <Button
                type="button"
                variant="default"
                size="sm"
                className="flex-none gap-1"
                aria-label={t("bot.webhooks.copySecret")}
                onClick={() => void handleCopy("secret", secretView.secret)}
              >
                {copiedField === "secret" ? (
                  <Check className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                ) : (
                  <Copy className="h-3.5 w-3.5" aria-hidden="true" />
                )}
              </Button>
            </div>
          </div>
        </div>
      </Modal>
    );
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={agent.name}
      title={t(editing ? "bot.webhooks.edit" : "bot.webhooks.create")}
      footer={
        <>
          <label className="mr-auto flex items-center gap-2 text-small text-ink-2">
            <Switch checked={enabled} onCheckedChange={setEnabled} aria-label={t("bot.routines.enabled")} />
            <span>{t("bot.routines.enabled")}</span>
          </label>
          <Button variant="default" onClick={onClose} disabled={saving}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={!canSave}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        {failure ? <ErrorNotice failure={failure} /> : null}

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-webhook-name" className="text-small font-medium text-ink">
            {t("bot.webhooks.name")}
          </label>
          <Input
            id="bot-webhook-name"
            autoFocus
            value={name}
            placeholder={t("bot.webhooks.namePlaceholder")}
            onChange={(event) => setName(event.target.value)}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-webhook-events" className="text-small font-medium text-ink">
            {t("bot.webhooks.eventTypes")}
          </label>
          <Input
            id="bot-webhook-events"
            value={eventTypes}
            placeholder={t("bot.webhooks.eventTypesPlaceholder")}
            onChange={(event) => setEventTypes(event.target.value)}
            className="font-mono text-small"
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-webhook-prompt" className="text-small font-medium text-ink">
            {t("bot.watchers.instruction")}
          </label>
          <Textarea
            id="bot-webhook-prompt"
            rows={3}
            value={prompt}
            placeholder={t("bot.routines.instructionPlaceholder")}
            onChange={(event) => setPrompt(event.target.value)}
          />
        </div>

        <FormDisclosure
          label={t("bot.watchers.advanced")}
          summary={summaryParts.length > 0 ? summaryParts.join(" · ") : undefined}
          open={advancedOpen}
          onOpenChange={setAdvancedOpen}
        >
          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1">
              <label htmlFor="bot-webhook-keywords" className="text-micro font-medium text-ink-2">
                {t("bot.watchers.keywords")}
              </label>
              <Input
                id="bot-webhook-keywords"
                value={keywords}
                placeholder={t("bot.watchers.keywordsPlaceholder")}
                onChange={(event) => setKeywords(event.target.value)}
                className="h-8 text-micro"
              />
            </div>

            <BotFieldFiltersEditor value={fieldFilters} onChange={setFieldFilters} />

            {slots.length > 1 || slotId ? (
              <div className="flex flex-col gap-1">
                <span className="text-micro font-medium text-ink-2">{t("bot.routines.slot")}</span>
                <Select
                  value={slotId || DEFAULT_SLOT}
                  onValueChange={(value) => setSlotId(value === DEFAULT_SLOT ? "" : value)}
                >
                  <SelectTrigger aria-label={t("bot.routines.slot")} className="h-8 text-micro">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={DEFAULT_SLOT}>{t("bot.config.wakeSlotDefault")}</SelectItem>
                    {slots.map((slot) => (
                      <SelectItem key={slot.id} value={slot.id}>
                        {slot.id} · {slot.tool}
                        {slot.model ? ` · ${slot.model}` : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : null}
          </div>
        </FormDisclosure>
      </div>
    </Modal>
  );
}
