import { useEffect, useMemo, useRef, useState } from "react";
import { Check, Plus, RotateCcw, Search, UploadCloud } from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Segmented } from "@/components/ui/segmented";
import {
  avatarLabel,
  avatarPresets,
  emojiAvatar,
  iconAvatar,
  parseAvatar,
  presetAvatar,
  presetLabel,
  uploadAvatar,
} from "@/lib/avatar";
import { AVATAR_ICONS, avatarIconLabel } from "@/lib/avatarIcons";
import { EMOJI_BY_GROUP, EMOJI_GROUPS, type EmojiGroup } from "@/lib/emojiData";
import { cn } from "@/lib/cn";
import { uploadFile } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { ErrorNotice } from "@/components/ErrorNotice";

/** Avatar image limit matches the server (5 MiB); larger files can still be uploaded as regular attachments. */
const MAX_AVATAR_BYTES = 5 * 1024 * 1024;

export type AvatarSourceTab = "presets" | "icons" | "emoji" | "upload";
type EmojiFilter = EmojiGroup | "all";

const ALL_SOURCES: readonly AvatarSourceTab[] = ["presets", "icons", "emoji", "upload"];

export interface AvatarPickerProps {
  value: string;
  /** Object name, used as the avatar's tooltip. */
  name: string;
  /** Fallback shown when no avatar is set (kept consistent with the list). */
  fallback: React.ReactNode;
  onChange: (value: string) => void;
  disabled?: boolean;
  /** Trigger size: lg for the primary item in create forms, default on settings pages. */
  size?: "default" | "lg";
  /** Sources offered here; defaults to all four. Accounts pass the three global ones (no upload). */
  sources?: readonly AvatarSourceTab[];
  /** Trigger shape: entities are rounded squares, humans are circles. */
  shape?: "rounded" | "circle";
}

/**
 * Avatar picker: presets, shadcn icons, emoji and uploaded images share one pool.
 *
 * The trigger opens a small popover instead of a nested dialog, so no second overlay
 * stacks on the page dialog: a pick applies immediately with an inline preview, and
 * clicking outside or pressing Esc closes it. Only the draft avatar value changes here;
 * the surrounding form still submits it (uploaded files are persisted on selection,
 * matching the server contract that an avatar is just a reference to a file).
 */
