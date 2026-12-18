import {
  Fragment,
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type LazyExoticComponent,
  type ReactNode,
} from "react"
import {
  BookOpen,
  Check,
  ChevronDown,
  Compass,
  LogOut,
  Loader2,
  Menu as MenuIcon,
  MonitorDown,
  Moon,
  Pause,
  Play,
  Plus,
  Search,
  Settings,
  Sun,
  X,
} from "lucide-react"

import { ErrorBoundary } from "@/components/ErrorBoundary"
import { LogoMark } from "@/components/brand/Logo"
import { CrumbContext, useCrumbEntity, usePageCrumb } from "@/components/shell/crumbs"
import { useCommandShortcut } from "@/components/shell/commandRegistry"
import { BotDrawer, TopbarBotDock } from "@/components/shell/BotDock"
import {
  DesktopLiveStageProvider,
  ForegroundRequestToastHost,
  TopbarLiveStagePill,
} from "@/components/shell/DesktopLiveStageHost"
import { NotificationBell, NotificationDrawer } from "@/components/shell/NotificationCenter"
import { TopicDrawer } from "@/components/shell/TopicDrawer"
import { DEFAULT_NAV, visibleNav } from "@/components/shell/nav"
import { NewTopicButton } from "@/components/shell/NewTopicButton"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog"
import { StatePanel } from "@/components/ui/state-panel"
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb"
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarIconSlot,
  SidebarMenuLabel,
  SidebarProvider,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { UserAvatar } from "@/components/avatars/UserAvatar"
import { useI18n } from "@/lib/i18n"
import { useLocalePreference } from "@/hooks/useProfilePreference"
import { LOCALE_SHORT } from "@/lib/messages"
import { desktopBridge } from "@/lib/desktop"
import { navigate } from "@/lib/router"
import { useOptionalSession } from "@/lib/session"
import { cn } from "@/lib/cn"
import { useDesktopDownloadTrigger } from "@/providers/desktopDownload"
import { usePreferences } from "@/providers/preferences"
import { useUnread } from "@/providers/unread"

type CommandPaletteProps = {
  open: boolean
  onClose: () => void
  value?: string
  onValueChange?: (value: string) => void
  onReady?: () => void
}
type LazyCommandPalette = LazyExoticComponent<ComponentType<CommandPaletteProps>>

function createCommandPalette(): LazyCommandPalette {
  return lazy(() =>
    import("@/components/shell/CommandPalette").then((module) => ({ default: module.CommandPalette })),
  )
}

export interface AppFrameProps {
  /** Active nav item key (derived centrally from the route). */
  active?: string
  /** Centrally derived crumbs (workspace + section); pages can add entity segments via `usePageCrumb`. */
  crumbs: string[]
  /** Route key: only entity crumbs written by the same route apply. */
  routeKey: string
  /** Mobile top bar; conversation pages can disable it since the topic bar handles navigation. */
  mobileHeader?: boolean
  /** Desktop breadcrumb bar; pages that own the full surface (the console) hide it. */
  desktopHeader?: boolean
  /** Operator-provided desktop download page; absent when the instance does not offer one. */
  desktopDownloadUrl?: string
  children: ReactNode
}

/**
 * The single post-login shell: stock shadcn Sidebar composition + top bar + page area.
 *
 * Desktop defaults to a 68px icon rail; hovering expands it to 232px as an overlay,
 * so the reserved width stays fixed and the main content never reflows on hover.
 * Focus entry and open portal submenus keep it expanded; mobile uses a Sheet.
 * All feature pages share this menu config and layout.
 */
