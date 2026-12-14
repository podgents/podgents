import * as React from "react"
import type { ReactNode } from "react"
import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"
import { PanelLeft } from "lucide-react"

import { useIsMobile } from "@/hooks/use-mobile"
import { cn } from "@/lib/cn"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip"

/**
 * shadcn Sidebar (official composition: Provider / Sidebar / Header / Content / Group /
 * Menu / MenuButton / Footer / Inset / Trigger + useSidebar), customized for PodGents in two ways:
 *
 * 1. Desktop icon rail expands on hover: a 68px icon rail by default; when the pointer enters
 *    the rail it expands to a 232px menu and collapses on leave. Expansion is an overlay
 *    (fixed positioning), so the reserved width stays at the rail and the main content never
 *    reflows.
 * 2. Expansion is not hover-only: focus entering and open portal popovers (`pinSidebar`) also
 *    keep it expanded, with a 160ms collapse delay for quick in-and-out; hoverless devices
 *    (touch) are fixed expanded via base.css, and narrow screens use a Sheet, neither relying
 *    on hover.
 *
 * Panel width and label opacity use `--ease`; reduced-motion rules disable the transition globally.
 */
const SIDEBAR_WIDTH = "232px"
const SIDEBAR_WIDTH_ICON = "68px"
const SIDEBAR_KEYBOARD_SHORTCUT = "b"

/** Delay collapse after the pointer leaves, so brushing past an edge does not flicker. */
const COLLAPSE_DELAY_MS = 160

/** Tracks devices whose primary input cannot hover (e.g. tablets and touchscreens). */
function useHoverless() {
  const [hoverless, setHoverless] = React.useState<boolean>(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(hover: none)").matches
      : false,
  )

  React.useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return
    const mql = window.matchMedia("(hover: none)")
    const onChange = () => setHoverless(mql.matches)
    mql.addEventListener("change", onChange)
    onChange()
    return () => mql.removeEventListener("change", onChange)
  }, [])

  return hoverless
}

type SidebarContextProps = {
  state: "expanded" | "collapsed"
  open: boolean
  setOpen: (open: boolean) => void
  openMobile: boolean
  setOpenMobile: (open: boolean) => void
  isMobile: boolean
  toggleSidebar: () => void
  /** In hover-expand mode, pins the sidebar expanded (child popovers, menus mid-drag). */
  pinSidebar: (pinned: boolean) => void
  hoverExpand: boolean
  /** True on wide hoverless (touch tablet) devices where hover-expand stays fixed expanded. */
  fixedExpanded: boolean
  /** Hover/focus handlers: attached to the sidebar element itself, not the page container. */
  hoverHandlers: {
    onMouseEnter: () => void
    onMouseLeave: () => void
    onFocusCapture: (event: React.FocusEvent<HTMLElement>) => void
    onBlurCapture: (event: React.FocusEvent<HTMLElement>) => void
  }
}

const SidebarContext = React.createContext<SidebarContextProps | null>(null)

function useSidebar() {
  const context = React.useContext(SidebarContext)
  if (!context) {
    throw new Error("useSidebar must be used within a SidebarProvider.")
  }
  return context
}

/** Optional sidebar reader for layouts that may render outside SidebarProvider. */
function useOptionalSidebar() {
  return React.useContext(SidebarContext)
}

const SidebarProvider = React.forwardRef<
  HTMLDivElement,
  React.ComponentProps<"div"> & {
    defaultOpen?: boolean
    open?: boolean
    onOpenChange?: (open: boolean) => void
    /** Desktop hover-to-expand rail; when off, falls back to the official expand/collapse behavior. */
    hoverExpand?: boolean
  }
