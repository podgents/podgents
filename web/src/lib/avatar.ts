/**
 * Frontend encode/decode for avatar values (server rules: `server/internal/avatar`).
 *
 * Five forms, matching the backend:
 *   empty string             unset (falls back to each object's existing identifier)
 *   `set:<family>:<preset>`  built-in preset (`web/public/avatars`, 32 each for agent/group/project)
 *   `icon:<name>`            shadcn icon (lucide, see `avatarIcons.ts`)
 *   `emoji:<grapheme>`       a single emoji
 *   `upload:<file_id>`       an image from the space file library
 *
 * Presets and icons are **shared**: agents, groups, projects and apps pick from the same pool;
 * the family in a value only indicates which asset directory it belongs to, not which object
 * types may use it.
 *
 * This module only parses and encodes for display; invalid values are treated as "unset",
 * server validation is not duplicated, and one bad value cannot break list rendering.
 */

import { AVATAR_PRESETS_POOL, type AvatarPreset } from "./avatarPresets";
import { avatarIcon, avatarIconLabel } from "./avatarIcons";

type AvatarSource = "none" | "set" | "icon" | "emoji" | "upload";

interface ParsedAvatar {
  source: AvatarSource;
  /** Preset name (e.g. agent-03-glasses-sky); present when source=set. */
  preset?: string;
  /** lucide icon name (e.g. rocket); present when source=icon. */
  icon?: string;
  /** Emoji grapheme; present when source=emoji. */
  emoji?: string;
  /** File ID; present when source=upload. */
  fileId?: string;
}

const PRESET_PATTERN = /^(agent|group|project)-[0-9]{2}-[a-z0-9-]+$/;
const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const EMPTY: ParsedAvatar = { source: "none" };

export function parseAvatar(value?: string | null): ParsedAvatar {
  const raw = (value ?? "").trim();
  if (!raw) return EMPTY;
  const separator = raw.indexOf(":");
  if (separator <= 0 || separator === raw.length - 1) return EMPTY;
  const scheme = raw.slice(0, separator).toLowerCase();
  const rest = raw.slice(separator + 1);

  if (scheme === "set") {
    const [family = "", ...nameParts] = rest.split(":");
    const name = nameParts.join(":");
    if (!PRESET_PATTERN.test(name) || !name.startsWith(`${family}-`)) return EMPTY;
    const known = AVATAR_PRESETS_POOL.some((preset) => preset.name === name);
    return known ? { source: "set", preset: name } : EMPTY;
  }
  if (scheme === "icon") {
    return avatarIcon(rest) ? { source: "icon", icon: rest } : EMPTY;
  }
  if (scheme === "emoji") {
    return isValidEmoji(rest) ? { source: "emoji", emoji: rest } : EMPTY;
  }
  if (scheme === "upload") {
    return UUID_PATTERN.test(rest) ? { source: "upload", fileId: rest.toLowerCase() } : EMPTY;
  }
  return EMPTY;
}

/** A single emoji: no whitespace/control chars, at least one symbol code point, at most 32 UTF-8 bytes. */
export function isValidEmoji(value: string): boolean {
  const emoji = value.trim();
  if (!emoji || emoji !== value) return false;
  if (new TextEncoder().encode(emoji).length > 32) return false;
  let hasSymbol = false;
  for (const char of emoji) {
    const code = char.codePointAt(0) ?? 0;
    if (/\s/.test(char) || code < 0x20) return false;
    if (code >= 0x2000) {
      hasSymbol = true;
      continue;
    }
    // Keycap sequences (1️⃣) allow ASCII digits, #, * and the variation selector.
    if (code >= 0x80 || code === 0x23 || code === 0x2a || (code >= 0x30 && code <= 0x39)) continue;
    return false;
  }
  return hasSymbol;
}

export function presetAvatar(preset: string): string {
  return `set:${preset.split("-")[0]}:${preset}`;
}

export function iconAvatar(icon: string): string {
  return `icon:${icon}`;
}

export function emojiAvatar(emoji: string): string {
  return `emoji:${emoji}`;
}

export function uploadAvatar(fileId: string): string {
  return `upload:${fileId}`;
}

/** Static asset URL for a preset; assets ship with the web build and need no auth. */
export function presetSrc(preset: string): string {
  const family = preset.split("-")[0];
  return `/avatars/${family}/${preset}.svg`;
}

/** Shared preset pool: every preset shown in the picker. */
export function avatarPresets(): readonly AvatarPreset[] {
  return AVATAR_PRESETS_POOL;
}

/** Chinese UI uses the Chinese preset name, English UI the English one; both come from the preset pack README. */
export function presetLabel(preset: string, locale: string): string {
  const found = AVATAR_PRESETS_POOL.find((item) => item.name === preset);
  if (!found) return preset;
  return locale.startsWith("zh") ? found.label : found.labelEn;
}

/** Human-readable label for an avatar value: preset name, icon name, emoji, or "uploaded image". */
export function avatarLabel(value: string | null | undefined, locale: string, uploadedLabel: string): string {
  const parsed = parseAvatar(value);
  switch (parsed.source) {
    case "set":
      return presetLabel(parsed.preset ?? "", locale);
    case "icon":
      return avatarIconLabel(parsed.icon ?? "", locale);
    case "emoji":
      return parsed.emoji ?? "";
    case "upload":
      return uploadedLabel;
    default:
      return "";
  }
}