export function AppFrame({
  active,
  crumbs,
  routeKey,
  mobileHeader = true,
  desktopHeader = true,
  desktopDownloadUrl,
  children,
}: AppFrameProps) {
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [paletteReady, setPaletteReady] = useState(false)
  const [paletteFailed, setPaletteFailed] = useState(false)
  const [paletteQuery, setPaletteQuery] = useState("")
  const [CommandPalette, setCommandPalette] = useState<LazyCommandPalette | null>(null)
  const [paletteVersion, setPaletteVersion] = useState(0)
  const { entity, setEntity } = useCrumbEntity(routeKey)
  const { t } = useI18n()

  const openPalette = useCallback(() => {
    if (paletteOpen) return
    const retryFailedLoad = paletteFailed
    setPaletteReady(false)
    setPaletteFailed(false)
    setCommandPalette((current: LazyCommandPalette | null) =>
      retryFailedLoad || !current ? createCommandPalette() : current,
    )
    setPaletteOpen(true)
  }, [paletteFailed, paletteOpen])
  const closePalette = useCallback(() => {
    setPaletteOpen(false)
    setPaletteReady(false)
    setPaletteQuery("")
  }, [])
  const retryPalette = useCallback(() => {
    setPaletteReady(false)
    setPaletteFailed(false)
    setCommandPalette(() => createCommandPalette())
    setPaletteVersion((current) => current + 1)
    setPaletteOpen(true)
  }, [])
  const markPaletteReady = useCallback(() => setPaletteReady(true), [])
  useCommandShortcut(openPalette)

  const crumbStore = useMemo(() => ({ routeKey, setEntity }), [routeKey, setEntity])
  const trail = useMemo(() => [...crumbs, ...entity], [crumbs, entity])

  return (
    <CrumbContext.Provider value={crumbStore}>
      <DesktopLiveStageProvider>
        <SidebarProvider hoverExpand>
          <AppSidebar active={active} desktopDownloadUrl={desktopDownloadUrl} />
          <SidebarInset>
            {desktopHeader ? (
            <header className="relative z-10 hidden h-14 flex-none items-center gap-3 border-b border-line bg-surface px-5 desk:flex">
              <Breadcrumb>
                <BreadcrumbList>
                  {trail.map((crumb, index) => {
                    const last = index === trail.length - 1
                    return (
                      <Fragment key={`${crumb}-${index}`}>
                        {index > 0 ? <BreadcrumbSeparator /> : null}
                        <BreadcrumbItem>
                          {last ? (
                            <BreadcrumbPage>{crumb}</BreadcrumbPage>
                          ) : (
                            <span className="max-w-[220px] truncate">{crumb}</span>
                          )}
                        </BreadcrumbItem>
                      </Fragment>
                    )
                  })}
                </BreadcrumbList>
              </Breadcrumb>
              <span className="flex-1" />
              <TopbarSearch onClick={openPalette} />
              <TopbarLiveStagePill />
              <TopbarBotDock />
              <NotificationBell />
              <span data-guide="topbar-new-topic" className="inline-flex">
                <NewTopicButton />
              </span>
            </header>
            ) : null}

            <header
              className={cn(
                "flex min-h-12 flex-none items-center gap-2 border-b border-line bg-surface px-3 pt-[var(--safe-top)] desk:hidden",
                !mobileHeader && "hidden",
              )}
            >
              <SidebarTrigger aria-label={t("nav.workspace")}>
                <MenuIcon className="ic" aria-hidden="true" />
              </SidebarTrigger>
              <span className="min-w-0 flex-1 truncate text-body-lg font-semibold text-ink">
                {trail[trail.length - 1] ?? t("app.name")}
              </span>
              <TopbarLiveStagePill compact />
              <TopbarBotDock compact />
              <NotificationBell />
              <NewTopicButton iconOnly />
              <Button size="icon" variant="ghost" aria-label={t("cmdk.open")} onClick={openPalette}>
                <Search className="ic" aria-hidden="true" />
              </Button>
            </header>

            <div className="min-h-0 flex-1 overflow-auto">{children}</div>
            <ForegroundRequestToastHost />
          </SidebarInset>

          {paletteOpen ? (
            <>
              {!paletteReady && !paletteFailed ? (
                <CommandPaletteFallback
                  value={paletteQuery}
                  onValueChange={setPaletteQuery}
                  onClose={closePalette}
                />
              ) : null}
              {CommandPalette ? (
                <ErrorBoundary
                  key={paletteVersion}
                  fallback={
                    <CommandPaletteFailure
                      onClose={closePalette}
                      onRetry={retryPalette}
                      onShown={() => setPaletteFailed(true)}
                    />
                  }
                >
                  <Suspense fallback={null}>
                    <CommandPalette
                      open={paletteReady}
                      value={paletteQuery}
                      onValueChange={setPaletteQuery}
                      onReady={markPaletteReady}
                      onClose={closePalette}
                    />
                  </Suspense>
                </ErrorBoundary>
              ) : null}
            </>
          ) : null}
          <NotificationDrawer />
          <BotDrawer />
          <TopicDrawer />
        </SidebarProvider>
      </DesktopLiveStageProvider>
    </CrumbContext.Provider>
  )
}

