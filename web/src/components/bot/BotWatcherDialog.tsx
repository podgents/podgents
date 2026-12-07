import { useEffect, useState } from "react";
import { Plus, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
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
  DEFAULT_WATCHER_INTERVAL_MINUTES,
  MAX_WATCHER_INTERVAL_MINUTES,
  MIN_WATCHER_INTERVAL_MINUTES,
  createBotWatcher,
  formatWatcherInterval,
  updateBotWatcher,
  type BotFieldFilter,
  type BotFieldFilterOp,
  type BotWatcher,
  type BotWatcherConfig,
  type BotWatcherKind,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";

const DEFAULT_SLOT = "__default__";
const INTERVAL_PRESETS = [5, 15, 60, 360, 1440] as const;
const WATCHER_KINDS: BotWatcherKind[] = ["http", "command", "file"];

/** Splits a comma-separated string into trimmed unique non-empty values. */
export function parseCommaList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,，]/)) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const key = trimmed.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(trimmed);
  }
  return out;
}

/** Filters out incomplete JSON field filter rows before submission. */
export function cleanFieldFilters(rows: BotFieldFilter[]): BotFieldFilter[] {
  return rows
    .map((row) => ({ path: row.path.trim(), op: row.op, value: row.value.trim() }))
    .filter((row) => row.path.length > 0);
}

/** Compact dynamic editor for dotted JSON path filter rules shared by watchers and webhooks. */
export function BotFieldFiltersEditor({
  value,
  onChange,
}: {
  value: BotFieldFilter[];
  onChange: (next: BotFieldFilter[]) => void;
}) {
  const { t } = useI18n();

  const updateRow = (index: number, patch: Partial<BotFieldFilter>) => {
    onChange(value.map((row, idx) => (idx === index ? { ...row, ...patch } : row)));
  };

  const removeRow = (index: number) => {
    onChange(value.filter((_, idx) => idx !== index));
  };

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-micro font-medium text-ink-2">{t("bot.watchers.fieldFilters")}</span>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          className="h-6 gap-1 px-1.5 text-micro text-ink-2 hover:text-ink"
          onClick={() => onChange([...value, { path: "", op: "equals", value: "" }])}
        >
          <Plus className="h-3 w-3" aria-hidden="true" />
          {t("bot.watchers.addField")}
        </Button>
      </div>
      {value.map((row, index) => (
        <div key={index} className="flex items-center gap-1.5">
          <Input
            value={row.path}
            placeholder={t("bot.watchers.fieldPath")}
            aria-label={`${t("bot.watchers.fieldFilters")} path ${index + 1}`}
            onChange={(event) => updateRow(index, { path: event.target.value })}
            className="h-8 min-w-0 flex-1 font-mono text-micro"
          />
          <Select value={row.op} onValueChange={(op) => updateRow(index, { op: op as BotFieldFilterOp })}>
            <SelectTrigger
              aria-label={`${t("bot.watchers.fieldFilters")} op ${index + 1}`}
              className="h-8 w-[84px] flex-none px-2 text-micro"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="equals">{t("bot.watchers.op.equals")}</SelectItem>
              <SelectItem value="contains">{t("bot.watchers.op.contains")}</SelectItem>
            </SelectContent>
          </Select>
          <Input
            value={row.value}
            placeholder={t("bot.watchers.fieldValue")}
            aria-label={`${t("bot.watchers.fieldFilters")} value ${index + 1}`}
            onChange={(event) => updateRow(index, { value: event.target.value })}
            className="h-8 min-w-0 flex-1 text-micro"
          />
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t("common.delete")}
            className="flex-none text-ink-4 hover:text-err"
            onClick={() => removeRow(index)}
          >
            <X className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      ))}
    </div>
  );
}

/**
 * Compact dialog for creating or editing a zero-token Bot change watcher (HTTP, command, or file).
 */
