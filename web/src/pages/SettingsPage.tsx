import { useEffect, useRef, useState } from "react";
import { Bell, Bot, Compass, Cpu, Gauge, GitBranch, KeyRound, Laptop, List, Plug, ScrollText, Search, Settings2, ShieldCheck, SlidersHorizontal, Sparkles, Users } from "lucide-react";

import { PageScaffold, PageToolbar } from "@/components/shell/AppShell";
import { AuditLogsPane } from "@/components/settings/AuditLogsPane";
import { ConnectionsPane } from "@/components/settings/ConnectionsPane";
import { CredentialsPane } from "@/components/settings/CredentialsPane";
import { DesktopPane } from "@/components/settings/DesktopPane";
import { DirectModelsPane } from "@/components/settings/DirectModelsPane";
import { FieldsPane } from "@/components/settings/FieldsPane";
import { GuidesPane } from "@/components/settings/GuidesPane";
import { MembersPane } from "@/components/settings/MembersPane";
import { ModelServicePane } from "@/components/settings/ModelServicePane";
import { ModelUsagePane } from "@/components/settings/ModelUsagePane";
import { NotificationsPane } from "@/components/settings/NotificationsPane";
import { PreferencesPane } from "@/components/settings/PreferencesPane";
import { RepositoriesPane } from "@/components/settings/RepositoriesPane";
import { RolesPane } from "@/components/settings/RolesPane";
import { SkillsLibrary } from "@/components/settings/SkillsLibrary";
import { WorkspacePane } from "@/components/settings/WorkspacePane";
import { RolePill } from "@/components/settings/MembersPane";
import { MemberCell } from "@/components/settings/shared";
import { ErrorNotice } from "@/components/ErrorNotice";
import { EmptyHint } from "@/components/ui/empty";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { useToast } from "@/components/ui/toast";
import { useApps } from "@/hooks/useDelivery";
import { updateMember } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { memberName } from "@/components/settings/shared";
import type { Member } from "@/lib/identity";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatePanel } from "@/components/ui/state-panel";
import { useMembers } from "@/hooks/useMembers";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceHash, type SettingsSection } from "@/lib/router";
import { useSession } from "@/lib/session";
import { desktopBridge } from "@/lib/desktop";
import { cn } from "@/lib/cn";

const SECTIONS: { key: SettingsSection; icon: typeof Users; permissions?: string[]; desktopOnly?: boolean }[] = [
  // Desktop cards only exist inside the shell; a browser cannot update or run a local runtime.
  { key: "desktop", icon: Laptop, desktopOnly: true },
  { key: "preferences", icon: SlidersHorizontal },
  // Onboarding guides are personal and available to every member.
  { key: "guides", icon: Compass },
  // Personal notification switches need no workspace permission.
  { key: "notifications", icon: Bell },
  // Automation credentials manage only yourself and need no workspace permission.
  { key: "credentials", icon: ShieldCheck },
  {
    key: "members",
    icon: Users,
    permissions: [
      "workspace.member.invite",
      "workspace.member.grant_app",
      "workspace.member.role",
      "workspace.member.remove",
    ],
  },
  { key: "apps", icon: KeyRound, permissions: ["workspace.member.grant_app"] },
  { key: "roles", icon: ShieldCheck, permissions: ["workspace.role.manage"] },
  // Connections, skills and fields are readable by members; their write entry points follow the manage point.
  { key: "connections", icon: Plug },
  { key: "skills", icon: Sparkles },
  { key: "fields", icon: List },
  { key: "repositories", icon: GitBranch, permissions: ["workspace.repo.read"] },
  // The model endpoint is part of workspace settings and is edited by the superadmin.
  { key: "modelService", icon: Bot, permissions: ["workspace.settings.update"] },
  { key: "directModels", icon: Cpu, permissions: ["workspace.settings.update"] },
  { key: "modelUsage", icon: Gauge, permissions: ["workspace.settings.update"] },
  { key: "audit", icon: ScrollText, permissions: ["workspace.audit.read"] },
  { key: "workspace", icon: Settings2, permissions: ["workspace.settings.update"] },
];

/** Sections the role can open; an entry with several points needs any one of them. */
export function visibleSettingsSections(
  can: (point: string) => boolean,
  options: { desktop: boolean },
): SettingsSection[] {
  return SECTIONS.filter(
    (entry) =>
      (!entry.desktopOnly || options.desktop) &&
      (!entry.permissions || entry.permissions.some((point) => can(point))),
  ).map((entry) => entry.key);
}

/**
 * Settings page.
 *
 * Personal preferences are open to all members; member management, app grants, roles, repositories
 * and workspace settings follow permission points. A section the role cannot open is left out of the
 * list and its address falls back to the first section the role can use.
 * Data comes from real endpoints; app grants use the real app catalog.
 */