function TopbarSearch({ onClick }: { onClick: () => void }) {
  const { t } = useI18n()
  return (
    <button
      type="button"
      data-guide="topbar-search"
      onClick={onClick}
      className={cn(
        "flex h-[34px] w-[196px] flex-none items-center gap-2 rounded-[10px] border border-line bg-surface px-2.5 text-mini text-ink-3 lg:w-[256px] xl:w-[300px]",
        "transition-colors duration-150 hover:border-line-2 hover:text-ink-2 focus-visible:outline-none focus-visible:shadow-ring",
      )}
    >
      <Search className="ic flex-none" aria-hidden="true" />
      <span className="flex-1 truncate text-left">{t("shell.search")}</span>
      <kbd>⌘K</kbd>
    </button>
  )
}

function CommandPaletteFallback({
  value,
  onValueChange,
  onClose,
}: {
  value: string
  onValueChange: (value: string) => void
  onClose: () => void
}) {
  const { t } = useI18n()
  return (
    <Dialog open onOpenChange={(next) => !next && onClose()}>
      <DialogContent
        showClose={false}
        className="w-full max-w-[620px] self-start gap-0 overflow-hidden rounded-[14px] border-line p-0 shadow-lg desk:self-center"
      >
        <DialogTitle className="sr-only">{t("cmdk.title")}</DialogTitle>
        <div className="flex items-center gap-2.5 border-b border-line px-4 py-3 desk:px-[18px] desk:py-3.5">
          <Search className="ic flex-none text-ink-3" aria-hidden="true" />
          <input
            autoFocus
            value={value}
            onChange={(event) => onValueChange(event.target.value)}
            placeholder={t("cmdk.placeholder")}
            aria-label={t("cmdk.title")}
            className="flex h-6 w-full min-w-0 flex-1 rounded-none border-0 bg-transparent p-0 text-[16px] text-ink outline-none placeholder:text-ink-4 desk:text-[15px]"
          />
          <kbd className="hidden desk:inline">Esc</kbd>
          <button
            type="button"
            onClick={onClose}
            aria-label={t("common.close")}
            className="grid size-8 flex-none place-items-center rounded-[9px] text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring desk:hidden"
          >
            <X className="ic" aria-hidden="true" />
          </button>
        </div>
        <div className="grid min-h-[120px] place-items-center px-6 py-10 text-mini text-ink-3">
          <Loader2 className="ic animate-spin" aria-hidden="true" />
        </div>
      </DialogContent>
    </Dialog>
  )
}

function CommandPaletteFailure({
  onClose,
  onRetry,
  onShown,
}: {
  onClose: () => void
  onRetry: () => void
  onShown: () => void
}) {
  const { t } = useI18n()
  useEffect(() => {
    onShown()
  }, [onShown])
  return (
    <div
      role="alert"
      className="fixed right-4 top-[calc(3.5rem+var(--safe-top))] z-50 w-[min(360px,calc(100vw-2rem))] rounded-xl border border-line bg-surface p-3 shadow-lg"
    >
      <StatePanel
        kind="error"
        size="sm"
        title={t("state.error.title")}
        action={
          <div className="mt-3 flex justify-end gap-2">
            <Button size="sm" variant="ghost" onClick={onClose}>
              {t("common.close")}
            </Button>
            <Button size="sm" onClick={onRetry}>
              {t("error.retry")}
            </Button>
          </div>
        }
      />
    </div>
  )
}

