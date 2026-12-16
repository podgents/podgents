import * as React from "react"
import { ChevronDown } from "lucide-react"
import {
  MessageScroller as MessageScrollerPrimitive,
  useMessageScroller,
  useMessageScrollerScrollable,
  useMessageScrollerVisibility,
} from "@shadcn/react/message-scroller"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/cn"

/**
 * Chat scroll container (shadcn chat primitives).
 *
 * Scroll following, yielding while the user scrolls up, jumping to a message
 * turn, and returning to the latest are handled by the `@shadcn/react` runtime;
 * this file only provides PodGents's surface and button styles and no longer
 * hand-rolls `scrollTop` / `ResizeObserver` / "pinned to bottom".
 */
function MessageScrollerProvider(props: React.ComponentProps<typeof MessageScrollerPrimitive.Provider>) {
  return <MessageScrollerPrimitive.Provider {...props} />
}

function MessageScroller({ className, ...props }: React.ComponentProps<typeof MessageScrollerPrimitive.Root>) {
  return (
    <MessageScrollerPrimitive.Root
      data-slot="message-scroller"
      className={cn("relative flex size-full min-h-0 flex-col overflow-hidden", className)}
      {...props}
    />
  )
}

function MessageScrollerViewport({ className, ...props }: React.ComponentProps<typeof MessageScrollerPrimitive.Viewport>) {
  return (
    <MessageScrollerPrimitive.Viewport
      data-slot="message-scroller-viewport"
      className={cn(
        "size-full min-h-0 min-w-0 overflow-x-hidden overflow-y-auto overscroll-contain data-[pending-scroll]:invisible",
        className,
      )}
      {...props}
    />
  )
}

function MessageScrollerContent({ className, ...props }: React.ComponentProps<typeof MessageScrollerPrimitive.Content>) {
  return (
    <MessageScrollerPrimitive.Content
      data-slot="message-scroller-content"
      className={cn("flex h-max min-h-full flex-col gap-1 py-2", className)}
      {...props}
    />
  )
}

function MessageScrollerItem({
  className,
  scrollAnchor = false,
  ...props
}: React.ComponentProps<typeof MessageScrollerPrimitive.Item>) {
  return (
    <MessageScrollerPrimitive.Item
      data-slot="message-scroller-item"
      scrollAnchor={scrollAnchor}
      className={cn("min-w-0 shrink-0", className)}
      {...props}
    />
  )
}

/** Shown while the user scrolls up: return to the latest. The button tracks its own scroll position. */
function MessageScrollerButton({
  direction = "end",
  className,
  children,
  variant = "secondary",
  size = "sm",
  ...props
}: React.ComponentProps<typeof MessageScrollerPrimitive.Button> &
  Pick<React.ComponentProps<typeof Button>, "variant" | "size">) {
  return (
    <MessageScrollerPrimitive.Button
      data-slot="message-scroller-button"
      data-direction={direction}
      direction={direction}
      render={<Button variant={variant} size={size} />}
      className={cn(
        "absolute start-1/2 z-10 -translate-x-1/2 rounded-pill border-line-2 px-3 shadow-sm",
        "transition-[transform,opacity] duration-200 ease",
        "data-[active=false]:pointer-events-none data-[active=false]:opacity-0",
        "data-[direction=end]:bottom-4 data-[direction=end]:data-[active=false]:translate-y-2 data-[direction=end]:data-[active=true]:translate-y-0",
        "data-[direction=start]:top-4 data-[direction=start]:data-[active=false]:-translate-y-2 data-[direction=start]:data-[active=true]:translate-y-0 data-[direction=start]:[&_svg]:rotate-180",
        className,
      )}
      {...props}
    >
      {children ?? (
        <>
          <ChevronDown className="ic" aria-hidden="true" />
          <span className="sr-only">Scroll to latest</span>
        </>
      )}
    </MessageScrollerPrimitive.Button>
  )
}

export {
  MessageScrollerProvider,
  MessageScroller,
  MessageScrollerViewport,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerButton,
  useMessageScroller,
  useMessageScrollerScrollable,
  useMessageScrollerVisibility,
}
