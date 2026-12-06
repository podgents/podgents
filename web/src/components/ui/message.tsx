import * as React from "react"

import { cn } from "@/lib/cn"

/**
 * Message row primitives for the conversation stream.
 *
 * Agent replies flow borderless directly on the conversation canvas for editorial
 * readability, while human messages sit inside subtle flat tonal surfaces so turns
 * separate cleanly without shadows or heavy borders.
 */
function MessageGroup({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="message-group" className={cn("flex min-w-0 flex-col gap-2", className)} {...props} />
}

function Message({
  className,
  align = "start",
  ...props
}: React.ComponentProps<"div"> & { align?: "start" | "end" }) {
  return (
    <div
      data-slot="message"
      data-align={align}
      className={cn(
        "group/message relative flex w-full min-w-0 gap-2 px-3 py-3 text-base desk:gap-3 desk:px-6",
        "data-[align=end]:flex-row-reverse",
        className,
      )}
      {...props}
    />
  )
}

function MessageAvatar({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="message-avatar"
      className={cn("flex w-7 shrink-0 items-start justify-center self-start pt-0.5", className)}
      {...props}
    />
  )
}

function MessageContent({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="message-content"
      className={cn(
        "flex w-full min-w-0 flex-col gap-1.5 break-words",
        "group-data-[align=end]/message:items-end",
        className,
      )}
      {...props}
    />
  )
}

function MessageHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="message-header"
      className={cn(
        "flex max-w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-tiny text-ink-3",
        "group-data-[align=end]/message:justify-end",
        className,
      )}
      {...props}
    />
  )
}

function MessageFooter({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="message-footer"
      className={cn(
        "flex max-w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-tiny text-ink-4",
        "group-data-[align=end]/message:justify-end",
        className,
      )}
      {...props}
    />
  )
}

/**
 * Message body container.
 *
 * - `agent`: borderless prose directly on the canvas (Claude/Codex/Gemini style).
 * - `user`: subtle flat tonal surface for other human participants.
 * - `mine`: right-aligned flat tonal surface for the current user.
 */
function MessageCard({
  variant = "agent",
  className,
  ...props
}: React.ComponentProps<"div"> & { variant?: "agent" | "user" | "mine" }) {
  return (
    <div
      data-slot="message-card"
      data-variant={variant}
      className={cn(
        "msg-card min-w-0 [overflow-wrap:anywhere] text-[14.5px] leading-[1.72] transition-colors duration-150",
        variant === "agent"
          ? "w-full max-w-full border-0 bg-transparent px-0 py-0"
          : variant === "mine"
            ? "w-fit max-w-[min(560px,92%)] rounded-[18px] rounded-br-[6px] border border-line-soft bg-sage-50 px-3.5 py-2.5 leading-[1.65] desk:max-w-[min(560px,84%)] desk:px-4"
            : "w-fit max-w-[min(640px,100%)] rounded-[18px] rounded-tl-[6px] border border-line-soft bg-surface-2 px-3.5 py-2.5 leading-[1.65] desk:px-4",
        className,
      )}
      {...props}
    />
  )
}

export { MessageGroup, Message, MessageAvatar, MessageContent, MessageHeader, MessageFooter, MessageCard }
