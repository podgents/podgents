import * as PopoverPrimitive from "@radix-ui/react-popover"
import { styledPortal } from "./_factory"
export const { Root: Popover, Trigger: PopoverTrigger, Anchor: PopoverAnchor } = PopoverPrimitive
export const PopoverContent = /*#__PURE__*/ styledPortal(
  PopoverPrimitive.Portal, PopoverPrimitive.Content,
  "z-50 max-h-[var(--radix-popover-content-available-height)] w-[min(320px,calc(100vw-16px))] max-w-[calc(100vw-16px)] overflow-y-auto rounded-[14px] border border-line bg-surface p-1.5 text-ink shadow-lg outline-none",
  { "data-slot": "popover-content", align: "start", sideOffset: 8, collisionPadding: 8 },
)
