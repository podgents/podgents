import type { ComponentProps } from "react"
import { ChevronDown } from "lucide-react"
import { MessageScroller as MS, useMessageScroller, useMessageScrollerScrollable, useMessageScrollerVisibility } from "@shadcn/react/message-scroller"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const MessageScrollerProvider = MS.Provider
export const MessageScroller = /*#__PURE__*/ styled(MS.Root, "relative flex size-full min-h-0 flex-col overflow-hidden", { "data-slot": "message-scroller" }, "MessageScroller")
export const MessageScrollerViewport = /*#__PURE__*/ styled(MS.Viewport, "size-full min-h-0 min-w-0 overflow-x-hidden overflow-y-auto overscroll-contain data-[pending-scroll]:invisible", { "data-slot": "message-scroller-viewport" }, "MessageScrollerViewport")
export const MessageScrollerContent = /*#__PURE__*/ styled(MS.Content, "flex h-max min-h-full flex-col gap-1 py-2", { "data-slot": "message-scroller-content" }, "MessageScrollerContent")
export const MessageScrollerItem = /*#__PURE__*/ styled(MS.Item, "min-w-0 shrink-0", { "data-slot": "message-scroller-item", scrollAnchor: false }, "MessageScrollerItem")

export function MessageScrollerButton({ direction = "end", className, children, variant = "secondary", size = "sm", ...props }: ComponentProps<typeof MS.Button> & Pick<ComponentProps<typeof Button>, "variant" | "size">) {
  return (
    <MS.Button
      data-slot="message-scroller-button" data-direction={direction} direction={direction} render={<Button variant={variant} size={size} />}
      className={cn("absolute start-1/2 z-10 -translate-x-1/2 rounded-pill border-line-2 px-3 shadow-sm transition-[transform,opacity] duration-200 ease data-[active=false]:pointer-events-none data-[active=false]:opacity-0 data-[direction=end]:bottom-4 data-[direction=end]:data-[active=false]:translate-y-2 data-[direction=end]:data-[active=true]:translate-y-0 data-[direction=start]:top-4 data-[direction=start]:data-[active=false]:-translate-y-2 data-[direction=start]:data-[active=true]:translate-y-0 data-[direction=start]:[&_svg]:rotate-180", className)}
      {...props}
    >
      {children ?? <><ChevronDown className="ic" aria-hidden="true" /><span className="sr-only">Scroll to latest</span></>}
    </MS.Button>
  )
}

export { useMessageScroller, useMessageScrollerScrollable, useMessageScrollerVisibility }