>(
  (
    { defaultOpen = false, open: openProp, onOpenChange: setOpenProp, hoverExpand = false, className, style, children, ...props },
    ref,
  ) => {
    const isMobile = useIsMobile()
    const hoverless = useHoverless()
    const [openMobile, setOpenMobile] = React.useState(false)
    const [_open, _setOpen] = React.useState(defaultOpen)

    // Hover expand: the three sources are separate state; expanded = any of them (a derived value, avoiding missed updates from refs synced by hand).
    const [hovering, setHovering] = React.useState(false)
    const [focusWithin, setFocusWithin] = React.useState(false)
    const [pinCount, setPinCount] = React.useState(0)
    const collapseTimer = React.useRef<number | null>(null)

    const fixedExpanded = hoverExpand && hoverless && !isMobile
    const effectiveHoverExpand = hoverExpand && !hoverless
    const derivedOpen = hovering || focusWithin || pinCount > 0
    const open = openProp ?? (fixedExpanded ? true : effectiveHoverExpand ? derivedOpen : _open)

    const setOpen = React.useCallback(
      (value: boolean | ((value: boolean) => boolean)) => {
        const openState = typeof value === "function" ? value(_open) : value
        if (setOpenProp) setOpenProp(openState)
        else _setOpen(openState)
      },
      [setOpenProp, _open],
    )

    const pinSidebar = React.useCallback((pinned: boolean) => {
      setPinCount((count) => Math.max(0, count + (pinned ? 1 : -1)))
    }, [])

    const clearTimer = React.useCallback(() => {
      if (collapseTimer.current !== null) {
        window.clearTimeout(collapseTimer.current)
        collapseTimer.current = null
      }
    }, [])

    const onPointerEnter = React.useCallback(() => {
      if (!effectiveHoverExpand || isMobile) return
      clearTimer()
      setHovering(true)
    }, [effectiveHoverExpand, isMobile, clearTimer])

    const onPointerLeave = React.useCallback(() => {
      if (!effectiveHoverExpand || isMobile) return
      clearTimer()
      // No flicker on a quick pass: collapse after a short delay; re-entering cancels it.
      collapseTimer.current = window.setTimeout(() => setHovering(false), COLLAPSE_DELAY_MS)
    }, [effectiveHoverExpand, isMobile, clearTimer])

    const onFocusIn = React.useCallback(
      (event: React.FocusEvent<HTMLElement>) => {
        if (!effectiveHoverExpand || isMobile) return
        // Focus events from portal popovers (e.g. sidebar dropdown menus) bubble here through
        // the React tree but live outside the sidebar DOM: they do not mean the keyboard is
        // working in the sidebar, and they never fire focusout on unmount, leaving the pin stuck.
        if (!event.currentTarget.contains(event.target as Node)) return
        // A mouse click also focuses the button, but that is not keyboard work in the sidebar, so it should not pin it.
        const keyboardFocus = (event.target as HTMLElement | null)?.matches?.(":focus-visible") ?? true
        clearTimer()
        setFocusWithin(keyboardFocus)
      },
      [effectiveHoverExpand, isMobile, clearTimer],
    )

    const onFocusOut = React.useCallback(
      (event: React.FocusEvent<HTMLElement>) => {
        if (!effectiveHoverExpand || isMobile) return
        if (!event.currentTarget.contains(event.target as Node)) return
        const next = event.relatedTarget as Node | null
        if (next && event.currentTarget.contains(next)) return
        setFocusWithin(false)
      },
      [effectiveHoverExpand, isMobile],
    )

    const toggleSidebar = React.useCallback(() => {
      if (isMobile) return setOpenMobile((value) => !value)
      if (fixedExpanded) return
      setHovering((value) => !value)
    }, [isMobile, fixedExpanded])

    React.useEffect(() => {
      const handleKeyDown = (event: KeyboardEvent) => {
        if (event.key === SIDEBAR_KEYBOARD_SHORTCUT && (event.metaKey || event.ctrlKey)) {
          event.preventDefault()
          toggleSidebar()
        }
      }
      window.addEventListener("keydown", handleKeyDown)
      return () => window.removeEventListener("keydown", handleKeyDown)
    }, [toggleSidebar])

    React.useEffect(() => () => clearTimer(), [clearTimer])

    const state = open ? "expanded" : "collapsed"

    const contextValue = React.useMemo<SidebarContextProps>(
      () => ({
        state,
        open,
        setOpen,
        isMobile,
        openMobile,
        setOpenMobile,
        toggleSidebar,
        pinSidebar,
        hoverExpand: effectiveHoverExpand,
        fixedExpanded,
        hoverHandlers: { onMouseEnter: onPointerEnter, onMouseLeave: onPointerLeave, onFocusCapture: onFocusIn, onBlurCapture: onFocusOut },
      }),
      [
        state,
        open,
        setOpen,
        isMobile,
        openMobile,
        toggleSidebar,
        pinSidebar,
        effectiveHoverExpand,
        fixedExpanded,
        onPointerEnter,
        onPointerLeave,
        onFocusIn,
        onFocusOut,
      ],
    )

    return (
      <SidebarContext.Provider value={contextValue}>
        <TooltipProvider delayDuration={200}>
          <div
            ref={ref}
            style={
              {
                "--sidebar-width": SIDEBAR_WIDTH,
                "--sidebar-width-icon": SIDEBAR_WIDTH_ICON,
                ...style,
              } as React.CSSProperties
            }
            className={cn("group/sidebar-wrapper flex h-dvh w-full overflow-hidden", className)}
            {...props}
          >
            {children}
          </div>
        </TooltipProvider>
      </SidebarContext.Provider>
    )
  },
)
SidebarProvider.displayName = "SidebarProvider"

