import { Folder, Users } from "lucide-react";

import { projectColor } from "@/lib/projectColor";
import { cn } from "@/lib/cn";

/**
 * Default marks used when no avatar is set: a members icon for groups, and a folder
 * over a stable color derived from the id for projects.
 */

export function GroupMark({ size = 40, className }: { size?: number; className?: string }) {
  return (
    <span
      className={cn("grid flex-none place-items-center rounded-[30%] bg-surface-3 text-ink-2", className)}
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <Users style={{ width: size * 0.5, height: size * 0.5 }} strokeWidth={1.8} />
    </span>
  );
}

export function ProjectMark({
  id,
  size = 40,
  className,
}: {
  id: string;
  size?: number;
  className?: string;
}) {
  return (
    <span
      className={cn("grid flex-none place-items-center text-white", className)}
      style={{
        width: size,
        height: size,
        borderRadius: size >= 44 ? 14 : 12,
        background: projectColor(id),
      }}
      aria-hidden="true"
    >
      <Folder style={{ width: size * 0.5, height: size * 0.5 }} strokeWidth={1.8} />
    </span>
  );
}