export function SettingsPage({ section }: { section: SettingsSection }) {
  const { t } = useI18n();
  const session = useSession();
  const { can } = session;
  const [query, setQuery] = useState("");
  // Sections are many, so search filters only the left column.
  const keyword = query.trim().toLowerCase();
  const desktop = desktopBridge() !== null;
  const allowed = visibleSettingsSections(can, { desktop });
  const visibleSections = SECTIONS.filter(
    (entry) =>
      allowed.includes(entry.key) &&
      (!keyword || t(`settings.nav.${entry.key}`).toLowerCase().includes(keyword)),
  );
  const allowedSection = allowed.includes(section);
  const fallback = allowed[0];
  const currentSection = allowedSection ? section : fallback;

  // A role without this section falls back to its first section instead of showing a locked pane.
  useEffect(() => {
    if (!fallback || allowedSection) return;
    replaceHash(`settings/${fallback}`);
  }, [allowedSection, fallback]);

  // On narrow screens the section list is horizontal; scroll the active item into view.
  const navRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    const active = navRef.current?.querySelector<HTMLElement>('[aria-current="page"]');
    active?.scrollIntoView({ inline: "center", block: "nearest" });
  }, [currentSection]);

  return (
    <>
      <PageScaffold
        resetKey={currentSection}
        fill
        header={
          <PageToolbar
            search={
              <div className="relative w-full desk:w-[200px]">
                <Search className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-3" aria-hidden="true" />
                <Input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder={t("settings.search")}
                  aria-label={t("settings.search")}
                  className="pl-8"
                />
              </div>
            }
          />
        }
      >
        <div className="grid gap-6 desk:min-h-0 desk:flex-1 desk:grid-cols-[200px_minmax(0,1fr)]">
          <nav
            ref={navRef}
            data-guide="settings-nav"
            aria-label={t("nav.settings")}
            className="strip-scroll -mx-4 flex gap-0.5 overflow-x-auto overscroll-x-contain px-4 pb-1 desk:mx-0 desk:min-h-0 desk:flex-col desk:overflow-y-auto desk:overscroll-contain desk:px-0 desk:pb-0 desk:pr-1"
          >
            {visibleSections.length === 0 ? (
              <span className="px-3 py-[7px] text-small text-ink-3">{t("settings.noMatch")}</span>
            ) : null}
            {visibleSections.map((entry) => {
              const Icon = entry.icon;
              const active = entry.key === currentSection;
              return (
                <button
                  key={entry.key}
                  type="button"
                  data-guide={entry.key === "guides" ? "settings-guides-nav" : undefined}
                  aria-current={active ? "page" : undefined}
                  onClick={() => navigate(`settings/${entry.key}`)}
                  className={cn(
                    "flex flex-none items-center gap-2.5 whitespace-nowrap rounded-sm px-3 py-[7px] text-left text-base-lg transition-colors duration-150",
                    active
                      ? "bg-surface font-semibold text-ink shadow-[inset_0_0_0_1px_var(--line)]"
                      : "text-ink-2 hover:bg-surface-3 hover:text-ink",
                  )}
                >
                  <Icon className={cn("ic", active ? "text-terra" : "text-ink-3")} aria-hidden="true" />
                  <span className="flex-1">{t(`settings.nav.${entry.key}`)}</span>
                </button>
              );
            })}
          </nav>

          <div className="flex min-w-0 flex-col gap-4 [&>*]:shrink-0 desk:min-h-0 desk:overflow-y-auto desk:overscroll-contain desk:pr-1">
            {currentSection === "desktop" ? (
              desktop ? (
                <DesktopPane />
              ) : (
                <Card>
                  <StatePanel kind="unavailable" title={t("settings.desktop.unavailable")} />
                </Card>
              )
            ) : null}
            {currentSection === "preferences" ? <PreferencesPane /> : null}
            {currentSection === "guides" ? <GuidesPane /> : null}
            {currentSection === "notifications" ? <NotificationsPane /> : null}
            {currentSection === "credentials" ? <CredentialsPane /> : null}
            {currentSection === "members" ? <MembersPane /> : null}
            {currentSection === "apps" ? <AppsPane /> : null}
            {currentSection === "roles" ? <RolesPane /> : null}
            {currentSection === "connections" ? <ConnectionsPane /> : null}
            {currentSection === "skills" ? <SkillsLibrary /> : null}
            {currentSection === "fields" ? <FieldsPane /> : null}
            {currentSection === "repositories" ? <RepositoriesPane /> : null}
            {currentSection === "modelService" ? <ModelServicePane /> : null}
            {currentSection === "directModels" ? <DirectModelsPane /> : null}
            {currentSection === "modelUsage" ? <ModelUsagePane /> : null}
            {currentSection === "audit" ? <AuditLogsPane /> : null}
            {currentSection === "workspace" ? <WorkspacePane /> : null}
          </div>
        </div>
      </PageScaffold>
    </>
  );
}

/**
 * App grants: the result comes from `app_ids` on the member, the catalog from real apps.
 * Admins and owners hold every app by role; only regular members are granted per app.
 */