const Sidebar = React.forwardRef<
  HTMLDivElement,
  React.ComponentProps<"div"> & {
    side?: "left" | "right"
    variant?: "sidebar" | "floating" | "inset"
    collapsible?: "offcanvas" | "icon" | "none"
  }
>(
  (
    { side = "left", variant = "sidebar", collapsible = "icon", className, children, ...props },
    ref,
  ) => {
    const { isMobile, state, openMobile, setOpenMobile, hoverExpand, fixedExpanded, hoverHandlers } = useSidebar()
    const i18n = useI18nOptional()
    const t = (key: "shell.navigation" | "shell.navigationDescription") => i18n?.t(key) ?? translate(DEFAULT_LOCALE, key)

    if (collapsible === "none") {
      return (
        <div
          className={cn("flex h-full w-[--sidebar-width] flex-col bg-sidebar text-sidebar-foreground", className)}
          ref={ref}
          {...props}
        >
          {children}
        </div>
      )
    }

    if (isMobile) {
      return (
        <Sheet open={openMobile} onOpenChange={setOpenMobile}>
          <SheetContent
            data-sidebar="sidebar"
            data-mobile="true"
            side={side}
            // Narrow-screen drawer: the top workspace switcher and bottom account are fixed and
            // only the middle nav scrolls; the top-right is reserved for the close button, so the
            // switcher row stops offsetting and the two never overlap.
            className="w-[min(84vw,272px)] gap-0 border-r border-line bg-surface-2 p-0"
          >
            <SheetHeader className="sr-only">
              <SheetTitle>{t("shell.navigation")}</SheetTitle>
              <SheetDescription>{t("shell.navigationDescription")}</SheetDescription>
            </SheetHeader>
            <div className="flex h-full min-h-0 w-full flex-col overflow-hidden pt-[var(--safe-top)] pb-[var(--safe-bottom)] [&>[data-sidebar=header]]:pr-14">
              {children}
            </div>
          </SheetContent>
        </Sheet>
      )
    }

    return (
      <div
        ref={ref}
        className="group peer hidden text-sidebar-foreground desk:block"
        data-state={state}
        data-collapsible={state === "collapsed" ? collapsible : ""}
        data-hover-expand={hoverExpand || fixedExpanded ? "true" : undefined}
        data-touch-expanded={fixedExpanded ? "true" : undefined}
        data-variant={variant}
        data-side={side}
        data-slot="sidebar"
        {...hoverHandlers}
      >
        {/*
         * Reserved width: always the rail width in hover-expand mode — the expanded menu
         * overlays the content, so hover never reflows it; hoverless tablets keep the full
         * expanded width reserved so labels stay visible without covering page content.
         */}
        <div
          data-slot="sidebar-gap"
          className={cn(
            "relative w-[--sidebar-width] bg-transparent transition-[width] duration-300 ease-ease",
            fixedExpanded
              ? "w-[--sidebar-width]"
              : hoverExpand
                ? "w-[--sidebar-width-icon]"
                : "group-data-[collapsible=icon]:w-[--sidebar-width-icon] group-data-[collapsible=offcanvas]:w-0",
            "group-data-[side=right]:rotate-180",
          )}
        />
        <div
          data-slot="sidebar-panel"
          className={cn(
            "fixed inset-y-0 z-30 hidden h-dvh w-[--sidebar-width] flex-col overflow-hidden border-r border-line bg-surface-2",
            "transition-[width,box-shadow] duration-300 ease-ease desk:flex",
            // The shadow marks the expanded menu floating over the content, so it follows expansion
            // only: `focus-within` also matches a nav item clicked with the mouse (focus stays after
            // collapsing), which leaves a shadow strip beside the rail until the next click elsewhere.
            !fixedExpanded && "group-data-[state=expanded]:shadow-lg",
            side === "left" ? "left-0" : "right-0 border-l border-r-0",
            fixedExpanded
              ? "w-[--sidebar-width]"
              : hoverExpand
                ? "w-[--sidebar-width-icon] group-data-[state=expanded]:w-[--sidebar-width]"
                : "group-data-[collapsible=icon]:w-[--sidebar-width-icon] group-data-[collapsible=offcanvas]:w-0",
            className,
          )}
          {...props}
        >
          <div data-sidebar="sidebar" className="flex h-full w-full flex-col overflow-hidden">
            {children}
          </div>
        </div>
      </div>
    )
  },
)
Sidebar.displayName = "Sidebar"

