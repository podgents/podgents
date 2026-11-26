import { useEffect, useState, type FormEvent } from "react";
import { KeyRound, MoreHorizontal, Plus } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Pill } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import {
  createConnection,
  deleteConnection,
  listConnections,
  updateConnection,
  type ClientConfig,
} from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import type { Connection, ConnectionKind, SecretOperation } from "@/lib/identity";

const KINDS: ConnectionKind[] = ["git", "registry", "mcp", "smtp"];

function useConnections(config: ClientConfig) {
  const [items, setItems] = useState<Connection[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (!config.workspaceId || !config.token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    listConnections(config, config.workspaceId, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setItems(result);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "unavailable",
                message_key: "error.unavailable",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
        setLoading(false);
      });
    return () => controller.abort();
  }, [config.workspaceId, config.token, config.baseUrl, tick]);

  // Minimum skeleton display duration: avoid a flash on fast requests.
  const loadingVisible = useMinimumVisible(loading);
  return { items, loading: loadingVisible, failure, reload: () => setTick((value) => value + 1) };
}

/**
 * Shared connections.
 *
 * Secrets are write-only: the list shows only "configured + version"; edit intent is expressed
 * explicitly via keep / set / clear, and writing back a masked value is rejected by the server
 * (`invalid_argument` + `masked_value`).
 */