export function AvatarPicker({
  value,
  name,
  fallback,
  onChange,
  disabled,
  size = "default",
  sources = ALL_SOURCES,
  shape = "rounded",
}: AvatarPickerProps) {
  const { t, locale } = useI18n();
  const session = useSession();
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<AvatarSourceTab>("presets");
  const [emojiQuery, setEmojiQuery] = useState("");
  const [emojiGroup, setEmojiGroup] = useState<EmojiFilter>("all");
  const [uploadFailure, setUploadFailure] = useState<ApiFailure | null>(null);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  // Minimum visible duration for the upload spinner.
  const uploadingVisible = useMinimumVisible(uploading, MIN_ACTION_MS);
  const [dragging, setDragging] = useState(false);
  const fileInput = useRef<HTMLInputElement | null>(null);
  const selectedEmoji = useRef<HTMLButtonElement | null>(null);

  const parsed = parseAvatar(value);
  const presets = avatarPresets();

  const emojiMatches = useMemo(() => {
    const query = emojiQuery.trim().toLowerCase();
    const groups = emojiGroup === "all" ? EMOJI_GROUPS : [emojiGroup];
    const pool = groups.flatMap((group) => EMOJI_BY_GROUP[group].map(([char, label, name]) => ({ char, label, name, group })));
    if (!query) return pool;
    return pool.filter((entry) => entry.label.includes(query) || entry.name.includes(query) || entry.char === query);
  }, [emojiGroup, emojiQuery]);

  useEffect(() => {
    if (!open) return;
    setUploadFailure(null);
    setUploadError(null);
    setEmojiQuery("");
    setEmojiGroup("all");
    const preferred: AvatarSourceTab =
      parsed.source === "emoji"
        ? "emoji"
        : parsed.source === "upload"
          ? "upload"
          : parsed.source === "icon"
            ? "icons"
            : "presets";
    setTab(sources.includes(preferred) ? preferred : (sources[0] ?? "presets"));
    // On open only, jump to the source matching the current value; tab switches during selection keep input.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  /** The current emoji may sit deep in a long list; scroll near it on open (popover content mounts a tick late). */
  useEffect(() => {
    if (!open || tab !== "emoji") return;
    const timer = window.setTimeout(() => {
      selectedEmoji.current?.scrollIntoView?.({ block: "nearest" });
    }, 0);
    return () => window.clearTimeout(timer);
  }, [open, tab]);

  const upload = async (file: File) => {
    setUploadFailure(null);
    setUploadError(null);
    if (!file.type.startsWith("image/")) {
      setUploadError(t("avatar.upload.notImage"));
      return;
    }
    if (file.size > MAX_AVATAR_BYTES) {
      setUploadError(t("avatar.upload.tooLarge"));
      return;
    }
    setUploading(true);
    try {
      const uploaded = await uploadFile(session.config, file);
      onChange(uploadAvatar(uploaded.id));
    } catch (error) {
      if (error instanceof ApiFailure) setUploadFailure(error);
      else setUploadError(t("avatar.upload.failed"));
    } finally {
      setUploading(false);
    }
  };

  const triggerLabel = value ? t("avatar.change") : t("avatar.add");
  const currentLabel = value ? avatarLabel(value, locale, t("avatar.upload.current")) : t("avatar.preview.none");

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          disabled={disabled}
          aria-label={triggerLabel}
          title={triggerLabel}
          className={cn(
            "group relative grid flex-none place-items-center rounded-[10px] border border-line bg-surface",
            size === "lg" ? "h-12 w-12" : "h-9 w-9",
            shape === "circle" ? "rounded-full" : size === "lg" ? "rounded-xl" : null,
            "transition-colors duration-150 hover:border-sage-300 hover:bg-surface-2",
            "focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-60",
            open ? "border-sage-300 bg-surface-2" : null,
          )}
        >
          <EntityAvatar value={value} name={name} size={size === "lg" ? 44 : 32} fallback={fallback} shape={shape} />
          {value ? null : (
            <span className="absolute -bottom-1 -right-1 grid h-4 w-4 place-items-center rounded-full border border-line-soft bg-surface text-ink-2 shadow-sm transition-colors duration-150 group-hover:text-ink">
              <Plus className="h-2.5 w-2.5" strokeWidth={2.4} aria-hidden="true" />
            </span>
          )}
        </button>
      </PopoverTrigger>

      <PopoverContent align="start" sideOffset={8} collisionPadding={12} className="w-[352px] p-0">
        <div className="flex items-center gap-3 border-b border-line-soft px-3 py-3">
          <EntityAvatar
            value={value}
            name={name}
            size={44}
            fallback={fallback}
            shape={shape}
            className="ring-1 ring-line-soft"
          />
          <div className="min-w-0 flex-1">
            <p className="m-0 truncate text-body font-medium text-ink">{name || t("avatar.preview.unnamed")}</p>
            <p className="m-0 truncate text-tiny text-ink-3">{currentLabel}</p>
          </div>
          {value ? (
            <Button
              size="icon"
              variant="ghost"
              aria-label={t("avatar.reset")}
              title={t("avatar.reset")}
              onClick={() => onChange("")}
            >
              <RotateCcw className="ic" aria-hidden="true" />
            </Button>
          ) : null}
        </div>

        <div className="flex flex-col gap-3 p-3">
          {sources.length > 1 ? (
            <Segmented<AvatarSourceTab>
              value={tab}
              onValueChange={setTab}
              size="sm"
              label={t("avatar.picker.title")}
              className="w-full"
              options={sources.map((source) => ({ value: source, label: t(`avatar.tab.${source}`) }))}
            />
          ) : null}

          {tab === "presets" && sources.includes("presets") ? (
            <div className="flex h-[248px] flex-wrap content-start gap-2 overflow-y-auto overscroll-contain p-1">
              {presets.map((preset) => {
                const selected = parsed.source === "set" && parsed.preset === preset.name;
                const label = presetLabel(preset.name, locale);
                return (
                  <button
                    key={preset.name}
                    type="button"
                    aria-label={label}
                    aria-pressed={selected}
                    title={label}
                    onClick={() => onChange(presetAvatar(preset.name))}
                    className={cn(
                      "group relative grid h-11 w-11 flex-none place-items-center overflow-hidden rounded-[24%]",
                      "transition-shadow duration-150 ease-ease focus-visible:outline-none focus-visible:shadow-ring",
                      selected
                        ? "ring-2 ring-terra ring-offset-1 ring-offset-surface"
                        : "ring-1 ring-line-soft hover:ring-line-2",
                    )}
                  >
                    <img
                      src={`/avatars/${preset.name.split("-")[0]}/${preset.name}.svg`}
                      alt=""
                      loading="lazy"
                      draggable={false}
                      className="h-full w-full object-cover"
                    />
                    {selected ? (
                      <span className="absolute bottom-0.5 right-0.5 grid h-4 w-4 place-items-center rounded-full bg-terra-solid text-white shadow-sm">
                        <Check className="h-2.5 w-2.5" strokeWidth={3} aria-hidden="true" />
                      </span>
                    ) : null}
                  </button>
                );
              })}
            </div>
          ) : null}

          {tab === "icons" && sources.includes("icons") ? (
            <div className="flex h-[248px] flex-wrap content-start gap-2 overflow-y-auto overscroll-contain p-1">
              {AVATAR_ICONS.map((icon) => {
                const selected = parsed.source === "icon" && parsed.icon === icon.name;
                const label = avatarIconLabel(icon.name, locale);
                const Icon = icon.Icon;
                return (
                  <button
                    key={icon.name}
                    type="button"
                    aria-label={label}
                    aria-pressed={selected}
                    title={label}
                    onClick={() => onChange(iconAvatar(icon.name))}
                    className={cn(
                      "grid h-9 w-9 flex-none place-items-center rounded-[10px] text-ink-2",
                      "transition-colors duration-150 hover:bg-surface-2 hover:text-ink",
                      "focus-visible:outline-none focus-visible:shadow-ring",
                      selected ? "bg-surface-2 text-ink ring-2 ring-terra" : "ring-1 ring-transparent",
                    )}
                  >
                    <Icon className="h-[18px] w-[18px]" strokeWidth={1.7} aria-hidden="true" />
                  </button>
                );
              })}
            </div>
          ) : null}

          {tab === "emoji" && sources.includes("emoji") ? (
            <div className="flex flex-col gap-2.5">
              <div className="relative">
                <Search
                  className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4"
                  aria-hidden="true"
                />
                <Input
                  value={emojiQuery}
                  onChange={(event) => {
                    const next = event.target.value;
                    setEmojiQuery(next);
                    // Search spans all groups; scoping to one group would look like no results exist.
                    if (next.trim()) setEmojiGroup("all");
                  }}
                  placeholder={t("avatar.emoji.search")}
                  aria-label={t("avatar.emoji.search")}
                  className="h-8 pl-8 text-small"
                />
              </div>
              <div className="flex flex-wrap gap-1.5">
                {(["all", ...EMOJI_GROUPS] as const).map((group) => {
                  const active = emojiGroup === group;
                  return (
                    <button
                      key={group}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setEmojiGroup(group)}
                      className={cn(
                        "h-[24px] rounded-pill border px-2 text-tiny transition-colors duration-150",
                        active
                          ? "border-brand bg-brand-solid text-on-brand"
                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                      )}
                    >
                      {group === "all" ? t("avatar.emoji.all") : t(`avatar.emoji.group.${group}`)}
                    </button>
                  );
                })}
              </div>
              <div className="h-[176px] overflow-y-auto overscroll-contain p-1">
                {emojiMatches.length > 0 ? (
                  <div className="flex flex-wrap gap-1.5">
                    {emojiMatches.map((entry) => {
                      const selected = parsed.source === "emoji" && parsed.emoji === entry.char;
                      return (
                        <button
                          key={`${entry.group}:${entry.name}`}
                          ref={selected ? selectedEmoji : undefined}
                          type="button"
                          aria-label={entry.label}
                          aria-pressed={selected}
                          title={entry.label}
                          onClick={() => onChange(emojiAvatar(entry.char))}
                          className={cn(
                            "grid h-9 w-9 flex-none place-items-center rounded-[9px] text-[21px] leading-none",
                            "transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
                            selected ? "bg-surface-2 ring-2 ring-terra" : "ring-1 ring-transparent",
                          )}
                        >
                          {entry.char}
                        </button>
                      );
                    })}
                  </div>
                ) : (
                  <p className="m-0 grid h-full place-items-center text-small text-ink-3">{t("avatar.emoji.empty")}</p>
                )}
              </div>
            </div>
          ) : null}

          {tab === "upload" && sources.includes("upload") ? (
            <div className="flex h-[240px] flex-col gap-2.5">
              <div
                className={cn(
                  "flex flex-1 flex-col items-center justify-center gap-2.5 rounded-[12px] border border-dashed px-4 py-6 text-center transition-colors duration-150",
                  dragging ? "border-sage bg-sage-50" : "border-line-2 bg-surface-2",
                )}
                onDragOver={(event) => {
                  event.preventDefault();
                  setDragging(true);
                }}
                onDragLeave={() => setDragging(false)}
                onDrop={(event) => {
                  event.preventDefault();
                  setDragging(false);
                  const file = event.dataTransfer.files?.[0];
                  if (file) void upload(file);
                }}
              >
                <span className="grid h-10 w-10 place-items-center rounded-full bg-surface text-ink-3 shadow-sm">
                  <UploadCloud className="h-4.5 w-4.5" aria-hidden="true" />
                </span>
                <span className="text-body text-ink-2">{t("avatar.upload.drop")}</span>
                <input
                  ref={fileInput}
                  type="file"
                  accept="image/*"
                  className="sr-only"
                  onChange={(event) => {
                    const file = event.target.files?.[0];
                    event.target.value = "";
                    if (file) void upload(file);
                  }}
                />
                <Button size="sm" onClick={() => fileInput.current?.click()} disabled={uploading} aria-busy={uploading}>
                  {uploadingVisible ? <MosaicSpinner size={14} /> : null}
                  {uploading ? t("avatar.upload.uploading") : t("avatar.upload.choose")}
                </Button>
                <span className="text-tiny text-ink-4">{t("avatar.upload.hint")}</span>
              </div>
              {uploadError ? <p className="m-0 text-small text-warn">{uploadError}</p> : null}
              {uploadFailure ? <ErrorNotice failure={uploadFailure} /> : null}
            </div>
          ) : null}
        </div>
      </PopoverContent>
    </Popover>
  );
}
