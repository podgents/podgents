import { Fragment, lazy, Suspense, useCallback, useMemo, useState, type ReactNode } from "react"
import {
  BookOpen,
  Check,
  ChevronDown,
  Compass,
  LogOut,
  Menu as MenuIcon,
  MonitorDown,
  Moon,
  Pause,
  Play,
  Plus,
  Search,
  Settings,
  Sun,
} from "lucide-react"

import { LogoMark } from "@/components/brand/Logo"
import { CrumbContext, useCrumbEntity, usePageCrumb } from "@/components/shell/crumbs"
import { useCommandShortcut } from "@/components/shell/CommandRegistryContext"
import { NotificationBell } from "@/components/shell/NotificationBell"
import { PagePad, PageScaffold, PageToolbar } from "@/components/shell/PageScaffold"
import { DEFAULT_NAV, visibleNav } from "@/components/shell/nav"
import { NewTopicButton } from "@/components/shell/NewTopicButton"
import { Button } from "@/components/ui/button"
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
import { useOptionalBotDock } from "@/providers/botDock"
import { useDesktopDownloadTrigger } from "@/providers/desktopDownload"
import { useOptionalNotifications } from "@/providers/notifications"
import { usePreferences } from "@/providers/preferences"
import { useOptionalTopicDrawer } from "@/providers/topicDrawer"
import { useUnread } from "@/providers/unread"

const LazyCommandPalette = lazy(() =>
  import("@/components/shell/CommandPalette").then((module) => ({ default: module.CommandPalette })),
)
const LazyBotDrawer = lazy(() =>
  import("@/components/shell/BotDock").then((module) => ({ default: module.BotDrawer })),
)
const LazyTopbarBotDock = lazy(() =>
  import("@/components/shell/BotDock").then((module) => ({ default: module.TopbarBotDock })),
)
const LazyNotificationDrawer = lazy(() =>
  import("@/components/shell/NotificationCenter").then((module) => ({ default: module.NotificationDrawer })),
)
const LazyTopicDrawer = lazy(() =>
  import("@/components/shell/TopicDrawer").then((module) => ({ default: module.TopicDrawer })),
)
const LazyDesktopLiveStageProvider = lazy(() =>
  import("@/components/shell/DesktopLiveStageHost").then((module) => ({ default: module.DesktopLiveStageProvider })),
)
const LazyTopbarLiveStagePill = lazy(() =>
  import("@/components/shell/DesktopLiveStageHost").then((module) => ({ default: module.TopbarLiveStagePill })),
)
const LazyForegroundRequestToastHost = lazy(() =>
  import("@/components/shell/DesktopLiveStageHost").then((module) => ({ default: module.ForegroundRequestToastHost })),
)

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
 * Heavy overlays (CommandPalette, BotDock, TopicDrawer, NotificationDrawer, DesktopLiveStage)
 * load on demand so opening the workspace stays lightweight.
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
  const { entity, setEntity } = useCrumbEntity(routeKey)
  const { t } = useI18n()
  const isDesktop = Boolean(desktopBridge())
  const botDock = useOptionalBotDock()
  const topicDrawer = useOptionalTopicDrawer()
  const notifications = useOptionalNotifications()

  useCommandShortcut(useCallback(() => setPaletteOpen(true), []))

  const crumbStore = useMemo(() => ({ routeKey, setEntity }), [routeKey, setEntity])
  const trail = useMemo(() => [...crumbs, ...entity], [crumbs, entity])
  const hasBots = (botDock?.bots.length ?? 0) > 0
  const showBotDrawer = Boolean(botDock?.open || botDock?.activeBotId)
  const showTopicDrawer = Boolean(topicDrawer?.topicId)
  const showNotificationDrawer = Boolean(notifications?.open || paletteOpen)

  const shellContent = (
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
            <TopbarSearch onClick={() => setPaletteOpen(true)} />
            {isDesktop ? (
              <Suspense fallback={null}>
                <LazyTopbarLiveStagePill />
              </Suspense>
            ) : null}
            {hasBots ? (
              <Suspense fallback={null}>
                <LazyTopbarBotDock />
              </Suspense>
            ) : null}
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
          {isDesktop ? (
            <Suspense fallback={null}>
              <LazyTopbarLiveStagePill compact />
            </Suspense>
          ) : null}
          {hasBots ? (
            <Suspense fallback={null}>
              <LazyTopbarBotDock compact />
            </Suspense>
          ) : null}
          <NotificationBell />
          <NewTopicButton iconOnly />
          <Button size="icon" variant="ghost" aria-label={t("cmdk.open")} onClick={() => setPaletteOpen(true)}>
            <Search className="ic" aria-hidden="true" />
          </Button>
        </header>

        <div className="min-h-0 flex-1 overflow-auto">{children}</div>
        {isDesktop ? (
          <Suspense fallback={null}>
            <LazyForegroundRequestToastHost />
          </Suspense>
        ) : null}
      </SidebarInset>

      {paletteOpen ? (
        <Suspense fallback={null}>
          <LazyCommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} />
        </Suspense>
      ) : null}
      {showNotificationDrawer ? (
        <Suspense fallback={null}>
          <LazyNotificationDrawer />
        </Suspense>
      ) : null}
      {showBotDrawer ? (
        <Suspense fallback={null}>
          <LazyBotDrawer />
        </Suspense>
      ) : null}
      {showTopicDrawer ? (
        <Suspense fallback={null}>
          <LazyTopicDrawer />
        </Suspense>
      ) : null}
    </SidebarProvider>
  )

  return (
    <CrumbContext.Provider value={crumbStore}>
      {isDesktop ? (
        <Suspense fallback={shellContent}>
          <LazyDesktopLiveStageProvider>{shellContent}</LazyDesktopLiveStageProvider>
        </Suspense>
      ) : (
        shellContent
      )}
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

function IconAction({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  const { isMobile, state, hoverExpand } = useSidebar()
  const button = (
    <Button size="icon" variant="ghost" aria-label={label} onClick={onClick}>
      {children}
    </Button>
  )

  if (isMobile || state === "expanded" || hoverExpand) return button

  return (
    <Tooltip>
      <TooltipTrigger asChild>{button}</TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  )
}

function useSidebarMenuWidth() {
  const { isMobile } = useSidebar()
  return isMobile ? "min-w-0 w-[231px]" : "min-w-0 w-[207px]"
}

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

export { PagePad, PageScaffold, PageToolbar, usePageCrumb }
