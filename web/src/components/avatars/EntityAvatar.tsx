import { useEffect, useState, type CSSProperties, type ReactNode } from "react";

import { parseAvatar, presetSrc } from "@/lib/avatar";
import { avatarIcon } from "@/lib/avatarIcons";
import { cn } from "@/lib/cn";
import { fileContentUrl } from "@/lib/files";
import { useOptionalSession } from "@/lib/session";

/**
 * Entity avatar (agent / group / project / app).
 *
 * Renders the four configurable sources from real data:
 * - preset: SVG shipped with the web build, loaded by preset name;
 * - shadcn icon: lucide icon centered on a tinted plate, scaled with size;
 * - emoji: single glyph centered on a tinted plate;
 * - uploaded image: workspace files require auth, so the blob URL is fetched once by file id and cached.
 *
 * Falls back to the caller-provided fallback (Gent, icon, etc.) when unset, invalid, or unfetchable;
 * never renders blank and never fabricates an asset.
 */
export interface EntityAvatarProps {
  value?: string | null;
  name: string;
  size?: number;
  /** Fallback shown when no avatar is set or available. */
  fallback: ReactNode;
  shape?: "rounded" | "circle";
  /** Disable the native title tooltip when a wrapping avatar container already supplies one. */
  showTitle?: boolean;
  className?: string;
}

export function EntityAvatar({
  value,
  name,
  size = 40,
  fallback,
  shape = "rounded",
  showTitle = true,
  className,
}: EntityAvatarProps) {
  const session = useOptionalSession();
  const parsed = parseAvatar(value);
  const [uploaded, setUploaded] = useState<string | null>(null);
  const [broken, setBroken] = useState(false);

  const config = session?.config;
  useEffect(() => {
    setBroken(false);
    if (parsed.source !== "upload" || !parsed.fileId || !config) {
      setUploaded(null);
      return;
    }
    let active = true;
    fileContentUrl(config, parsed.fileId).then((url) => {
      if (active) setUploaded(url);
    });
    return () => {
      active = false;
    };
  }, [parsed.source, parsed.fileId, config?.workspaceId, config?.token, config?.baseUrl]);

  const radius = shape === "circle" ? "50%" : "30%";
  const frame: CSSProperties = { width: size, height: size, borderRadius: radius };

  const icon = parsed.source === "icon" ? avatarIcon(parsed.icon ?? "") : undefined;

  let content: ReactNode = fallback;
  if (!broken && parsed.source === "set" && parsed.preset) {
    content = (
      <img
        src={presetSrc(parsed.preset)}
        alt=""
        aria-hidden="true"
        draggable={false}
        className="h-full w-full object-cover"
        onError={() => setBroken(true)}
      />
    );
  } else if (icon) {
    const Icon = icon.Icon;
    content = (
      <Icon
        aria-hidden="true"
        strokeWidth={1.7}
        style={{ width: Math.round(size * 0.54), height: Math.round(size * 0.54) }}
      />
    );
  } else if (!broken && parsed.source === "emoji" && parsed.emoji) {
    content = (
      <span aria-hidden="true" style={{ fontSize: Math.max(12, Math.round(size * 0.56)), lineHeight: 1 }}>
        {parsed.emoji}
      </span>
    );
  } else if (!broken && parsed.source === "upload" && uploaded) {
    content = (
      <img
        src={uploaded}
        alt=""
        aria-hidden="true"
        draggable={false}
        className="h-full w-full object-cover"
        onError={() => setBroken(true)}
      />
    );
  }

  const tinted = icon !== undefined || parsed.source === "emoji";

  return (
    <span
      className={cn(
        "relative inline-grid flex-none place-items-center overflow-hidden",
        tinted ? "bg-surface-3 text-ink-2" : null,
        className,
      )}
      style={frame}
      title={showTitle ? name : undefined}
      data-avatar-source={parsed.source}
    >
      {content}
    </span>
  );
}


