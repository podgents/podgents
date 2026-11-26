import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar"
import { parseAvatar, presetSrc } from "@/lib/avatar"
import { avatarIcon } from "@/lib/avatarIcons"
import { cn } from "@/lib/cn"

export interface UserAvatarProps {
  name: string
  /** Account avatar value (`server/internal/avatar`); unset or invalid falls back to the initial. */
  avatar?: string | null
  /** Plate color for the initial fallback; unset uses the neutral surface plate. */
  color?: string
  size?: number
  className?: string
}

/**
 * Initial plate, also used alone as the picker's preview: the neutral surface keeps the
 * avatar quiet in lists, and an account color only tints the letter itself.
 */
export function UserInitial({ name, color, size = 32 }: { name: string; color?: string; size?: number }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid h-full w-full place-items-center rounded-full font-semibold leading-none",
        color ? "text-white" : "bg-surface-3 text-ink-2",
      )}
      style={{ background: color, fontSize: Math.max(11, Math.round(size * 0.46)) }}
    >
      {name.trim().slice(0, 1) || "?"}
    </span>
  )
}

/**
 * Human avatar built on the shadcn Avatar: a preset renders as the image, icons and emoji
 * render in the fallback slot (they are not images), and everything else falls back to the
 * first letter of the name. Humans stay circular; only agents use rounded squares.
 *
 * Icons and emoji carry their own colors, so they sit on the neutral surface instead of the
 * account plate.
 */
export function UserAvatar({ name, avatar, color, size = 32, className }: UserAvatarProps) {
  const parsed = parseAvatar(avatar)
  const icon = parsed.source === "icon" ? avatarIcon(parsed.icon ?? "") : undefined
  const Icon = icon?.Icon
  const emoji = parsed.source === "emoji" ? parsed.emoji : undefined
  const glyph = Boolean(Icon) || Boolean(emoji)

  return (
    <Avatar
      className={cn("flex-none font-semibold leading-none", className)}
      style={{ width: size, height: size }}
      title={name}
    >
      {parsed.source === "set" && parsed.preset ? (
        <AvatarImage src={presetSrc(parsed.preset)} alt="" draggable={false} />
      ) : null}
      <AvatarFallback className={cn("leading-none", glyph ? "bg-surface-3 text-ink-2" : null)}>
        {Icon ? (
          <Icon
            aria-hidden="true"
            strokeWidth={1.7}
            style={{ width: Math.round(size * 0.54), height: Math.round(size * 0.54) }}
          />
        ) : emoji ? (
          <span aria-hidden="true" style={{ fontSize: Math.max(12, Math.round(size * 0.56)), lineHeight: 1 }}>
            {emoji}
          </span>
        ) : (
          <UserInitial name={name} color={color} size={size} />
        )}
      </AvatarFallback>
    </Avatar>
  )
}