const SidebarTrigger = React.forwardRef<React.ElementRef<typeof Button>, React.ComponentProps<typeof Button>>(
  ({ className, onClick, ...props }, ref) => {
    const sidebar = React.useContext(SidebarContext)
    const i18n = useI18nOptional()
    if (!sidebar) return null
    const openLabel = i18n?.t("shell.openNavigation") ?? translate(DEFAULT_LOCALE, "shell.openNavigation")

    return (
      <Button
        ref={ref}
        data-sidebar="trigger"
        variant="ghost"
        size="icon"
        className={className}
        onClick={(event) => {
          onClick?.(event)
          sidebar.toggleSidebar()
        }}
        {...props}
      >
        <PanelLeft className="ic" aria-hidden="true" />
        <span className="sr-only">{openLabel}</span>
      </Button>
    )
  },
)
SidebarTrigger.displayName = "SidebarTrigger"

const SidebarInset = React.forwardRef<HTMLDivElement, React.ComponentProps<"main">>(({ className, ...props }, ref) => (
  <main ref={ref} data-slot="sidebar-inset" className={cn("relative flex h-dvh min-w-0 flex-1 flex-col overflow-hidden bg-bg", className)} {...props} />
))
SidebarInset.displayName = "SidebarInset"

const SidebarHeader = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div ref={ref} data-sidebar="header" className={cn("flex flex-col gap-1.5 px-3 py-3.5", className)} {...props} />
))
SidebarHeader.displayName = "SidebarHeader"

const SidebarFooter = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div ref={ref} data-sidebar="footer" className={cn("mt-auto flex flex-col gap-1 px-3 pb-3.5", className)} {...props} />
))
SidebarFooter.displayName = "SidebarFooter"

const SidebarSeparator = React.forwardRef<
  React.ElementRef<typeof Separator>,
  React.ComponentProps<typeof Separator>
