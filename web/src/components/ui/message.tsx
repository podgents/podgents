import type { ComponentProps } from "react"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const MessageGroup = /*#__PURE__*/ styled("div", "flex min-w-0 flex-col gap-2", { "data-slot": "message-group" }, "MessageGroup")
export const MessageAvatar = /*#__PURE__*/ styled("div", "flex w-7 shrink-0 items-start justify-center self-start pt-0.5", { "data-slot": "message-avatar" }, "MessageAvatar")
export const MessageContent = /*#__PURE__*/ styled("div", "flex w-full min-w-0 flex-col gap-1.5 break-words group-data-[align=end]/message:items-end", { "data-slot": "message-content" }, "MessageContent")
export const MessageHeader = /*#__PURE__*/ styled("div", "flex max-w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-tiny text-ink-3 group-data-[align=end]/message:justify-end", { "data-slot": "message-header" }, "MessageHeader")
export const MessageFooter = /*#__PURE__*/ styled("div", "flex max-w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-tiny text-ink-4 group-data-[align=end]/message:justify-end", { "data-slot": "message-footer" }, "MessageFooter")

export const Message = ({ className, align = "start", ...props }: ComponentProps<"div"> & { align?: "start" | "end" }) => (
  <div data-slot="message" data-align={align} className={cn("group/message relative flex w-full min-w-0 gap-2 px-3 py-3 text-base desk:gap-3 desk:px-6 data-[align=end]:flex-row-reverse", className)} {...props} />
)

const CARD_CLS = {
  agent: "w-full max-w-full border-0 bg-transparent px-0 py-0",
  mine: "w-fit max-w-[min(560px,92%)] rounded-[18px] rounded-br-[6px] border border-line-soft bg-sage-50 px-3.5 py-2.5 leading-[1.65] desk:max-w-[min(560px,84%)] desk:px-4",
  user: "w-fit max-w-[min(640px,100%)] rounded-[18px] rounded-tl-[6px] border border-line-soft bg-surface-2 px-3.5 py-2.5 leading-[1.65] desk:px-4",
} as const

export const MessageCard = ({ variant = "agent", className, ...props }: ComponentProps<"div"> & { variant?: keyof typeof CARD_CLS }) => (
  <div data-slot="message-card" data-variant={variant} className={cn("msg-card min-w-0 [overflow-wrap:anywhere] text-[14.5px] leading-[1.72] transition-colors duration-150", CARD_CLS[variant], className)} {...props} />
)
