import * as TooltipPrimitive from "@radix-ui/react-tooltip"
import { styledPortal } from "./_factory"
export const { Provider: TooltipProvider, Root: Tooltip, Trigger: TooltipTrigger } = TooltipPrimitive
export const TooltipContent = /*#__PURE__*/ styledPortal(
  TooltipPrimitive.Portal, TooltipPrimitive.Content,
  "z-50 max-w-[280px] overflow-hidden rounded-[8px] border border-transparent bg-brand-900 px-2 py-1 text-tiny font-medium text-[#E9F0EC] shadow-lg dark:border-white/15 dark:bg-brand-800",
  { "data-slot": "tooltip-content", sideOffset: 6 },
)
