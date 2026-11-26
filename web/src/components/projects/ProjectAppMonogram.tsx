import { projectColor } from "@/lib/projectColor";
import { cn } from "@/lib/cn";

/**
 * Two-character mark for an app, used where app rows would otherwise repeat
 * the same generic icon. CJK names keep their first two characters; Latin
 * names use the initials of their first two words.
 */
export function appMonogram(name: string): string {
  const value = name.trim();
  if (!value) return "?";
  if (/[\u3400-\u9fff]/.test(value[0] ?? "")) return value.slice(0, 2);
  const words = value.split(/[\s._-]+/).filter(Boolean);
  if (words.length >= 2) return `${words[0]?.[0] ?? ""}${words[1]?.[0] ?? ""}`.toUpperCase();
  return value.slice(0, 2).toUpperCase();
}

/** Small app tile: a stable colour from the app id and the name's monogram. */
export function ProjectAppMonogram({
  id,
  name,
  size = 28,
  className,
}: {
  id: string;
  name: string;
  size?: number;
  className?: string;
}) {
  return (
    <span
      aria-hidden="true"
      className={cn("grid flex-none place-items-center font-semibold leading-none text-white", className)}
      style={{
        width: size,
        height: size,
        borderRadius: Math.round(size * 0.28),
        background: projectColor(id),
        fontSize: Math.max(9, Math.round(size * 0.36)),
      }}
    >
      {appMonogram(name)}
    </span>
  );
}
