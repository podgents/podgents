import { AVATAR_PRESETS_POOL, type AvatarPreset } from "./avatarPresets";
import { avatarIcon, avatarIconLabel } from "./avatarIcons";

interface ParsedAvatar { source: "none" | "set" | "icon" | "emoji" | "upload"; preset?: string; icon?: string; emoji?: string; fileId?: string }
const PRESET_RE = /^(agent|group|project)-[0-9]{2}-[a-z0-9-]+$/, UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const EMPTY: ParsedAvatar = { source: "none" };
const PRESET_MAP = new Map(AVATAR_PRESETS_POOL.map((p) => [p.name, p]));
const textEncoder = new TextEncoder();

export function parseAvatar(value?: string | null): ParsedAvatar {
  const raw = (value ?? "").trim(), sep = raw.indexOf(":");
  if (sep <= 0 || sep === raw.length - 1) return EMPTY;
  const scheme = raw.slice(0, sep).toLowerCase(), rest = raw.slice(sep + 1);
  if (scheme === "set") {
    const [family = "", ...parts] = rest.split(":"), name = parts.join(":");
    return PRESET_RE.test(name) && name.startsWith(`${family}-`) && PRESET_MAP.has(name) ? { source: "set", preset: name } : EMPTY;
  }
  if (scheme === "icon") return avatarIcon(rest) ? { source: "icon", icon: rest } : EMPTY;
  if (scheme === "emoji") return isValidEmoji(rest) ? { source: "emoji", emoji: rest } : EMPTY;
  return scheme === "upload" && UUID_RE.test(rest) ? { source: "upload", fileId: rest.toLowerCase() } : EMPTY;
}

export function isValidEmoji(value: string): boolean {
  const emoji = value.trim();
  if (!emoji || emoji !== value || textEncoder.encode(emoji).length > 32) return false;
  let hasSymbol = false;
  for (const ch of emoji) {
    const c = ch.codePointAt(0) ?? 0;
    if (/\s/.test(ch) || c < 0x20) return false;
    if (c >= 0x2000) { hasSymbol = true; continue; }
    if (c < 0x80 && c !== 0x23 && c !== 0x2a && (c < 0x30 || c > 0x39)) return false;
  }
  return hasSymbol;
}

export const presetAvatar = (p: string) => `set:${p.split("-")[0]}:${p}`;
export const iconAvatar = (icon: string) => `icon:${icon}`;
export const emojiAvatar = (emoji: string) => `emoji:${emoji}`;
export const uploadAvatar = (fileId: string) => `upload:${fileId}`;
export const presetSrc = (p: string) => `/avatars/${p.split("-")[0]}/${p}.svg`;
export const avatarPresets = (): readonly AvatarPreset[] => AVATAR_PRESETS_POOL;
export const presetLabel = (preset: string, locale: string) => { const f = PRESET_MAP.get(preset); return !f ? preset : locale.startsWith("zh") ? f.label : f.labelEn; };
export function avatarLabel(value: string | null | undefined, locale: string, uploadedLabel: string): string {
  const p = parseAvatar(value);
  return p.source === "set" ? presetLabel(p.preset ?? "", locale) : p.source === "icon" ? avatarIconLabel(p.icon ?? "", locale)
    : p.source === "emoji" ? (p.emoji ?? "") : p.source === "upload" ? uploadedLabel : "";
}
