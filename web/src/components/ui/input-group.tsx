import type { ComponentProps } from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const InputGroup = /*#__PURE__*/ styled("div", "group/input-group relative flex h-9 w-full min-w-0 items-center rounded-[10px] border border-line-2 bg-surface transition-colors focus-within:border-brand-400 has-[[data-slot=input-group-control]:focus-visible]:border-brand-400 has-[[data-slot][aria-invalid=true]]:border-err has-[>[data-align=block-end]]:h-auto has-[>[data-align=block-end]]:flex-col has-[>[data-align=block-start]]:h-auto has-[>[data-align=block-start]]:flex-col has-[>textarea]:h-auto disabled:opacity-60", { "data-slot": "input-group", role: "group" }, "InputGroup")
export const InputGroupText = /*#__PURE__*/ styled("span", "flex items-center gap-2 text-tiny text-ink-4 [&_svg]:pointer-events-none [&_svg]:size-4", undefined, "InputGroupText")
export const InputGroupInput = /*#__PURE__*/ styled(Input, "min-w-0 flex-1 rounded-none border-0 bg-transparent px-2 shadow-none focus-visible:!shadow-none", { "data-slot": "input-group-control" }, "InputGroupInput")
export const InputGroupTextarea = /*#__PURE__*/ styled(Textarea, "min-w-0 flex-1 resize-none rounded-none border-0 bg-transparent px-3.5 py-3 shadow-none focus-visible:!shadow-none", { "data-slot": "input-group-control" }, "InputGroupTextarea")

const addonVariants = /*#__PURE__*/ cva("flex h-auto select-none items-center gap-1 py-1.5 text-small text-ink-3 group-data-[disabled=true]/input-group:opacity-50 [&>kbd]:rounded-xs [&_svg]:size-4", {
  variants: { align: { "inline-start": "order-first shrink-0 pl-2", "inline-end": "order-last shrink-0 pr-2", "block-start": "order-first w-full flex-wrap justify-start px-2.5 pt-2", "block-end": "order-last w-full flex-wrap justify-start px-2.5 pb-2" } },
  defaultVariants: { align: "inline-start" },
})
const groupBtnVariants = /*#__PURE__*/ cva("flex items-center gap-2 shadow-none", {
  variants: { size: { xs: "h-6 gap-1 rounded-xs px-1.5 [&_svg]:size-3.5", sm: "", "icon-xs": "size-7 rounded-xs p-0 desk:size-6", "icon-sm": "size-8 rounded-xs p-0 desk:size-7" } },
  defaultVariants: { size: "xs" },
})
export const InputGroupAddon = ({ className, align = "inline-start", onClick, ...props }: ComponentProps<"div"> & VariantProps<typeof addonVariants>) => (
  <div role="group" data-slot="input-group-addon" data-align={align} className={cn(addonVariants({ align }), className)} onClick={(e) => { onClick?.(e); if (!(e.target as HTMLElement).closest("button")) e.currentTarget.parentElement?.querySelector<HTMLElement>("textarea, input")?.focus() }} {...props} />
)
export const InputGroupButton = ({ className, type = "button", variant = "ghost", size = "xs", ...props }: Omit<ComponentProps<typeof Button>, "size"> & VariantProps<typeof groupBtnVariants>) => (
  <Button type={type} data-size={size} variant={variant} className={cn(groupBtnVariants({ size }), className)} {...props} />
)
