import { CircleCheck, CircleDashed, CircleDot, CircleSlash, CircleX } from "lucide-react";

import { useI18n } from "@/lib/i18n";
import type { TopicStatus } from "@/lib/catalog";
import { cn } from "@/lib/cn";

/**
 * Topic status icon. Status is conveyed by shape and title as well as color,
 * so it stays readable in dark mode and with reduced motion.
 */
export function TopicStatusIcon({ status, className }: { status: TopicStatus; className?: string }) {
  const { t } = useI18n();
  const label = t(`topic.status.${status}`);
  const Icon =
    status === "done"
      ? CircleCheck
      : status === "cancelled"
        ? CircleX
        : status === "awaiting_feedback"
          ? CircleSlash
          : status === "in_progress"
            ? CircleDot
            : CircleDashed;
  const tone =
    status === "done"
      ? "text-ok"
      : status === "cancelled"
        ? "text-ink-4"
        : status === "awaiting_feedback"
          ? "text-amber"
          : status === "in_progress"
            ? "text-terra"
            : "text-ink-4";

  return (
    <span title={label} className={cn("inline-flex flex-none", tone, className)}>
      <Icon className="h-3.5 w-3.5" aria-hidden="true" />
      <span className="sr-only">{label}</span>
    </span>
  );
}
