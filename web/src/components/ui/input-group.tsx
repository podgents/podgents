import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { cn } from "@/lib/cn"

/**
 * Input group (shadcn InputGroup).
 *
 * The input area is a single unit: body, toolbar, and send button share one card.
 * The focus indicator is drawn only on the outer frame (`focus-within`); the
 * input elements no longer draw a second outline of their own.
 */
function InputGroup({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="input-group"
      role="group"
      className={cn(
        "group/input-group relative flex h-9 w-full min-w-0 items-center rounded-[10px] border border-line-2 bg-surface transition-colors",
        "focus-within:border-brand-400",
        "has-[[data-slot=input-group-control]:focus-visible]:border-brand-400",
        "has-[[data-slot][aria-invalid=true]]:border-err",
        "has-[>[data-align=block-end]]:h-auto has-[>[data-align=block-end]]:flex-col",
        "has-[>[data-align=block-start]]:h-auto has-[>[data-align=block-start]]:flex-col",
        "has-[>textarea]:h-auto",
        "disabled:opacity-60",
        className,
      )}
      {...props}
    />
  )
}

const inputGroupAddonVariants = cva(
  "flex h-auto items-center gap-1 py-1.5 text-small text-ink-3 select-none group-data-[disabled=true]/input-group:opacity-50 [&>kbd]:rounded-xs [&_svg]:size-4",
  {
    variants: {
      align: {
        "inline-start": "order-first shrink-0 pl-2",
        "inline-end": "order-last shrink-0 pr-2",
        "block-start": "order-first w-full flex-wrap justify-start px-2.5 pt-2",
        "block-end": "order-last w-full flex-wrap justify-start px-2.5 pb-2",
      },
    },
    defaultVariants: { align: "inline-start" },
  },
)

function InputGroupAddon({
  className,
  align = "inline-start",
  onClick,
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof inputGroupAddonVariants>) {
  return (
    <div
      role="group"
      data-slot="input-group-addon"
      data-align={align}
      className={cn(inputGroupAddonVariants({ align }), className)}
      onClick={(event) => {
        onClick?.(event)
        if ((event.target as HTMLElement).closest("button")) return
        const control = event.currentTarget.parentElement?.querySelector<HTMLElement>("textarea, input")
        control?.focus()
      }}
      {...props}
    />
  )
}

const inputGroupButtonVariants = cva("flex items-center gap-2 shadow-none", {
  variants: {
    size: {
      xs: "h-6 gap-1 rounded-xs px-1.5 [&_svg]:size-3.5",
      sm: "",
      "icon-xs": "size-7 rounded-xs p-0 desk:size-6",
      "icon-sm": "size-8 rounded-xs p-0 desk:size-7",
    },
  },
  defaultVariants: { size: "xs" },
})

function InputGroupButton({
  className,
  type = "button",
  variant = "ghost",
  size = "xs",
  ...props
}: Omit<React.ComponentProps<typeof Button>, "size"> & VariantProps<typeof inputGroupButtonVariants>) {
  return (
    <Button
      type={type}
      data-size={size}
      variant={variant}
      className={cn(inputGroupButtonVariants({ size }), className)}
      {...props}
    />
  )
}

function InputGroupText({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      className={cn("flex items-center gap-2 text-tiny text-ink-4 [&_svg]:pointer-events-none [&_svg]:size-4", className)}
      {...props}
    />
  )
}

function InputGroupInput({ className, ...props }: React.ComponentProps<typeof Input>) {
  return (
    <Input
      data-slot="input-group-control"
      className={cn(
        // `shadow-ring` is a custom shadow value that tailwind-merge does not treat
        // as conflicting with `shadow-none`, so important is used to explicitly
        // cancel the inner control's own focus ring (the outer frame handles it).
        "min-w-0 flex-1 rounded-none border-0 bg-transparent px-2 shadow-none focus-visible:!shadow-none",
        className,
      )}
      {...props}
    />
  )
}

function InputGroupTextarea({ className, ...props }: React.ComponentProps<typeof Textarea>) {
  return (
    <Textarea
      data-slot="input-group-control"
      className={cn(
        "min-w-0 flex-1 resize-none rounded-none border-0 bg-transparent px-3.5 py-3 shadow-none focus-visible:!shadow-none",
        className,
      )}
      {...props}
    />
  )
}

export { InputGroup, InputGroupAddon, InputGroupButton, InputGroupText, InputGroupInput, InputGroupTextarea }