>(({ className, ...props }, ref) => (
  <Separator ref={ref} data-sidebar="separator" className={cn("mx-2 w-auto bg-line-soft", className)} {...props} />
))
SidebarSeparator.displayName = "SidebarSeparator"

const SidebarContent = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div
    ref={ref}
    data-sidebar="content"
    className={cn("flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto overflow-x-hidden", className)}
    {...props}
  />
))
SidebarContent.displayName = "SidebarContent"

const SidebarGroup = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div ref={ref} data-sidebar="group" className={cn("relative flex w-full min-w-0 flex-col px-3", className)} {...props} />
))
SidebarGroup.displayName = "SidebarGroup"

const SidebarGroupLabel = React.forwardRef<HTMLDivElement, React.ComponentProps<"div"> & { asChild?: boolean }>(
  ({ className, asChild = false, ...props }, ref) => {
    const Comp = asChild ? Slot : "div"
    return (
      <Comp
        ref={ref}
        data-sidebar="group-label"
        className={cn(
          "flex h-5 shrink-0 items-center px-2.5 text-micro uppercase tracking-[0.06em] text-ink-4",
          "transition-opacity duration-150 ease-ease group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0",
          className,
        )}
        {...props}
      />
    )
  },
)
SidebarGroupLabel.displayName = "SidebarGroupLabel"

const SidebarGroupContent = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div ref={ref} data-sidebar="group-content" className={cn("w-full", className)} {...props} />
))
SidebarGroupContent.displayName = "SidebarGroupContent"

const SidebarMenu = React.forwardRef<HTMLUListElement, React.ComponentProps<"ul">>(({ className, ...props }, ref) => (
  <ul
    ref={ref}
    data-sidebar="menu"
    className={cn("flex w-full min-w-0 flex-col gap-1 group-data-[collapsible=icon]:items-center", className)}
    {...props}
  />
))
SidebarMenu.displayName = "SidebarMenu"

/** In the rail the button already spans the 44px width, so no extra centering is needed. */
const SidebarMenuItem = React.forwardRef<HTMLLIElement, React.ComponentProps<"li">>(({ className, ...props }, ref) => (
  <li ref={ref} data-sidebar="menu-item" className={cn("group/menu-item relative w-full", className)} {...props} />
))
SidebarMenuItem.displayName = "SidebarMenuItem"

