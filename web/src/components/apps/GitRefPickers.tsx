import { useMemo, useState, type ReactNode } from "react";
import { Check, ChevronDown } from "lucide-react";

import { Command, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import type { GitBranchInfo, GitCommitInfo } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";

/**
 * Branch and commit pickers for the deploy dialog.
 *
 * Searches remote branches and commits in place while allowing manual branch names or
 * 7-40 character commit SHAs when a reference is not in the fetched page or the hosting API is unavailable.
 */

/** Shared trigger shape, matching the Select control so the dialog keeps one input rhythm. */
const TRIGGER = cn(
  "flex h-9 w-full items-center justify-between gap-2 rounded-[10px] border border-line-2 bg-surface px-3",
  "text-left text-base text-ink outline-none transition-[border-color,box-shadow] duration-150",
  "focus-visible:border-brand-400 focus-visible:shadow-ring",
);

/** Placeholder for the "deploy the branch head" choice; commit values are real SHAs. */
const BRANCH_HEAD = "__branch_head__";

function matches(query: string, ...fields: Array<string | undefined>): boolean {
  const needle = query.trim().toLowerCase();
  if (!needle) return true;
  return fields.some((field) => field?.toLowerCase().includes(needle));
}

/** Empty, loading and failure rows share one line so the list never jumps while loading. */
function Notice({ children, action }: { children: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-2 px-2.5 py-3 text-mini text-ink-3">
      <span>{children}</span>
      {action}
    </div>
  );
}

function SearchRow({
  value,
  onChange,
  placeholder,
}: {
  value: string;
  onChange: (next: string) => void;
  placeholder: string;
}) {
  return (
    <CommandInput
      autoFocus
      value={value}
      onValueChange={onChange}
      placeholder={placeholder}
      className="text-mini"
      spellCheck={false}
    />
  );
}

/** Remote branch of the repository, searched by name. */
export function BranchPicker({
  id,
  value,
  branches,
  loading,
  failure,
  onRetry,
  onChange,
}: {
  id?: string;
  value: string;
  branches: GitBranchInfo[];
  loading: boolean;
  failure: ApiFailure | null;
  onRetry: () => void;
  onChange: (branch: string) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  const trimmedQuery = query.trim();
  const filtered = useMemo(
    () => branches.filter((branch) => matches(query, branch.name, branch.commit_sha)),
    [branches, query],
  );
  const canUseCustomBranch =
    Boolean(trimmedQuery) && !branches.some((branch) => branch.name === trimmedQuery);

  const choose = (branch: string) => {
    onChange(branch);
    setOpen(false);
  };

  return (
    <Popover
      modal
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setQuery("");
      }}
    >
      <PopoverTrigger asChild>
        <button
          id={id}
          type="button"
          role="combobox"
          aria-expanded={open}
          aria-label={t("apps.deploy.selectBranch")}
          className={TRIGGER}
        >
          <span className={cn("truncate", value ? "font-mono" : "text-ink-4")}>
            {value || t("apps.deploy.selectBranch")}
          </span>
          <ChevronDown className="ic flex-none text-ink-3" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={6} className="w-[var(--radix-popover-trigger-width)] min-w-[min(280px,calc(100vw-24px))] max-w-[calc(100vw-24px)] p-0">
        <Command shouldFilter={false} loop>
          <SearchRow value={query} onChange={setQuery} placeholder={t("apps.deploy.searchBranch")} />
          <CommandList className="max-h-[260px] overflow-y-auto overscroll-contain p-1.5">
            {branches.length === 0 && loading && !canUseCustomBranch ? (
              <Notice>{t("common.loading")}</Notice>
            ) : branches.length === 0 && failure && !canUseCustomBranch ? (
              <Notice
                action={
                  <button type="button" onClick={onRetry} className="font-medium text-brand-500 hover:text-brand-600">
                    {t("apps.deploy.retry")}
                  </button>
                }
              >
                {t("apps.deploy.branchesUnavailable")}
              </Notice>
            ) : filtered.length === 0 && !canUseCustomBranch ? (
              <Notice>{t("apps.deploy.noMatchingBranch")}</Notice>
            ) : (
              <CommandGroup>
                {canUseCustomBranch ? (
                  <CommandItem
                    value={`__custom__:${trimmedQuery}`}
                    onSelect={() => choose(trimmedQuery)}
                    className="justify-between font-mono text-mini"
                  >
                    <span className="truncate">{t("apps.deploy.useCustomBranch", { value: trimmedQuery })}</span>
                    {trimmedQuery === value ? (
                      <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                    ) : null}
                  </CommandItem>
                ) : null}
                {filtered.map((branch) => (
                  <CommandItem
                    key={branch.name}
                    value={branch.name}
                    onSelect={() => choose(branch.name)}
                    className="justify-between font-mono text-mini"
                  >
                    <span className="truncate">{branch.name}</span>
                    {branch.name === value ? (
                      <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                    ) : null}
                  </CommandItem>
                ))}
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}

/** Recent commits of one branch, searched by title, SHA and author. */
export function CommitPicker({
  id,
  value,
  commits,
  loading,
  failure,
  onRetry,
  onChange,
}: {
  id?: string;
  value: string;
  commits: GitCommitInfo[];
  loading: boolean;
  failure: ApiFailure | null;
  onRetry: () => void;
  onChange: (commit: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  const head = commits[0];
  const selected = commits.find((commit) => commit.sha === value);
  const trimmedQuery = query.trim();
  const isManualCommitSha = /^[0-9a-fA-F]{7,40}$/.test(trimmedQuery);
  const canUseCustomCommit =
    isManualCommitSha && !commits.some((commit) => commit.sha.toLowerCase() === trimmedQuery.toLowerCase());
  const headMatches = matches(query, t("apps.deploy.latestOnBranch"));
  const filtered = useMemo(
    () => commits.filter((commit) => matches(query, commit.title, commit.short_sha, commit.sha, commit.author)),
    [commits, query],
  );

  const choose = (next: string) => {
    onChange(next);
    setOpen(false);
  };

  return (
    <Popover
      modal
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setQuery("");
      }}
    >
      <PopoverTrigger asChild>
        <button
          id={id}
          type="button"
          role="combobox"
          aria-expanded={open}
          aria-label={t("apps.deploy.selectCommit")}
          className={TRIGGER}
        >
          <span className={cn("min-w-0 flex-1 truncate", !selected && value && "font-mono")}>
            {selected ? selected.title : value || t("apps.deploy.latestOnBranch")}
          </span>
          <span className="flex-none font-mono text-micro text-ink-3">
            {selected?.short_sha ?? (value ? value.slice(0, 7) : head?.short_sha ?? "")}
          </span>
          <ChevronDown className="ic flex-none text-ink-3" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={6} className="w-[var(--radix-popover-trigger-width)] min-w-[min(340px,calc(100vw-24px))] max-w-[calc(100vw-24px)] p-0">
        <Command shouldFilter={false} loop>
          <SearchRow value={query} onChange={setQuery} placeholder={t("apps.deploy.searchCommit")} />
          <CommandList className="max-h-[280px] overflow-y-auto overscroll-contain p-1.5">
            {commits.length === 0 && loading && !canUseCustomCommit ? (
              <Notice>{t("common.loading")}</Notice>
            ) : commits.length === 0 && failure && !canUseCustomCommit ? (
              <Notice
                action={
                  <button type="button" onClick={onRetry} className="font-medium text-brand-500 hover:text-brand-600">
                    {t("apps.deploy.retry")}
                  </button>
                }
              >
                {t("apps.deploy.commitsUnavailable")}
              </Notice>
            ) : !headMatches && filtered.length === 0 && !canUseCustomCommit ? (
              <Notice>{t("apps.deploy.noMatchingCommit")}</Notice>
            ) : (
              <CommandGroup>
                {canUseCustomCommit ? (
                  <CommandItem
                    value={`__custom__:${trimmedQuery}`}
                    onSelect={() => choose(trimmedQuery)}
                    className="justify-between font-mono text-mini"
                  >
                    <span className="truncate">{t("apps.deploy.useCustomCommit", { value: trimmedQuery })}</span>
                    {trimmedQuery === value ? (
                      <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                    ) : null}
                  </CommandItem>
                ) : null}
                {headMatches ? (
                  <CommandItem value={BRANCH_HEAD} onSelect={() => choose("")} className="justify-between text-mini">
                    <span className="truncate">{t("apps.deploy.latestOnBranch")}</span>
                    {value === "" ? <Check className="ic h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                  </CommandItem>
                ) : null}
                {filtered.map((commit) => {
                  const active = commit.sha === value;
                  return (
                    <CommandItem
                      key={commit.sha}
                      value={commit.sha}
                      onSelect={() => choose(commit.sha)}
                      className="items-start justify-between gap-2 text-mini"
                    >
                      <span className="min-w-0 flex-1">
                        <span className="block truncate font-medium text-ink">{commit.title}</span>
                        <span className="mt-0.5 flex items-center gap-1.5 text-micro text-ink-3">
                          <span className="font-mono">{commit.short_sha}</span>
                          <span>·</span>
                          <span className="truncate">{commit.author}</span>
                          {commit.authored_at ? (
                            <>
                              <span>·</span>
                              <span className="flex-none">{format.relative(commit.authored_at)}</span>
                            </>
                          ) : null}
                        </span>
                      </span>
                      {active ? <Check className="mt-0.5 h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                    </CommandItem>
                  );
                })}
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
