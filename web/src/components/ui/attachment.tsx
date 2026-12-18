import type { ComponentProps } from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

const attachmentVariants = /*#__PURE__*/ cva("group/attachment relative flex w-fit max-w-full min-w-0 shrink-0 flex-wrap rounded-lg border text-card-foreground transition-colors has-[>a,>button]:hover:bg-surface-2 data-[state=error]:border-err-line data-[state=idle]:border-dashed", {
  variants: {
    size: {
      default: "gap-2 text-small has-[[data-slot=attachment-content]]:px-2.5 has-[[data-slot=attachment-content]]:py-2 has-[[data-slot=attachment-media]]:p-2",
      sm: "gap-2.5 text-tiny has-[[data-slot=attachment-content]]:px-2 has-[[data-slot=attachment-content]]:py-1.5 has-[[data-slot=attachment-media]]:p-1.5",
      xs: "gap-1.5 rounded-md text-tiny has-[[data-slot=attachment-content]]:px-1.5 has-[[data-slot=attachment-content]]:py-1 has-[[data-slot=attachment-media]]:p-1",
    },
    orientation: { horizontal: "min-w-40 items-center", vertical: "w-24 flex-col has-[[data-slot=attachment-content]]:w-30" },
  },
  defaultVariants: { size: "default", orientation: "horizontal" },
})
const mediaVariants = /*#__PURE__*/ cva("relative flex aspect-square w-10 shrink-0 items-center justify-center overflow-hidden rounded-md bg-surface-3 text-ink-3 group-data-[orientation=vertical]/attachment:w-full group-data-[size=sm]/attachment:w-8 group-data-[size=xs]/attachment:w-7 group-data-[state=error]/attachment:bg-err-bg group-data-[state=error]/attachment:text-err [&_svg]:pointer-events-none [&_svg]:size-4 group-data-[orientation=vertical]/attachment:[&_svg]:size-6 group-data-[size=xs]/attachment:[&_svg]:size-3.5", {
  variants: { variant: { icon: "", image: "bg-sunken opacity-70 group-data-[state=done]/attachment:opacity-100 group-data-[state=idle]/attachment:opacity-100 [&_img]:size-full [&_img]:object-cover" } },
  defaultVariants: { variant: "icon" },
})
export const Attachment = ({ className, state = "done", size = "default", orientation = "horizontal", ...props }: ComponentProps<"div"> & VariantProps<typeof attachmentVariants> & { state?: "idle" | "uploading" | "processing" | "error" | "done" }) => (
  <div data-slot="attachment" data-state={state} data-size={size} data-orientation={orientation} className={cn(attachmentVariants({ size, orientation }), className)} {...props} />
)
export const AttachmentMedia = ({ className, variant = "icon", ...props }: ComponentProps<"div"> & VariantProps<typeof mediaVariants>) => (
  <div data-slot="attachment-media" data-variant={variant} className={cn(mediaVariants({ variant }), className)} {...props} />
)
export const AttachmentContent = /*#__PURE__*/ styled("div", "min-w-0 max-w-full flex-1 leading-tight group-data-[orientation=vertical]/attachment:px-1", { "data-slot": "attachment-content" }, "AttachmentContent")
export const AttachmentTitle = /*#__PURE__*/ styled("span", "block max-w-full min-w-0 truncate text-small font-semibold text-ink group-data-[state=uploading]/attachment:animate-shimmer group-data-[state=processing]/attachment:animate-shimmer", { "data-slot": "attachment-title" }, "AttachmentTitle")
export const AttachmentDescription = /*#__PURE__*/ styled("span", "mt-0.5 block max-w-full min-w-0 truncate text-tiny text-ink-3 group-data-[state=error]/attachment:text-err", { "data-slot": "attachment-description" }, "AttachmentDescription")
export const AttachmentActions = /*#__PURE__*/ styled("div", "relative z-20 flex shrink-0 items-center gap-1 group-data-[orientation=vertical]/attachment:absolute group-data-[orientation=vertical]/attachment:end-1.5 group-data-[orientation=vertical]/attachment:top-1.5", { "data-slot": "attachment-actions" }, "AttachmentActions")
export const AttachmentAction = /*#__PURE__*/ styled(Button, "", { "data-slot": "attachment-action", variant: "ghost", size: "icon-xs" }, "AttachmentAction")
export const AttachmentTrigger = /*#__PURE__*/ styled("button", "absolute inset-0 z-10 cursor-pointer outline-none focus-visible:shadow-ring", { "data-slot": "attachment-trigger", type: "button" }, "AttachmentTrigger")
export const AttachmentGroup = /*#__PURE__*/ styled("div", "flex min-w-0 snap-x snap-mandatory items-start gap-2 overflow-x-auto overscroll-x-contain py-1 [&>[data-slot=attachment]]:flex-none [&>[data-slot=attachment]]:snap-start", { "data-slot": "attachment-group" }, "AttachmentGroup")