const sidebarMenuButtonVariants = cva(
  [
    "peer/menu-button flex w-full items-center gap-2.5 overflow-hidden rounded-sm text-left",
    "text-body-lg text-ink-2 outline-none transition-colors duration-150",
    "hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
    "disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50",
    "data-[active=true]:bg-surface data-[active=true]:font-semibold data-[active=true]:text-ink",
    "data-[active=true]:shadow-[inset_0_0_0_1px_var(--line)]",
    "[&>svg]:shrink-0",
    // The rail and expanded bar share one icon slot (see SidebarIconSlot): icon position moves
    // only via the width transition, with no alignment switch, so nothing jumps on toggle.
    "group-data-[collapsible=icon]:w-full",
  ],
  {
    variants: {
      variant: {
        default: "",
        outline: "shadow-[inset_0_0_0_1px_var(--line)]",
      },
      size: {
        default: "h-10 px-2.5",
        sm: "h-7 px-2 text-mini",
        lg: "h-12 px-2.5",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
)

const SidebarMenuButton = React.forwardRef<
  HTMLButtonElement,
  React.ComponentProps<"button"> & {
    asChild?: boolean
    isActive?: boolean
    tooltip?: string | React.ComponentProps<typeof TooltipContent>
  } & VariantProps<typeof sidebarMenuButtonVariants>
>(({ asChild = false, isActive = false, variant = "default", size = "default", tooltip, className, ...props }, ref) => {
  const Comp = asChild ? Slot : "button"
  const { isMobile, state, hoverExpand } = useSidebar()
  /**
   * Show tooltips only when the rail is collapsed on desktop and hover-expand is off:
   * - Expanded, the button already shows its label; hover tips are meaningless in the mobile Sheet.
   * - In hover-expand mode the rail only exists while the pointer is outside it (entering expands it),
   *   so a tooltip is useless there and can also be triggered by a late browser pointermove: after
   *   switching tabs and back, the browser replays the last mouse position as a pointermove, popping
   *   a tooltip label out of the rail (stray text floating after collapse).
   */
  const showTooltip = state === "collapsed" && !isMobile && !hoverExpand
  /** Controlled tooltip open state (see below): always treated as closed when expanded. */
  const [tooltipOpen, setTooltipOpen] = React.useState(false)

  // Clear leftover open state when returning to expanded, so a later collapse doesn't show a stray tip.
  React.useEffect(() => {
    if (!showTooltip) setTooltipOpen(false)
  }, [showTooltip])

  const button = (
    <Comp
      ref={ref}
      data-sidebar="menu-button"
      data-size={size}
      data-active={isActive}
      className={cn(sidebarMenuButtonVariants({ variant, size }), className)}
      {...props}
    />
  )

  /*
   * Only render Tooltip content for the collapsed rail on desktop: expanded buttons already show
   * their label, hover tips are meaningless in the mobile Sheet, and the Tooltip popover swallows
   * Esc (so the outer Sheet cannot close).
   *
   * The Tooltip wrapper stays mounted: swapping the whole tree would remount the button and icon
   * slot, starting the width transition at its final value and making the icon teleport — exactly
   * the jump we are avoiding.
   *
   * A persistent wrapper brings state we must handle ourselves: Radix keeps hover timers and open
   * state on the Root, and "close after leaving the trigger" relies on a mounted Content (grace
   * area). Content is not rendered when expanded, yet hover still opens the Root with nothing left
   * to close it; once the sidebar collapses and Content mounts, those stale Roots show tooltips
   * outside the rail (stray text floating after collapse). So this component controls open state:
   * only the collapsed state may open, and switching to expanded resets it immediately.
   *
   * In hover-expand mode Content is not rendered at all: a collapsed rail means the pointer is not
   * on the sidebar, so no tip should appear.
   */
  if (!tooltip) return button

  return (
    <Tooltip
      open={showTooltip && tooltipOpen}
      onOpenChange={(next) => setTooltipOpen(showTooltip ? next : false)}
    >
      <TooltipTrigger asChild>{button}</TooltipTrigger>
      {showTooltip ? (
        <TooltipContent side="right" align="center" {...(typeof tooltip === "string" ? { children: tooltip } : tooltip)} />
      ) : null}
    </Tooltip>
  )
})
SidebarMenuButton.displayName = "SidebarMenuButton"

/** Menu text that fades in when the rail expands; hidden and non-interactive when collapsed. */
function SidebarMenuLabel({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-sidebar="menu-label"
      className={cn(
        "min-w-0 flex-1 truncate transition-opacity duration-150 ease-ease",
        "group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0",
        className,
      )}
      {...props}
    />
  )
}

/**
 * Sidebar icon slot: the horizontal position of icons, avatars, and icon tiles is set by this
 * slot's width.
 *
 * Expanded it is `width` wide (default 36px, so the icon center lands at 12+18=30, matching the
 * expanded bar); collapsed it is 44px (the 68px rail's inner width, placing the icon on the rail's
 * center line at 34). The width transitions over 300ms instead of switching alignment, so icons
 * shift only a few pixels laterally on toggle and never teleport.
 *
 * The slot does not shrink (`flex-none`): in the rail it already fills the button width, and the
 * text and badge after it are clipped outside the button, so the icon stays put.
 */
function SidebarIconSlot({
  className,
  width = "w-9",
  children,
}: {
  className?: string
  /** Width when expanded (fixed at 44px when collapsed). */
  width?: string
  children: ReactNode
}) {
  return (
    <span
      data-sidebar="icon-slot"
      aria-hidden="true"
      className={cn(
        "grid h-full flex-none place-items-center transition-[width] duration-300 ease-ease",
        width,
        "group-data-[collapsible=icon]:w-11",
        className,
      )}
    >
      {children}
    </span>
  )
}

const SidebarMenuAction = React.forwardRef<
  HTMLButtonElement,
  React.ComponentProps<"button"> & { asChild?: boolean; showOnHover?: boolean }
>(({ className, asChild = false, showOnHover = false, ...props }, ref) => {
  const Comp = asChild ? Slot : "button"
  return (
    <Comp
      ref={ref}
      data-sidebar="menu-action"
      className={cn(
        "absolute right-1.5 top-2.5 flex aspect-square w-5 items-center justify-center rounded-[6px] p-0 text-ink-3 outline-none",
        "transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
        "[&>svg]:size-3.5 [&>svg]:shrink-0",
        showOnHover && "group-focus-within/menu-item:opacity-100 group-hover/menu-item:opacity-100 data-[state=open]:opacity-100 desk:opacity-0",
        className,
      )}
      {...props}
    />
  )
})
SidebarMenuAction.displayName = "SidebarMenuAction"

const SidebarMenuBadge = React.forwardRef<HTMLDivElement, React.ComponentProps<"div">>(({ className, ...props }, ref) => (
  <div
    ref={ref}
    data-sidebar="menu-badge"
    className={cn(
      "pointer-events-none absolute right-2 flex h-5 min-w-5 select-none items-center justify-center rounded-[6px] px-1 font-mono text-micro tabular-nums text-ink-4",
      "peer-data-[active=true]/menu-button:text-ink-3",
      "group-data-[collapsible=icon]:hidden",
      className,
    )}
    {...props}
  />
))
SidebarMenuBadge.displayName = "SidebarMenuBadge"

const SidebarMenuSub = React.forwardRef<HTMLUListElement, React.ComponentProps<"ul">>(({ className, ...props }, ref) => (
  <ul
    ref={ref}
    data-sidebar="menu-sub"
    className={cn("mx-3.5 flex min-w-0 flex-col gap-0.5 border-l border-line px-2.5 py-0.5", "group-data-[collapsible=icon]:hidden", className)}
    {...props}
  />
))
SidebarMenuSub.displayName = "SidebarMenuSub"

const SidebarMenuSubItem = React.forwardRef<HTMLLIElement, React.ComponentProps<"li">>(({ ...props }, ref) => <li ref={ref} {...props} />)
SidebarMenuSubItem.displayName = "SidebarMenuSubItem"

const SidebarMenuSubButton = React.forwardRef<
  HTMLAnchorElement,
  React.ComponentProps<"a"> & { asChild?: boolean; size?: "sm" | "md"; isActive?: boolean }
>(({ asChild = false, size = "md", isActive, className, ...props }, ref) => {
  const Comp = asChild ? Slot : "a"
  return (
    <Comp
      ref={ref}
      data-sidebar="menu-sub-button"
      data-size={size}
      data-active={isActive}
      className={cn(
        "flex h-7 min-w-0 items-center gap-2 overflow-hidden rounded-[6px] px-2 text-ink-2 outline-none",
        "hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
        "data-[active=true]:bg-surface data-[active=true]:text-ink [&>span:last-child]:truncate [&>svg]:size-4 [&>svg]:shrink-0",
        size === "sm" && "text-mini",
        size === "md" && "text-body",
        "group-data-[collapsible=icon]:hidden",
        className,
      )}
      {...props}
    />
  )
})
SidebarMenuSubButton.displayName = "SidebarMenuSubButton"

export {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuLabel,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
  SidebarProvider,
  SidebarTrigger,
  SIDEBAR_WIDTH,
  SIDEBAR_WIDTH_ICON,
  SidebarIconSlot,
  useOptionalSidebar,
  useSidebar,
}