export function ConnectionsPane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const { items, loading, failure, reload } = useConnections(session.config);
  // Read is available to members, write to admins: the UI only decides whether to show edit
  // entry points; the server remains the sole authority.
  const canManage = session.can("workspace.connection.manage");

  const [editing, setEditing] = useState<Connection | "new" | null>(null);
  const [deleting, setDeleting] = useState<Connection | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);

  return (
    <>
      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>{t("settings.connections.title")}</CardTitle>
          <div className="ml-auto">
            {canManage ? (
              <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                <Plus className="ic" aria-hidden="true" />
                {t("settings.connections.add")}
              </Button>
            ) : null}
          </div>
        </CardHeader>

        {actionFailure ? (
          <div className="px-4 pt-3">
            <ErrorNotice failure={actionFailure} onRetry={reload} />
          </div>
        ) : null}

        {failure ? (
          <div className="p-4">
            <ErrorNotice failure={failure} onRetry={reload} />
          </div>
        ) : loading ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : items.length === 0 ? (
          <StatePanel
            kind="empty"
            title={t("settings.connections.empty")}
            prop="bubble"
            size="sm"
            className="py-6"
            action={
              canManage ? (
                <Button size="sm" variant="primary" onClick={() => setEditing("new")}>
                  <Plus className="ic" aria-hidden="true" />
                  {t("settings.connections.add")}
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("settings.connections.col.connection")}</TableHead>
                <TableHead>{t("settings.connections.col.endpoint")}</TableHead>
                <TableHead>{t("settings.connections.col.secret")}</TableHead>
                {canManage ? (
                  <TableHead className="w-12 text-right">
                    <span className="sr-only">{t("common.more")}</span>
                  </TableHead>
                ) : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((connection) => (
                <TableRow key={connection.id}>
                  <TableCell>
                    <div className="flex items-center gap-2.5">
                      <span className="grid h-7 w-7 flex-none place-items-center rounded-[9px] bg-sage-100 text-brand-500">
                        <KeyRound className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </span>
                      <div className="min-w-0">
                        <b className="block truncate text-body font-semibold text-ink">{connection.name}</b>
                        <span className="text-micro text-ink-4">{t(`settings.connections.kind.${connection.kind}`)}</span>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell className="max-w-[280px] truncate font-mono text-small text-ink-3">{connection.endpoint || "—"}</TableCell>
                  <TableCell>
                    {connection.secret_configured ? (
                      <div className="flex flex-col gap-0.5">
                        <Pill tone="ok">{t("settings.connections.secretConfigured")}</Pill>
                        {connection.updated_at ? (
                          <span className="text-micro text-ink-4">{format.dateTime(connection.updated_at)}</span>
                        ) : null}
                      </div>
                    ) : (
                      <span className="text-small text-ink-4">{t("settings.connections.secretNone")}</span>
                    )}
                  </TableCell>
                  {canManage ? (
                  <TableCell className="text-right">
                    <Menu
                      align="end"
                      className="inline-block"
                      panelClassName="w-[176px]"
                      trigger={({ open }) => (
                        <Button size="icon" variant="ghost" aria-label={t("common.more")} aria-expanded={open}>
                          <MoreHorizontal className="ic" aria-hidden="true" />
                        </Button>
                      )}
                    >
                      {({ close }) => (
                        <>
                          <MenuLabel>{connection.name}</MenuLabel>
                          <MenuItem
                            icon={<KeyRound className="ic" aria-hidden="true" />}
                            onSelect={() => {
                              close();
                              setEditing(connection);
                            }}
                          >
                            {t("common.edit")}
                          </MenuItem>
                          <MenuSeparator />
                          <MenuItem
                            onSelect={() => {
                              close();
                              setDeleting(connection);
                            }}
                          >
                            {t("common.delete")}
                          </MenuItem>
                        </>
                      )}
                    </Menu>
                  </TableCell>
                  ) : null}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Card>

      <ConnectionDialog
        open={editing !== null}
        connection={editing === "new" ? null : editing}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null);
          reload();
        }}
      />

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("settings.connections.deleteTitle", { name: deleting?.name ?? "" })}
        body={t("settings.connections.deleteBody")}
        confirmLabel={t("common.delete")}
        danger
        busy={busy}
        failure={actionFailure}
        onConfirm={async () => {
          if (!deleting) return;
          setBusy(true);
          setActionFailure(null);
          try {
            await deleteConnection(session.config, session.workspace?.id ?? "", deleting.id);
            toast({ message: t("settings.connections.deleted", { name: deleting.name }) });
            setDeleting(null);
            reload();
          } catch (error) {
            setActionFailure(error instanceof ApiFailure ? error : null);
          } finally {
            setBusy(false);
          }
        }}
      />
    </>
  );
}

function ConnectionDialog({
  open,
  connection,
  onClose,
  onSaved,
}: {
  open: boolean;
  connection: Connection | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [kind, setKind] = useState<ConnectionKind>("git");
  const [name, setName] = useState("");
  const [endpoint, setEndpoint] = useState("");
  const [secret, setSecret] = useState("");
  const [operation, setOperation] = useState<SecretOperation>("keep");
  const [busy, setBusy] = useState(false);
  // Minimum spinner display duration while saving.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [invalid, setInvalid] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setKind(connection?.kind ?? "git");
    setName(connection?.name ?? "");
    setEndpoint(connection?.endpoint ?? "");
    setSecret("");
    setOperation(connection?.secret_configured ? "keep" : "set");
    setFailure(null);
    setInvalid(null);
  }, [open, connection]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!name.trim()) {
      setInvalid(t("newWorkspace.nameRequired"));
      return;
    }
    if (operation === "set" && !secret) {
      setInvalid(t("settings.connections.secretRequired"));
      return;
    }
    setInvalid(null);
    setFailure(null);
    setBusy(true);
    try {
      if (connection) {
        await updateConnection(
          session.config,
          session.workspace?.id ?? "",
          connection.id,
          {
            name: name.trim(),
            endpoint: endpoint.trim(),
            secret_operation: operation,
            ...(operation === "set" ? { secret } : {}),
          },
          connection.version,
        );
        toast({ message: t("settings.connections.saved", { name: name.trim() }) });
      } else {
        await createConnection(session.config, session.workspace?.id ?? "", {
          kind,
          name: name.trim(),
          endpoint: endpoint.trim(),
          ...(secret ? { secret } : {}),
        });
        toast({ message: t("settings.connections.saved", { name: name.trim() }) });
      }
      onSaved();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.settings")}
      title={connection ? t("settings.connections.edit") : t("settings.connections.add")}
      description={t("settings.connections.secretHint")}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button type="submit" form="connection-form" variant="primary" disabled={busyVisible}>
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="connection-form" onSubmit={submit} className="flex flex-col gap-3.5">
        <div className="grid gap-3.5 desk:grid-cols-2">
          <FormField label={t("settings.connections.kind")} htmlFor="connection-kind">
            <Select value={kind} disabled={Boolean(connection)} onValueChange={(next) => setKind(next as ConnectionKind)}>
              <SelectTrigger id="connection-kind">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {KINDS.map((item) => (
                    <SelectItem key={item} value={item}>
                      {t(`settings.connections.kind.${item}`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
          <FormField label={t("settings.connections.name")} htmlFor="connection-name">
            <Input id="connection-name" value={name} maxLength={80} onChange={(event) => setName(event.target.value)} />
          </FormField>
        </div>
        <FormField label={t("settings.connections.endpoint")} htmlFor="connection-endpoint">
          <Input
            id="connection-endpoint"
            value={endpoint}
            maxLength={2048}
            placeholder={t("settings.connections.endpointPlaceholder")}
            onChange={(event) => setEndpoint(event.target.value)}
          />
        </FormField>
        {connection ? (
          <FormField label={t("settings.connections.secret")} htmlFor="connection-secret-op">
            <Select value={operation} onValueChange={(next) => setOperation(next as SecretOperation)}>
              <SelectTrigger id="connection-secret-op">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="keep">{t("settings.connections.secretKeep")}</SelectItem>
                  <SelectItem value="set">{t("settings.connections.secretSet")}</SelectItem>
                  <SelectItem value="clear">{t("settings.connections.secretClear")}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
        ) : null}
        {(connection ? operation === "set" : true) ? (
          <FormField label={t("settings.connections.secret")} htmlFor="connection-secret">
            <Input
              id="connection-secret"
              type="password"
              autoComplete="new-password"
              value={secret}
              onChange={(event) => setSecret(event.target.value)}
            />
          </FormField>
        ) : null}
        {invalid ? <p className="m-0 text-small text-err">{invalid}</p> : null}
        {failure ? <ErrorNotice failure={failure} /> : null}
      </form>
    </Modal>
  );
}

