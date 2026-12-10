import { Hash, Mail, MessageCircle, MessageSquare, Plug, Send, Webhook } from "lucide-react";

import { cn } from "@/lib/cn";

/**
 * Compact brand mark for each external messaging provider.
 * Uses clean vector silhouettes aligned with PodGents' calm surface palette.
 */
export function ProviderMark({
  provider,
  size = "md",
  className,
}: {
  provider: string;
  size?: "sm" | "md" | "lg";
  className?: string;
}) {
  const box =
    size === "sm"
      ? "size-6 rounded-[6px]"
      : size === "lg"
        ? "size-10 rounded-[12px]"
        : "size-8 rounded-[9px]";
  const icon = size === "sm" ? "size-3.5" : size === "lg" ? "size-5" : "size-4";

  switch (provider.toLowerCase()) {
    case "feishu":
    case "lark":
      return (
        <span
          className={cn(
            "grid flex-none place-items-center bg-[#E6F4FF] text-[#3370FF] dark:bg-[#13294B] dark:text-[#5B9BFF]",
            box,
            className,
          )}
          aria-hidden="true"
        >
          <svg viewBox="0 0 24 24" className={icon} fill="none">
            <path
              d="M4.2 5.4c2.8 1.2 6.9 3.6 9.9 6.6-2.9.6-5.5 1.8-7.4 3.5L4.2 5.4Z"
              fill="#00D6B9"
            />
            <path
              d="M6.7 15.5c2.2-1.8 5.2-3 8.5-3.4l4.6-2.1c-1.8 5.2-6 8.8-12 9.4l-1.1-3.9Z"
              fill="#3370FF"
            />
            <path
              d="M11.6 10.6c2.7-1.4 5.5-2.1 8.2-2.2l-3.7 3.7c-1.5-.6-3-1.1-4.5-1.5Z"
              fill="#1456F0"
            />
          </svg>
        </span>
      );
    case "slack":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <Hash className={icon} />
        </span>
      );
    case "wecom":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <MessageSquare className={icon} />
        </span>
      );
    case "dingtalk":
    case "telegram":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <Send className={icon} />
        </span>
      );
    case "discord":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <MessageCircle className={icon} />
        </span>
      );
    case "webhook":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <Webhook className={icon} />
        </span>
      );
    case "email":
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <Mail className={icon} />
        </span>
      );
    default:
      return (
        <span className={cn("grid flex-none place-items-center bg-surface-3 text-ink-2", box, className)} aria-hidden="true">
          <Plug className={icon} />
        </span>
      );
  }
}
