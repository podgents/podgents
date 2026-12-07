import { useMemo, useState } from "react";
import { CalendarClock, ChevronDown, ChevronRight, Clock3, Plus, Trash2, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  cancelBotFollowup,
  createBotFollowup,
  createBotTodo,
  deleteBotTodo,
  updateBotTodo,
  type BotTodo,
  type BotWakeup,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";

const NO_TODO_LINK = "__none__";

function toLocalDateTime(date: Date): string {
  const offset = date.getTimezoneOffset() * 60_000;
  return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}

function parseLocalDateTime(value: string): string | undefined {
  if (!value.trim()) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}

function tomorrowNineAm(): Date {
  const next = new Date();
  next.setDate(next.getDate() + 1);
  next.setHours(9, 0, 0, 0);
  return next;
}

/**
 * Right-panel Open Work tab: inline todo creation, completion toggle, due/follow-up dates,
 * and a dedicated list of scheduled one-time follow-ups with quick scheduling and cancellation.
 */
export function BotTodosTab({
  config,
  agentId,
  todos,
  todosLoading,
  todosFailure,
  onReloadTodos,
  followups,
  followupsLoading,
  followupsFailure,
  onReloadFollowups,
  onMutated,
}: {
  config: ClientConfig;
  agentId: string;
  todos: BotTodo[];
  todosLoading: boolean;
  todosFailure: ApiFailure | null;
  onReloadTodos: () => void;
  followups: BotWakeup[];
  followupsLoading: boolean;
  followupsFailure: ApiFailure | null;
  onReloadFollowups: () => void;
  onMutated: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";

  const [title, setTitle] = useState("");
  const [showDates, setShowDates] = useState(false);
  const [dueLocal, setDueLocal] = useState("");
  const [followUpLocal, setFollowUpLocal] = useState("");
  const [addingTodo, setAddingTodo] = useState(false);
  const [busyTodoId, setBusyTodoId] = useState<string | null>(null);
  const [showDone, setShowDone] = useState(false);

  const [addingFollowup, setAddingFollowup] = useState(false);
  const [followupPrompt, setFollowupPrompt] = useState("");
  const [followupPreset, setFollowupPreset] = useState<"15m" | "1h" | "3h" | "tomorrow9" | "custom">("1h");
  const [followupCustom, setFollowupCustom] = useState(() => toLocalDateTime(new Date(Date.now() + 3600_000)));
  const [followupTodoId, setFollowupTodoId] = useState(NO_TODO_LINK);
  const [followupBusy, setFollowupBusy] = useState(false);
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  const openTodos = useMemo(() => todos.filter((item) => item.status === "open"), [todos]);
  const closedTodos = useMemo(() => todos.filter((item) => item.status !== "open"), [todos]);
  const todoTitleById = useMemo(() => new Map(todos.map((item) => [item.id, item.title])), [todos]);

  const showError = (error: unknown) => {
    const failure = error instanceof ApiFailure ? error : null;
    const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null;
    toast({ message: t(reason ?? failure?.messageKey ?? "error.internal_error"), tone: "error" });
  };

  const addTodo = async (event: React.FormEvent) => {
    event.preventDefault();
    const trimmed = title.trim();
    if (!trimmed || !workspaceId || addingTodo) return;
    setAddingTodo(true);
    try {
      await createBotTodo(config, workspaceId, agentId, {
        title: trimmed,
        due_at: parseLocalDateTime(dueLocal),
        follow_up_at: parseLocalDateTime(followUpLocal),
      });
      setTitle("");
      setDueLocal("");
      setFollowUpLocal("");
      setShowDates(false);
      onReloadTodos();
      onReloadFollowups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setAddingTodo(false);
    }
  };

  const toggleTodo = async (todo: BotTodo) => {
    if (!workspaceId || busyTodoId) return;
    setBusyTodoId(todo.id);
    const nextStatus = todo.status === "open" ? "done" : "open";
    try {
      await updateBotTodo(config, workspaceId, agentId, todo.id, { status: nextStatus }, todo.version);
      onReloadTodos();
      onReloadFollowups();
      onMutated();
    } catch (error) {
      showError(error);
      onReloadTodos();
    } finally {
      setBusyTodoId(null);
    }
  };

  const removeTodo = async (todo: BotTodo) => {
    if (!workspaceId || busyTodoId) return;
    setBusyTodoId(todo.id);
    try {
      await deleteBotTodo(config, workspaceId, agentId, todo.id);
      onReloadTodos();
      onReloadFollowups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyTodoId(null);
    }
  };

  const submitFollowup = async (event: React.FormEvent) => {
    event.preventDefault();
    const prompt = followupPrompt.trim();
    if (!prompt || !workspaceId || followupBusy) return;

    let scheduledAt: string | undefined;
    let inSeconds: number | undefined;
    if (followupPreset === "15m") inSeconds = 15 * 60;
    else if (followupPreset === "1h") inSeconds = 60 * 60;
    else if (followupPreset === "3h") inSeconds = 3 * 60 * 60;
    else if (followupPreset === "tomorrow9") scheduledAt = tomorrowNineAm().toISOString();
    else {
      const parsed = parseLocalDateTime(followupCustom);
      if (!parsed || Date.parse(parsed) <= Date.now()) {
        toast({ message: t("bot.followups.futureRequired"), tone: "error" });
        return;
      }
      scheduledAt = parsed;
    }

    setFollowupBusy(true);
    try {
      await createBotFollowup(config, workspaceId, agentId, {
        prompt,
        ...(scheduledAt ? { scheduled_at: scheduledAt } : { in_seconds: inSeconds }),
        ...(followupTodoId !== NO_TODO_LINK ? { todo_id: followupTodoId } : {}),
      });
      setFollowupPrompt("");
      setFollowupTodoId(NO_TODO_LINK);
      setAddingFollowup(false);
      toast({ message: t("bot.followups.created") });
      onReloadFollowups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setFollowupBusy(false);
    }
  };

  const cancelFollowupItem = async (wakeup: BotWakeup) => {
    if (!workspaceId || cancellingId) return;
    setCancellingId(wakeup.id);
    try {
      await cancelBotFollowup(config, workspaceId, agentId, wakeup.id);
      toast({ message: t("bot.followups.cancelled") });
      onReloadFollowups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setCancellingId(null);
    }
  };

  const nowMs = Date.now();

  return (
    <div className="flex flex-col gap-5">
      <section className="flex flex-col gap-2.5">
        <form onSubmit={(event) => void addTodo(event)} className="flex flex-col gap-2">
          <div className="flex items-center gap-1.5">
            <Input
              value={title}
              disabled={addingTodo}
              placeholder={t("bot.todos.addPlaceholder")}
              aria-label={t("bot.todos.addPlaceholder")}
              onChange={(event) => setTitle(event.target.value)}
              className="h-8 flex-1 text-small"
            />
            <Button
              type="button"
              size="icon-xs"
              variant={showDates || dueLocal || followUpLocal ? "secondary" : "ghost"}
              aria-label={t("bot.todos.scheduleToggle")}
              title={t("bot.todos.scheduleToggle")}
              aria-pressed={showDates}
              onClick={() => setShowDates((value) => !value)}
              className="size-8 flex-none"
            >
              <CalendarClock className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
            <Button
              type="submit"
              size="icon-xs"
              variant="primary"
              disabled={!title.trim() || addingTodo}
              aria-label={t("bot.todos.addPlaceholder")}
              className="size-8 flex-none"
            >
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>

          {showDates ? (
            <div className="grid grid-cols-1 gap-2 rounded-[10px] border border-line-soft bg-surface p-2.5">
              <label className="flex items-center justify-between gap-2 text-micro text-ink-3">
                <span className="flex-none">{t("bot.todos.due")}</span>
                <Input
                  type="datetime-local"
                  value={dueLocal}
                  onChange={(event) => setDueLocal(event.target.value)}
                  className="h-7 w-[188px] px-2 text-micro"
                />
              </label>
              <label className="flex items-center justify-between gap-2 text-micro text-ink-3">
                <span className="flex-none">{t("bot.todos.followUp")}</span>
                <Input
                  type="datetime-local"
                  value={followUpLocal}
                  onChange={(event) => setFollowUpLocal(event.target.value)}
                  className="h-7 w-[188px] px-2 text-micro"
                />
              </label>
            </div>
          ) : null}
        </form>

        {todosFailure ? <ErrorNotice failure={todosFailure} onRetry={onReloadTodos} /> : null}

        {todosLoading && todos.length === 0 ? (
          <div className="space-y-1.5">
            <div className="h-10 animate-pulse rounded-[10px] bg-surface-3/60" />
            <div className="h-10 animate-pulse rounded-[10px] bg-surface-3/40" />
          </div>
        ) : openTodos.length === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-5 text-center text-tiny text-ink-4">
            {t("bot.todos.empty")}
          </div>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-1 p-0">
            {openTodos.map((todo) => {
              const overdue = Boolean(todo.due_at && Date.parse(todo.due_at) < nowMs);
              const busy = busyTodoId === todo.id;
              return (
                <li
                  key={todo.id}
                  className="group flex items-start gap-2.5 rounded-[10px] border border-line-soft bg-surface px-3 py-2 transition-colors hover:border-line"
                >
                  <Checkbox
                    checked={false}
                    disabled={busy}
                    aria-label={`${t("bot.todos.markDone")}: ${todo.title}`}
                    onCheckedChange={() => void toggleTodo(todo)}
                    className="mt-0.5 flex-none"
                  />
                  <div className="min-w-0 flex-1">
                    <span className="block break-words text-small text-ink">{todo.title}</span>
                    {todo.note ? (
                      <p className="m-0 mt-0.5 line-clamp-2 text-micro text-ink-3">{todo.note}</p>
                    ) : null}
                    {todo.due_at || todo.follow_up_at ? (
                      <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
                        {todo.due_at ? (
                          <span
                            title={format.dateTime(todo.due_at)}
                            className={cn(
                              "inline-flex items-center gap-1 rounded-pill px-1.5 py-0.5",
                              overdue ? "bg-err-bg font-medium text-err" : "bg-surface-2 text-ink-3",
                            )}
                          >
                            <CalendarClock className="h-2.5 w-2.5" aria-hidden="true" />
                            {format.relative(todo.due_at)}
                          </span>
                        ) : null}
                        {todo.follow_up_at ? (
                          <span
                            title={format.dateTime(todo.follow_up_at)}
                            className="inline-flex items-center gap-1 rounded-pill bg-surface-2 px-1.5 py-0.5 text-ink-3"
                          >
                            <Clock3 className="h-2.5 w-2.5" aria-hidden="true" />
                            {format.relative(todo.follow_up_at)}
                          </span>
                        ) : null}
                      </div>
                    ) : null}
                  </div>
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    disabled={busy}
                    aria-label={`${t("bot.todos.delete")}: ${todo.title}`}
                    title={t("bot.todos.delete")}
                    onClick={() => void removeTodo(todo)}
                    className="flex-none text-ink-4 opacity-100 hover:text-err desk:opacity-0 desk:group-hover:opacity-100 desk:focus-visible:opacity-100"
                  >
                    <Trash2 className="h-3 w-3" aria-hidden="true" />
                  </Button>
                </li>
              );
            })}
          </ul>
        )}

        {closedTodos.length > 0 ? (
          <div className="pt-0.5">
            <button
              type="button"
              aria-expanded={showDone}
              onClick={() => setShowDone((value) => !value)}
              className="inline-flex items-center gap-1 rounded-xs px-1 py-1 text-micro font-medium text-ink-4 transition-colors hover:text-ink-2"
            >
              {showDone ? (
                <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              <span className="tabular-nums">{t("bot.todos.completedGroup", { count: closedTodos.length })}</span>
            </button>

            {showDone ? (
              <ul className="m-0 mt-1 flex list-none flex-col gap-1 p-0">
                {closedTodos.map((todo) => {
                  const busy = busyTodoId === todo.id;
                  return (
                    <li
                      key={todo.id}
                      className="group flex items-center gap-2.5 rounded-[10px] px-3 py-1.5 opacity-70 transition-colors hover:bg-surface"
                    >
                      <Checkbox
                        checked={true}
                        disabled={busy}
                        aria-label={`${t("bot.todos.markOpen")}: ${todo.title}`}
                        onCheckedChange={() => void toggleTodo(todo)}
                        className="flex-none"
                      />
                      <span className="min-w-0 flex-1 truncate text-small text-ink-3 line-through">
                        {todo.title}
                      </span>
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={busy}
                        aria-label={`${t("bot.todos.delete")}: ${todo.title}`}
                        onClick={() => void removeTodo(todo)}
                        className="flex-none text-ink-4 opacity-100 hover:text-err desk:opacity-0 desk:group-hover:opacity-100 desk:focus-visible:opacity-100"
                      >
                        <Trash2 className="h-3 w-3" aria-hidden="true" />
                      </Button>
                    </li>
                  );
                })}
              </ul>
            ) : null}
          </div>
        ) : null}
      </section>

      <section className="flex flex-col gap-2 border-t border-line-soft pt-4">
        <div className="flex items-center justify-between gap-2">
          <h3 className="m-0 text-micro font-semibold uppercase tracking-wide text-ink-3">
            {t("bot.followups.title")}
          </h3>
          <Button
            size="sm"
            variant="ghost"
            className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
            onClick={() => setAddingFollowup((value) => !value)}
          >
            {addingFollowup ? (
              <X className="h-3.5 w-3.5" aria-hidden="true" />
            ) : (
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
            )}
            {addingFollowup ? t("common.cancel") : t("bot.followups.add")}
          </Button>
        </div>

        {addingFollowup ? (
          <form
            onSubmit={(event) => void submitFollowup(event)}
            className="flex flex-col gap-2 rounded-[12px] border border-line bg-surface p-2.5"
          >
            <Input
              autoFocus
              value={followupPrompt}
              disabled={followupBusy}
              placeholder={t("bot.followups.promptPlaceholder")}
              aria-label={t("bot.followups.promptPlaceholder")}
              onChange={(event) => setFollowupPrompt(event.target.value)}
              className="h-8 text-small"
            />
            <div className="flex flex-wrap gap-1">
              {(
                [
                  { id: "15m", label: t("bot.followups.in15m") },
                  { id: "1h", label: t("bot.followups.in1h") },
                  { id: "3h", label: t("bot.followups.in3h") },
                  { id: "tomorrow9", label: t("bot.followups.tomorrow9") },
                  { id: "custom", label: t("bot.followups.customTime") },
                ] as const
              ).map((option) => (
                <button
                  key={option.id}
                  type="button"
                  onClick={() => setFollowupPreset(option.id)}
                  className={cn(
                    "rounded-pill border px-2 py-0.5 text-[11px] transition-colors",
                    followupPreset === option.id
                      ? "border-brand bg-brand-solid text-on-brand"
                      : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                  )}
                >
                  {option.label}
                </button>
              ))}
            </div>
            {followupPreset === "custom" ? (
              <Input
                type="datetime-local"
                value={followupCustom}
                onChange={(event) => setFollowupCustom(event.target.value)}
                className="h-7 text-micro"
              />
            ) : null}
            {openTodos.length > 0 ? (
              <Select value={followupTodoId} onValueChange={setFollowupTodoId}>
                <SelectTrigger className="h-7 text-micro" aria-label={t("bot.followups.linkTodo")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={NO_TODO_LINK}>{t("bot.followups.noTodo")}</SelectItem>
                  {openTodos.map((todo) => (
                    <SelectItem key={todo.id} value={todo.id}>
                      {todo.title}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : null}
            <div className="flex justify-end">
              <Button type="submit" size="sm" variant="primary" disabled={!followupPrompt.trim() || followupBusy}>
                {t("bot.followups.add")}
              </Button>
            </div>
          </form>
        ) : null}

        {followupsFailure ? <ErrorNotice failure={followupsFailure} onRetry={onReloadFollowups} /> : null}

        {followupsLoading && followups.length === 0 ? (
          <div className="h-10 animate-pulse rounded-[10px] bg-surface-3/45" />
        ) : followups.length === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-4 text-center text-tiny text-ink-4">
            {t("bot.followups.empty")}
          </div>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
            {followups.map((item) => {
              const linkedTitle = item.todo_id ? todoTitleById.get(item.todo_id) : undefined;
              const busy = cancellingId === item.id;
              return (
                <li
                  key={item.id}
                  className="group flex items-start gap-2 rounded-[10px] border border-line-soft bg-surface px-3 py-2"
                >
                  <Clock3 className="mt-0.5 h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                  <div className="min-w-0 flex-1">
                    <span className="block break-words text-small text-ink">{item.prompt}</span>
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-3 tabular-nums">
                      <span title={format.dateTime(item.scheduled_at)}>{format.relative(item.scheduled_at)}</span>
                      {linkedTitle ? (
                        <span className="max-w-[160px] truncate rounded-xs bg-surface-2 px-1.5 py-0.5 text-ink-3">
                          {linkedTitle}
                        </span>
                      ) : null}
                    </div>
                  </div>
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    disabled={busy}
                    aria-label={t("bot.followups.cancel")}
                    title={t("bot.followups.cancel")}
                    onClick={() => void cancelFollowupItem(item)}
                    className="flex-none text-ink-4 hover:text-err"
                  >
                    <X className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </div>
  );
}