/** Sidebar internals: needs `useSidebar()`, so it must be a child of the provider. */
function AppSidebar({ active, desktopDownloadUrl }: { active?: string; desktopDownloadUrl?: string }) {
  const { t } = useI18n()
  const session = useOptionalSession()
  // Show a dot on "Topics" when any topic has new messages, from any page.
  const { count: unreadTopics } = useUnread()
  const showUnread = unreadTopics > 0 && active !== "topics"
  const { locale, available, setLocale } = useLocalePreference()
  const { resolvedTheme, setTheme, motion, reduceMotion, setReduceMotion } = usePreferences()
  const { pinSidebar, isMobile, setOpenMobile } = useSidebar()
  const otherLocale = available.find((candidate) => candidate !== locale)

  const workspace = session?.workspace ?? null
  const name = workspace?.name ?? t("app.name")
  const meta = workspace
    ? t("shell.workspaceMeta", { role: t(`role.${workspace.role}`), count: workspace.member_count ?? 0 })
    : undefined
  const signedIn = session?.status === "authenticated" && session.user
  // Permissions decide what the sidebar offers: a page the role cannot read gets no entry.
  const navItems = session?.status === "authenticated" ? visibleNav(session.can) : DEFAULT_NAV

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="gap-1 group-data-[collapsible=icon]:items-center">
        {/* Sidebar keeps only workspace switch and nav; search lives in the top bars. */}
        <WorkspaceMenu name={name} meta={meta} onOpenChange={pinSidebar} />
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>{t("nav.workspace")}</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              {navItems.map((item) => (
                <SidebarMenuItem key={item.key}>
                  <SidebarMenuButton
                    asChild
                    isActive={active === item.key}
                    tooltip={t(item.labelKey)}
                    className="gap-0 p-0"
                  >
                    <a
                      href={`#/${item.key}`}
                      aria-current={active === item.key ? "page" : undefined}
                      onClick={() => {
                        if (isMobile) setOpenMobile(false)
                      }}
                    >
                      <SidebarIconSlot className={cn("text-ink-3", active === item.key && "text-terra")}>
                        <span className="relative grid place-items-center">
                          {item.icon}
                          {item.key === "topics" && showUnread ? (
                            <span className="absolute -right-1 -top-1 size-1.5 animate-pop rounded-full bg-brand-500 ring-2 ring-surface" />
                          ) : null}
                        </span>
                      </SidebarIconSlot>
                      <SidebarMenuLabel>
                        {t(item.labelKey)}
                        {item.key === "topics" && showUnread ? <span className="sr-only"> · {t("topics.unread")}</span> : null}
                      </SidebarMenuLabel>
                    </a>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>

      <SidebarFooter className="group-data-[collapsible=icon]:items-center">
        <AccountMenu
          name={signedIn ? session?.user?.display_name ?? "" : ""}
          email={signedIn ? session?.user?.email ?? "" : ""}
          avatar={signedIn ? session?.user?.avatar ?? "" : ""}
          signedIn={Boolean(signedIn)}
          onOpenChange={pinSidebar}
          theme={resolvedTheme}
          onToggleTheme={() => setTheme(resolvedTheme === "dark" ? "light" : "dark")}
          reduceMotion={reduceMotion}
          motion={motion}
          onToggleMotion={() => setReduceMotion(!reduceMotion)}
          onSignOut={() => void session?.signOut()}
          downloadUrl={desktopDownloadUrl}
        />
        {/* Desktop: theme/language icons form a fixed 44px column so collapsing or expanding never reflows; mobile Sheet stays horizontal. */}
        <div className={cn("flex gap-0.5", isMobile ? "flex-row items-center" : "w-11 flex-col items-center")}>
          <IconAction
            label={t("shell.theme")}
            onClick={() => setTheme(resolvedTheme === "dark" ? "light" : "dark")}
          >
            {resolvedTheme === "dark" ? <Moon className="ic" aria-hidden="true" /> : <Sun className="ic" aria-hidden="true" />}
          </IconAction>
          {otherLocale ? (
            <IconAction label={t("shell.language")} onClick={() => void setLocale(otherLocale)}>
              <span className="text-tiny font-semibold">{LOCALE_SHORT[otherLocale]}</span>
            </IconAction>
          ) : null}
        </div>
      </SidebarFooter>
    </Sidebar>
  )
}

/** Icon-only button: desktop hover shows a readable label; no Tooltip on the mobile Sheet (no hover, and the Tooltip layer swallows Esc). */
function IconAction({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  const { isMobile, state, hoverExpand } = useSidebar()
  const button = (
    <Button size="icon" variant="ghost" aria-label={label} onClick={onClick}>
      {children}
    </Button>
  )

  // In hover-expand mode the rail means the pointer is off the sidebar, so no tooltip (see SidebarMenuButton).
  if (isMobile || state === "expanded" || hoverExpand) return button

  return (
    <Tooltip>
      <TooltipTrigger asChild>{button}</TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  )
}

/** Menu panel width inside the sidebar: matches the trigger's width and left inset (232px - 12px × 2 padding - 1px border);
 * `min-w-0` overrides Menu's default 220px min-width. */
function useSidebarMenuWidth() {
  const { isMobile } = useSidebar()
  return isMobile ? "min-w-0 w-[231px]" : "min-w-0 w-[207px]"
}

/** Workspace switcher: lists workspaces visible to the user and offers "New workspace". */
function WorkspaceMenu({
  name,
  meta,
  onOpenChange,
}: {
  name: string
  meta?: string
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useI18n()
  const session = useOptionalSession()
  const workspaces = session?.workspaces ?? []
  const menuWidth = useSidebarMenuWidth()
  const { isMobile, setOpenMobile } = useSidebar()

  return (
    <Menu
      align="start"
      className="w-full"
      panelClassName={menuWidth}
      onOpenChange={onOpenChange}
      trigger={({ open }) => (
        <SidebarMenuButton
          aria-haspopup="menu"
          aria-expanded={open}
          aria-label={t("shell.workspaceSwitch")}
          tooltip={name}
          className="h-11 gap-0 p-0"
        >
          <SidebarIconSlot width="w-[50px]">
            <span className="grid size-[30px] place-items-center rounded-sm border border-line bg-surface">
              <LogoMark className="h-5 w-5" />
            </span>
          </SidebarIconSlot>
          <span className="min-w-0 flex-1 leading-[1.25] transition-opacity duration-200 ease-ease group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0">
            <b className="block truncate text-body-lg font-semibold leading-[1.25] text-ink">{name}</b>
            {meta ? (
              <span className="block truncate text-micro leading-[1.35] text-ink-3" title={meta}>
                {meta}
              </span>
            ) : null}
          </span>
          <ChevronDown
            className={cn(
              "ic flex-none text-ink-4 transition-opacity duration-200 ease-ease group-data-[collapsible=icon]:opacity-0",
              // In the drawer this row is the switch itself; a chevron would crowd the close button.
              isMobile && "hidden",
            )}
            aria-hidden="true"
          />
        </SidebarMenuButton>
      )}
    >
      {({ close }) => (
        <>
          <MenuLabel>{t("shell.workspaceSwitch")}</MenuLabel>
          {workspaces.map((item) => (
            <MenuItem
              key={item.id}
              active={item.id === session?.workspace?.id}
              icon={<LogoMark className="h-4 w-4" />}
              trailing={item.id === session?.workspace?.id ? <Check className="ic" aria-hidden="true" /> : t(`role.${item.role}`)}
              onSelect={() => {
                session?.selectWorkspace(item.id)
                close()
                if (isMobile) setOpenMobile(false)
              }}
            >
              {item.name}
            </MenuItem>
          ))}
          <MenuSeparator />
          <MenuItem
            icon={<Plus className="ic" aria-hidden="true" />}
            onSelect={() => {
              close()
              if (isMobile) setOpenMobile(false)
              navigate("new-workspace")
            }}
          >
            {t("shell.newWorkspace")}
          </MenuItem>
        </>
      )}
    </Menu>
  )
}

function AccountMenu({
  name,
  email,
  avatar,
  signedIn,
  onOpenChange,
  theme,
  onToggleTheme,
  reduceMotion,
  motion,
  onToggleMotion,
  onSignOut,
  downloadUrl,
}: {
  name: string
  email: string
  avatar: string
  signedIn: boolean
  onOpenChange: (open: boolean) => void
  theme: string
  onToggleTheme: () => void
  reduceMotion: boolean
  motion: string
  onToggleMotion: () => void
  onSignOut: () => void
  downloadUrl?: string
}) {
  const { t } = useI18n()
  const menuWidth = useSidebarMenuWidth()
  const desktop = desktopBridge()
  const { isMobile, setOpenMobile } = useSidebar()
  const { openDownload, fallbackModal } = useDesktopDownloadTrigger({ downloadUrl })
  const closeDrawer = () => {
    if (isMobile) setOpenMobile(false)
  }

  return (
    <>
      <Menu
      align="start"
      className="w-full"
      panelClassName={menuWidth}
      onOpenChange={onOpenChange}
      trigger={({ open }) => (
        <SidebarMenuButton
          aria-haspopup="menu"
          aria-expanded={open}
          aria-label={t("shell.account")}
          className="h-11 gap-0 p-0"
        >
          <SidebarIconSlot width="w-[50px]">
            <UserAvatar name={name || "?"} avatar={avatar} size={30} />
          </SidebarIconSlot>
          <span className="min-w-0 flex-1 leading-[1.2] transition-opacity duration-200 ease-ease group-data-[collapsible=icon]:pointer-events-none group-data-[collapsible=icon]:opacity-0">
            <b className="block truncate text-body font-semibold text-ink">{name || t("shell.account")}</b>
            {email ? <span className="block truncate text-micro text-ink-3">{email}</span> : null}
          </span>
        </SidebarMenuButton>
      )}
    >
      {({ close }) => (
        <>
          <MenuLabel>{email || t("shell.account")}</MenuLabel>
          <MenuItem
            icon={<Settings className="ic" aria-hidden="true" />}
            onSelect={() => {
              close()
              closeDrawer()
              navigate("settings/preferences")
            }}
          >
            {t("settings.nav.preferences")}
          </MenuItem>
          <MenuItem
            icon={<BookOpen className="ic" aria-hidden="true" />}
            onSelect={() => {
              close()
              closeDrawer()
              navigate("docs")
            }}
          >
            {t("shell.docs")}
          </MenuItem>
          <MenuItem
            icon={<Compass className="ic" aria-hidden="true" />}
            onSelect={() => {
              close()
              closeDrawer()
              navigate("settings/guides")
            }}
          >
            {t("guide.menu.entry")}
          </MenuItem>
          {desktop ? (
            <MenuItem
              icon={<MonitorDown className="ic" aria-hidden="true" />}
              trailing={`v${desktop.version}`}
              onSelect={() => {
                close()
                void desktop.checkForUpdates()
              }}
            >
              {t("desktop.checkUpdates")}
            </MenuItem>
          ) : downloadUrl ? (
            <MenuItem
              icon={<MonitorDown className="ic" aria-hidden="true" />}
              onSelect={() => {
                close()
                closeDrawer()
                openDownload()
              }}
            >
              {t("desktop.download")}
            </MenuItem>
          ) : null}
          <MenuItem
            icon={theme === "dark" ? <Moon className="ic" aria-hidden="true" /> : <Sun className="ic" aria-hidden="true" />}
            trailing={t(theme === "dark" ? "settings.theme.dark" : "settings.theme.light")}
            onSelect={onToggleTheme}
          >
            {t("settings.theme.title")}
          </MenuItem>
          <MenuItem
            icon={motion === "reduced" ? <Play className="ic" aria-hidden="true" /> : <Pause className="ic" aria-hidden="true" />}
            trailing={reduceMotion ? t("gent.motionReduce") : t("gent.motionFull")}
            onSelect={onToggleMotion}
          >
            {t("settings.motion.title")}
          </MenuItem>
          {signedIn ? (
            <>
              <MenuSeparator />
              <MenuItem
                icon={<LogOut className="ic" aria-hidden="true" />}
                onSelect={() => {
                  close()
                  onSignOut()
                }}
              >
                {t("shell.signOut")}
              </MenuItem>
            </>
          ) : null}
        </>
      )}
      </Menu>
      {fallbackModal}
    </>
  )
}

/**
 * The single post-login page skeleton: header (optional tabs) stays fixed, only content scrolls.
 *
 * Pages describe their title, actions and tabs via `header` / `tabs` instead of composing
 * `PagePad + h1 + Tabs` themselves or choosing their own scroll container.
 * When `resetKey` changes (tab, settings section, entity switch) content scrolls back to top; the header is unaffected.
 */
export function PageScaffold({
  header,
  tabs,
  wide = false,
  bleed = false,
  fill = false,
  resetKey,
  children,
}: {
  /** Fixed header: toolbar (filters and actions) or entity info. */
  header?: ReactNode
  /** Tab strip below the header; switching tabs replaces only the content area. */
  tabs?: ReactNode
  /** Content width: 1360px when `wide`, otherwise 1180px (matches `PagePad`). */
  wide?: boolean
  /** Full-width content: no centered max-width, only the page gutter. */
  bleed?: boolean
  /** Gives the whole area below the header to the page; children scroll their own regions. */
  fill?: boolean
  /** Content reset key: scrolls back to top when it changes. */
  resetKey?: string
  children: ReactNode
}) {
  const scrollRef = useRef<HTMLDivElement | null>(null)
  const framed = Boolean(header || tabs)
  const width = bleed ? "w-full" : wide ? "max-w-[1360px]" : "max-w-[1180px]"
  const gutter = bleed ? "px-3.5 desk:px-5" : "px-3.5 desk:px-7"
  const margin = bleed ? undefined : "mx-auto"

  useLayoutEffect(() => {
    const node = scrollRef.current
    if (node) node.scrollTop = 0
  }, [resetKey])

  return (
    <div className="flex h-full min-h-0 flex-col" data-page-scaffold="">
      {framed ? (
        <div className="flex-none">
          <div className={cn("flex flex-col pb-3 pt-4 desk:pb-4 desk:pt-6", margin, gutter, width)}>
            {header}
            {tabs}
          </div>
        </div>
      ) : null}
      <div
        ref={scrollRef}
        data-page-scroll=""
        className={cn(
          "min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-contain desk:[scrollbar-gutter:stable]",
          framed ? undefined : "pt-4 desk:pt-6",
          fill && "desk:overflow-hidden",
        )}
      >
        <div
          className={cn(
            "pb-[calc(2.5rem+var(--safe-bottom))] desk:pb-12",
            margin,
            gutter,
            width,
            fill && "desk:flex desk:h-full desk:min-h-0 desk:flex-col desk:pb-6 desk:pt-4",
          )}
        >
          {children}
        </div>
      </div>
    </div>
  )
}

/** Page padding container (prototype `.page-pad`). Used by full pages without a declared header (onboarding, status). */
export function PagePad({ children, className, wide = false }: { children: ReactNode; className?: string; wide?: boolean }) {
  return (
    <div className={cn("mx-auto px-3.5 pb-[calc(2.5rem+var(--safe-bottom))] pt-4 desk:px-7 desk:pb-12 desk:pt-6", wide ? "max-w-[1360px]" : "max-w-[1180px]", className)}>
      {children}
    </div>
  )
}

/**
 * Page toolbar: filters on the left, actions on the right, in one row.
 *
 * Pages no longer carry a big title or description — the active section comes from the
 * sidebar and breadcrumbs; the toolbar holds only what to view (search, filters, scope)
 * and what to do (action buttons). Spacing comes from `PageScaffold`'s fixed region.
 *
 * Mobile never wraps or overlaps: row one holds the search box (auto-shrinking) and actions,
 * row two holds the filter strip (horizontal scroll). With no search box, filters take row one
 * and actions move to the right end of row two.
 */
export function PageToolbar({
  search,
  filters,
  actions,
}: {
  /** Search box; on mobile shares row one with actions and auto-shrinks. */
  search?: ReactNode
  /** Filters (segments, dropdowns, view switches); on mobile takes its own row and scrolls horizontally. */
  filters?: ReactNode
  /** Action buttons; right-aligned on mobile, wrapping without overflowing. */
  actions?: ReactNode
}) {
  const hasSearch = Boolean(search)
  const hasFilters = Boolean(filters)

  return (
    <div
      className="flex flex-wrap items-center gap-2 desk:flex-nowrap desk:items-center desk:gap-x-3"
      data-page-toolbar=""
    >
      {hasSearch ? (
        <div
          className="order-1 min-w-0 flex-1 basis-[180px] desk:order-none desk:w-[240px] desk:flex-none"
          data-page-toolbar-search=""
        >
          {search}
        </div>
      ) : null}
      {/* DOM order stays search → filters → actions; mobile uses order to move actions next to search and push filters to row two. */}
      {hasFilters ? (
        <div
          data-page-toolbar-filters=""
          className="strip-scroll order-3 -mx-3.5 flex w-[calc(100%+1.75rem)] min-w-0 flex-nowrap items-center gap-2 overflow-x-auto px-3.5 [&>*]:max-w-none [&>*]:shrink-0 desk:order-none desk:mx-0 desk:w-auto desk:flex-1 desk:flex-wrap desk:overflow-visible desk:px-0 desk:[&>*]:max-w-full"
        >
          {filters}
        </div>
      ) : null}
      {actions ? (
        <div
          data-page-toolbar-actions=""
          className="order-2 ml-auto flex max-w-full flex-wrap items-center justify-end gap-2 desk:order-none desk:shrink-0"
        >
          {actions}
        </div>
      ) : null}
    </div>
  )
}

export { usePageCrumb }