export function BotWatcherDialog({
  open,
  config,
  agent,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  config: ClientConfig;
  agent: Agent;
  editing: BotWatcher | null;
  onClose: () => void;
  onSaved: (watcher: BotWatcher) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";
  const slots = agent.runtime_pool?.slots ?? [];

  const [name, setName] = useState("");
  const [kind, setKind] = useState<BotWatcherKind>("http");
  const [target, setTarget] = useState("");
  const [interval, setInterval] = useState<string>(String(DEFAULT_WATCHER_INTERVAL_MINUTES));
  const [prompt, setPrompt] = useState("");
  const [method, setMethod] = useState<"GET" | "HEAD">("GET");
  const [cwd, setCwd] = useState("");
  const [timeoutSec, setTimeoutSec] = useState("");
  const [keywords, setKeywords] = useState("");
  const [fieldFilters, setFieldFilters] = useState<BotFieldFilter[]>([]);
  const [slotId, setSlotId] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    if (editing) {
      setName(editing.name);
      setKind(editing.kind);
      setTarget(editing.target);
      setInterval(String(editing.interval_minutes));
      setPrompt(editing.prompt ?? "");
      setMethod(editing.config?.method === "HEAD" ? "HEAD" : "GET");
      setCwd(editing.config?.cwd ?? "");
      setTimeoutSec(editing.config?.timeout_seconds ? String(editing.config.timeout_seconds) : "");
      setKeywords((editing.filter?.keywords ?? []).join(", "));
      setFieldFilters(editing.filter?.field_filters ?? []);
      setSlotId(editing.slot_id ?? "");
      setEnabled(editing.enabled);
      const hasAdv = Boolean(
        editing.config?.method === "HEAD" ||
          editing.config?.cwd ||
          (editing.filter?.keywords?.length ?? 0) > 0 ||
          (editing.filter?.field_filters?.length ?? 0) > 0 ||
          editing.slot_id,
      );
      setAdvancedOpen(hasAdv);
    } else {
      setName("");
      setKind("http");
      setTarget("");
      setInterval(String(DEFAULT_WATCHER_INTERVAL_MINUTES));
      setPrompt("");
      setMethod("GET");
      setCwd("");
      setTimeoutSec("");
      setKeywords("");
      setFieldFilters([]);
      setSlotId("");
      setEnabled(true);
      setAdvancedOpen(false);
    }
  }, [open, editing]);

  const parsedInterval = Number.parseInt(interval, 10);
  const intervalValid =
    Number.isInteger(parsedInterval) &&
    parsedInterval >= MIN_WATCHER_INTERVAL_MINUTES &&
    parsedInterval <= MAX_WATCHER_INTERVAL_MINUTES;

  const canSave = Boolean(name.trim() && target.trim() && intervalValid && !saving);

  const summaryParts: string[] = [];
  if (kind === "http" && method === "HEAD") summaryParts.push("HEAD");
  const kwCount = parseCommaList(keywords).length;
  const ffCount = cleanFieldFilters(fieldFilters).length;
  if (kwCount + ffCount > 0) summaryParts.push(`${kwCount + ffCount}`);
  if (slotId) summaryParts.push(slotId);

  const submit = async () => {
    if (!canSave || !workspaceId) return;
    setSaving(true);
    setFailure(null);

    const parsedTimeout = Number.parseInt(timeoutSec.trim(), 10);
    const watcherConfig: BotWatcherConfig = {};
    if (kind === "http") {
      watcherConfig.method = method;
      if (editing?.config?.headers && Object.keys(editing.config.headers).length > 0) {
        watcherConfig.headers = editing.config.headers;
      }
      if (Number.isInteger(parsedTimeout) && parsedTimeout > 0) {
        watcherConfig.timeout_seconds = parsedTimeout;
      }
    } else if (kind === "command") {
      if (cwd.trim()) watcherConfig.cwd = cwd.trim();
      if (Number.isInteger(parsedTimeout) && parsedTimeout > 0) {
        watcherConfig.timeout_seconds = parsedTimeout;
      }
    }

    const filter = {
      keywords: parseCommaList(keywords),
      field_filters: cleanFieldFilters(fieldFilters),
    };

    try {
      const saved = editing
        ? await updateBotWatcher(
            config,
            workspaceId,
            agent.id,
            editing.id,
            {
              name: name.trim(),
              target: target.trim(),
              config: watcherConfig,
              filter,
              prompt: prompt.trim(),
              slot_id: slotId,
              interval_minutes: parsedInterval,
              enabled,
            },
            editing.version,
          )
        : await createBotWatcher(config, workspaceId, agent.id, {
            name: name.trim(),
            kind,
            target: target.trim(),
            config: watcherConfig,
            filter,
            prompt: prompt.trim(),
            slot_id: slotId || undefined,
            interval_minutes: parsedInterval,
            enabled,
          });
      toast({ message: t(editing ? "bot.watchers.saved" : "bot.watchers.created") });
      onSaved(saved);
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={agent.name}
      title={t(editing ? "bot.watchers.edit" : "bot.watchers.create")}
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
          <label htmlFor="bot-watcher-name" className="text-small font-medium text-ink">
            {t("bot.watchers.name")}
          </label>
          <Input
            id="bot-watcher-name"
            autoFocus
            value={name}
            placeholder={t("bot.watchers.namePlaceholder")}
            onChange={(event) => setName(event.target.value)}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <span className="text-small font-medium text-ink">{t("bot.watchers.kind")}</span>
          <div className="inline-flex rounded-[10px] bg-surface-3 p-0.5" role="group" aria-label={t("bot.watchers.kind")}>
            {WATCHER_KINDS.map((item) => (
              <button
                key={item}
                type="button"
                disabled={Boolean(editing) && editing?.kind !== item}
                aria-pressed={kind === item}
                onClick={() => setKind(item)}
                className={cn(
                  "flex-1 rounded-[8px] px-2.5 py-1.5 text-small transition-colors",
                  kind === item ? "bg-surface font-medium text-ink shadow-xs" : "text-ink-3 hover:text-ink",
                  Boolean(editing) && editing?.kind !== item && "cursor-not-allowed opacity-40",
                )}
              >
                {t(`bot.watchers.kind.${item}`)}
              </button>
            ))}
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-watcher-target" className="text-small font-medium text-ink">
            {t("bot.watchers.target")}
          </label>
          <Input
            id="bot-watcher-target"
            value={target}
            placeholder={t(`bot.watchers.targetPlaceholder.${kind}`)}
            onChange={(event) => setTarget(event.target.value)}
            className="font-mono text-small"
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-watcher-interval" className="text-small font-medium text-ink">
            {t("bot.watchers.interval")}
          </label>
          <div className="flex flex-wrap items-center gap-1.5">
            {INTERVAL_PRESETS.map((preset) => (
              <button
                key={preset}
                type="button"
                aria-pressed={parsedInterval === preset}
                onClick={() => setInterval(String(preset))}
                className={cn(
                  "h-8 rounded-[8px] border px-2.5 text-micro tabular-nums transition-colors",
                  parsedInterval === preset
                    ? "border-brand-500 bg-sage-100 font-medium text-brand-500"
                    : "border-line-soft bg-surface text-ink-2 hover:border-line hover:text-ink",
                )}
              >
                {formatWatcherInterval(preset)}
              </button>
            ))}
            <Input
              id="bot-watcher-interval"
              type="number"
              min={MIN_WATCHER_INTERVAL_MINUTES}
              max={MAX_WATCHER_INTERVAL_MINUTES}
              value={interval}
              onChange={(event) => setInterval(event.target.value)}
              className="ml-auto h-8 w-20 text-right font-mono text-micro tabular-nums"
            />
          </div>
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-watcher-prompt" className="text-small font-medium text-ink">
            {t("bot.watchers.instruction")}
          </label>
          <Textarea
            id="bot-watcher-prompt"
            rows={3}
            value={prompt}
            placeholder={t("bot.watchers.instructionPlaceholder")}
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
            {kind === "http" ? (
              <div className="grid grid-cols-2 gap-2.5">
                <div className="flex flex-col gap-1">
                  <span className="text-micro font-medium text-ink-2">{t("bot.watchers.method")}</span>
                  <Select value={method} onValueChange={(v) => setMethod(v as "GET" | "HEAD")}>
                    <SelectTrigger aria-label={t("bot.watchers.method")} className="h-8 text-micro">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="GET">GET</SelectItem>
                      <SelectItem value="HEAD">HEAD</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-watcher-timeout" className="text-micro font-medium text-ink-2">
                    {t("bot.watchers.timeout")}
                  </label>
                  <Input
                    id="bot-watcher-timeout"
                    type="number"
                    min={1}
                    max={30}
                    placeholder="15"
                    value={timeoutSec}
                    onChange={(event) => setTimeoutSec(event.target.value)}
                    className="h-8 font-mono text-micro tabular-nums"
                  />
                </div>
              </div>
            ) : kind === "command" ? (
              <div className="grid grid-cols-[1fr_104px] gap-2.5">
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-watcher-cwd" className="text-micro font-medium text-ink-2">
                    {t("bot.watchers.cwd")}
                  </label>
                  <Input
                    id="bot-watcher-cwd"
                    value={cwd}
                    placeholder={t("bot.watchers.cwdPlaceholder")}
                    onChange={(event) => setCwd(event.target.value)}
                    className="h-8 font-mono text-micro"
                  />
                </div>
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-watcher-timeout" className="text-micro font-medium text-ink-2">
                    {t("bot.watchers.timeout")}
                  </label>
                  <Input
                    id="bot-watcher-timeout"
                    type="number"
                    min={1}
                    max={60}
                    placeholder="30"
                    value={timeoutSec}
                    onChange={(event) => setTimeoutSec(event.target.value)}
                    className="h-8 font-mono text-micro tabular-nums"
                  />
                </div>
              </div>
            ) : null}

            <div className="flex flex-col gap-1">
              <label htmlFor="bot-watcher-keywords" className="text-micro font-medium text-ink-2">
                {t("bot.watchers.keywords")}
              </label>
              <Input
                id="bot-watcher-keywords"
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