function AppsPane() {
  const { t } = useI18n();
  const session = useSession();
  const { members, loading, failure, reload } = useMembers(session.config);
  const apps = useApps(session.config);
  const { toast } = useToast();
  const [editing, setEditing] = useState<Member | null>(null);
  const [saving, setSaving] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const appNames = new Map((apps.data ?? []).map((app) => [app.id, app.name]));
  const canManage = session.can("workspace.member.grant_app");

  const save = async (appIds: string[]) => {
    if (!editing) return;
    setSaving(true);
    setActionFailure(null);
    try {
      await updateMember(session.config, session.workspace?.id ?? "", editing.user_id, appIds, editing.version);
      toast({ message: t("settings.apps.updated", { name: memberName(editing) }) });
      setEditing(null);
      reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>{t("settings.apps.title")}</CardTitle>
        <span className="ml-auto text-mini text-ink-3">{t("settings.apps.count", { count: apps.data?.length ?? 0 })}</span>
      </CardHeader>
      {failure ? (
        <div className="p-4">
          <ErrorNotice failure={failure} onRetry={reload} />
        </div>
      ) : loading ? (
        <StatePanel kind="loading" title={t("common.loading")} />
      ) : (apps.data ?? []).length === 0 ? (
        <StatePanel
          kind="empty"
          title={t("settings.apps.noApps")}
          action={
            <Button size="sm" variant="primary" onClick={() => navigate("apps")}>
              {t("apps.new")}
            </Button>
          }
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("settings.members.col.member")}</TableHead>
              <TableHead>{t("settings.members.col.grants")}</TableHead>
              <TableHead>{t("settings.members.col.role")}</TableHead>
              <TableHead className="w-12 text-right">
                <span className="sr-only">{t("settings.members.actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {members.map((member) => (
              <TableRow key={member.user_id}>
                <TableCell>
                  <MemberCell member={member} self={member.user_id === session.user?.id} />
                </TableCell>
                <TableCell className="text-small text-ink-2">
                  {member.role !== "member" ? (
                    t("settings.members.grants.all")
                  ) : member.app_ids.length === 0 ? (
                    <span className="text-ink-4">{t("settings.members.grants.none")}</span>
                  ) : (
                    <span className="flex flex-wrap gap-1">
                      {member.app_ids.map((id) => (
                        <EntityLink key={id} kind="app" id={id} name={appNames.get(id) ?? id.slice(0, 8)} variant="chip" />
                      ))}
                    </span>
                  )}
                </TableCell>
                <TableCell>
                  <RolePill role={member.role} />
                </TableCell>
                <TableCell className="text-right">
                  {canManage && member.user_id !== session.user?.id && member.role === "member" ? (
                    <Button size="sm" variant="ghost" onClick={() => setEditing(member)}>
                      {t("settings.apps.edit")}
                    </Button>
                  ) : null}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {actionFailure ? (
        <div className="p-3">
          <ErrorNotice failure={actionFailure} />
        </div>
      ) : null}

      <MemberGrantsDialog
        member={editing}
        apps={apps.data ?? []}
        saving={saving}
        onClose={() => setEditing(null)}
        onSave={(ids) => void save(ids)}
      />
    </Card>
  );
}

/** Per-app grant: only existing apps can be granted, with no free-form id entry. */
function MemberGrantsDialog({
  member,
  apps,
  saving,
  onClose,
  onSave,
}: {
  member: Member | null;
  apps: { id: string; name: string }[];
  saving: boolean;
  onClose: () => void;
  onSave: (appIds: string[]) => void;
}) {
  const { t } = useI18n();
  const [selected, setSelected] = useState<string[]>([]);
  const [query, setQuery] = useState("");

  useEffect(() => {
    setSelected(member?.app_ids ?? []);
    setQuery("");
  }, [member]);

  const visible = apps.filter((app) => app.name.toLowerCase().includes(query.trim().toLowerCase()));

  return (
    <Modal
      open={Boolean(member)}
      onClose={onClose}
      parent={t("nav.settings")}
      title={t("settings.apps.dialogTitle")}
      description={member ? memberName(member) : undefined}
      footer={
        <>
          <Button onClick={onClose} disabled={saving}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => onSave(selected)} disabled={saving}>
            {saving ? t("common.saving") : t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        <div className="relative">
          <Search className="ic pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("apps.search")}
            aria-label={t("apps.search")}
            className="h-8 pl-8 text-mini"
          />
        </div>
        <div className="max-h-[280px] overflow-y-auto rounded-[10px] border border-line">
          {visible.length === 0 ? (
            <EmptyHint className="py-4" title={t("apps.noMatch.title")} />
          ) : (
            visible.map((app) => (
              <label key={app.id} className="flex cursor-pointer items-center gap-2.5 border-b border-line-soft px-3 py-2 text-small last:border-b-0 hover:bg-surface-2">
                <Checkbox
                  checked={selected.includes(app.id)}
                  onCheckedChange={() =>
                    setSelected((current) =>
                      current.includes(app.id) ? current.filter((id) => id !== app.id) : [...current, app.id],
                    )
                  }
                  aria-label={app.name}
                />
                <span className="min-w-0 flex-1 truncate">{app.name}</span>
              </label>
            ))
          )}
        </div>
        <div className="text-tiny text-ink-3">{t("settings.apps.dialogHint")}</div>
      </div>
    </Modal>
  );
}
