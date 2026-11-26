import { useEffect, useMemo, useState } from "react";
import { ArrowRight, Check, Container, GitBranch, GitCommitHorizontal, GitMerge, Rocket } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { imageTagOf, trunkBranchOf } from "@/components/apps/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useAppGitBranches, useAppGitCommits } from "@/hooks/useDelivery";
import {
  compareAppGitBranches,
  createAppDeploy,
  type App,
  type AppDeploy,
  type AppDeployMode,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

type GitDeployMode = "trunk" | "ref" | "integration";

/** Unified deploy dialog combining build and rollout into one step. */
export function DeployDialog({
  open,
  app,
  environment,
  onClose,
  onCreated,
}: {
  open: boolean;
  app: App;
  environment: Environment | null;
  clusterNames?: Map<string, string>;
  onClose: () => void;
  onCreated: (deploy: AppDeploy) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();

  const isGit = app.source === "git";
  const trunk = trunkBranchOf(app);

  const [mode, setMode] = useState<GitDeployMode>("trunk");
  const [selectedBranch, setSelectedBranch] = useState(trunk);
  const [selectedCommit, setSelectedCommit] = useState("");
  const [manualCommit, setManualCommit] = useState("");
  const [mergeBranches, setMergeBranches] = useState<string[]>([]);
  const [branchSearch, setBranchSearch] = useState("");
  const [aheadMap, setAheadMap] = useState<Record<string, number | null>>({});

  // Image source state
  const [imageTag, setImageTag] = useState(() => imageTagOf(app.image?.reference));

  const [submitting, setSubmitting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setMode("trunk");
    setSelectedBranch(trunk);
    setSelectedCommit("");
    setManualCommit("");
    setMergeBranches([]);
    setBranchSearch("");
    setImageTag(imageTagOf(app.image?.reference));
    setFailure(null);
  }, [open, trunk, app.image?.reference]);

  const branchesState = useAppGitBranches(session.config, app.id, open && isGit);
  const branches = branchesState.data ?? [];

  const activeCommitBranch = mode === "trunk" ? trunk : selectedBranch;
  const commitsState = useAppGitCommits(
    session.config,
    app.id,
    activeCommitBranch,
    open && isGit && (mode === "trunk" || mode === "ref"),
  );
  const commits = commitsState.data?.commits ?? [];
  const latestTrunkCommit = mode === "trunk" ? commits[0] : undefined;

  // Fetch ahead-of-trunk counts lazily for selected integration branches.
  useEffect(() => {
    if (!open || !isGit || mode !== "integration" || !trunk) return;
    const missing = mergeBranches.filter((b) => aheadMap[b] === undefined);
    if (missing.length === 0) return;
    let cancelled = false;
    for (const branch of missing) {
      compareAppGitBranches(session.config, session.config.workspaceId ?? "", app.id, trunk, branch)
        .then((res) => {
          if (cancelled) return;
          setAheadMap((cur) => ({ ...cur, [branch]: res.api_supported ? (res.ahead_by ?? 0) : null }));
        })
        .catch(() => {
          if (cancelled) return;
          setAheadMap((cur) => ({ ...cur, [branch]: null }));
        });
    }
    return () => {
      cancelled = true;
    };
  }, [open, isGit, mode, trunk, mergeBranches, aheadMap, session.config, app.id]);

  const mergeableBranches = useMemo(() => {
    const q = branchSearch.trim().toLowerCase();
    return branches.filter((b) => !b.is_trunk && (!q || b.name.toLowerCase().includes(q)));
  }, [branches, branchSearch]);

  const toggleMergeBranch = (name: string) => {
    setMergeBranches((cur) => (cur.includes(name) ? cur.filter((item) => item !== name) : [...cur, name]));
  };

  const canSubmit =
    Boolean(environment) &&
    !submitting &&
    (isGit
      ? mode === "trunk" ||
        (mode === "ref" && (Boolean(selectedBranch) || Boolean(manualCommit.trim()))) ||
        (mode === "integration" && mergeBranches.length > 0)
      : Boolean(imageTag.trim()));

  const submit = async () => {
    if (!environment || !canSubmit) return;
    setSubmitting(true);
    setFailure(null);
    try {
      const deployMode: AppDeployMode = isGit ? mode : "image";
      const created = await createAppDeploy(session.config, session.config.workspaceId ?? "", app.id, {
        environment_id: environment.id,
        mode: deployMode,
        ref: deployMode === "ref" ? selectedBranch : undefined,
        commit: deployMode === "ref" ? selectedCommit || manualCommit.trim() || undefined : undefined,
        merge_branches: deployMode === "integration" ? mergeBranches : undefined,
        image_tag: deployMode === "image" ? imageTag.trim() : undefined,
      });
      toast({ message: t("apps.deploy.started") });
      onCreated(created);
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <DialogContent className="max-w-[540px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span>{t("apps.deploy.action")}</span>
            {environment ? <Pill size="sm">{environment.name}</Pill> : null}
          </DialogTitle>
        </DialogHeader>

        <div className="flex flex-col gap-4 py-1">
          {isGit ? (
            <>
              <Segmented<GitDeployMode>
                value={mode}
                onValueChange={(next) => {
                  setMode(next);
                  setFailure(null);
                }}
                size="sm"
                label={t("apps.deploy.action")}
                options={[
                  { value: "trunk", label: t("apps.deploy.mode.trunk") },
                  { value: "ref", label: t("apps.deploy.mode.ref") },
                  { value: "integration", label: t("apps.deploy.mode.integration") },
                ]}
              />

              {mode === "trunk" ? (
                <div className="flex flex-col gap-2.5 rounded-xl border border-line bg-surface-2/50 p-4">
                  <div className="flex items-center gap-2">
                    <GitBranch className="h-4 w-4 text-brand-500" aria-hidden="true" />
                    <span className="font-mono text-body font-semibold text-ink">{trunk}</span>
                  </div>
                  {commitsState.loading ? (
                    <div className="h-4 w-2/3 animate-pulse-soft rounded-sm bg-surface-3" />
                  ) : latestTrunkCommit ? (
                    <div className="flex flex-col gap-1">
                      <div className="text-body text-ink">{latestTrunkCommit.title}</div>
                      <div className="flex items-center gap-2 text-micro text-ink-3">
                        <span>{latestTrunkCommit.author}</span>
                        {latestTrunkCommit.authored_at ? (
                          <>
                            <span>·</span>
                            <span>{format.relative(latestTrunkCommit.authored_at)}</span>
                          </>
                        ) : null}
                      </div>
                    </div>
                  ) : null}
                </div>
              ) : null}

              {mode === "ref" ? (
                <div className="flex flex-col gap-3">
                  <FormField label={t("apps.deploy.selectBranch")} htmlFor="deploy-ref-branch">
                    {branches.length > 0 ? (
                      <Select
                        value={selectedBranch}
                        onValueChange={(v) => {
                          setSelectedBranch(v);
                          setSelectedCommit("");
                        }}
                      >
                        <SelectTrigger id="deploy-ref-branch">
                          <SelectValue placeholder={t("apps.deploy.selectBranch")} />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {branches.map((branch) => (
                              <SelectItem key={branch.name} value={branch.name}>
                                <span className="font-mono">{branch.name}</span>
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    ) : (
                      <Input
                        id="deploy-ref-branch"
                        value={selectedBranch}
                        onChange={(e) => setSelectedBranch(e.target.value)}
                        placeholder={trunk}
                        spellCheck={false}
                      />
                    )}
                  </FormField>

                  {commits.length > 0 ? (
                    <div className="flex flex-col gap-1.5">
                      <span className="text-mini font-medium text-ink-2">{t("apps.deploy.selectCommit")}</span>
                      <div className="flex max-h-[210px] flex-col gap-1 overflow-y-auto rounded-lg border border-line p-1.5">
                        <button
                          type="button"
                          onClick={() => setSelectedCommit("")}
                          className={cn(
                            "flex items-center justify-between rounded-md px-2.5 py-2 text-left text-mini transition-colors",
                            selectedCommit === "" ? "bg-surface-2 font-medium text-ink" : "text-ink-2 hover:bg-surface-2/60",
                          )}
                        >
                          <span>{t("apps.deploy.latestOnBranch")}</span>
                          {selectedCommit === "" ? <Check className="h-3.5 w-3.5 text-brand-500" /> : null}
                        </button>
                        {commits.map((commit) => {
                          const active = selectedCommit === commit.sha;
                          return (
                            <button
                              key={commit.sha}
                              type="button"
                              onClick={() => setSelectedCommit(commit.sha)}
                              className={cn(
                                "flex items-start justify-between gap-2 rounded-md px-2.5 py-2 text-left transition-colors",
                                active ? "bg-surface-2 text-ink" : "text-ink-2 hover:bg-surface-2/60",
                              )}
                            >
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-mini font-medium text-ink">{commit.title}</div>
                                <div className="mt-0.5 flex items-center gap-1.5 text-micro text-ink-3">
                                  <span>{commit.author}</span>
                                  {commit.authored_at ? (
                                    <>
                                      <span>·</span>
                                      <span>{format.relative(commit.authored_at)}</span>
                                    </>
                                  ) : null}
                                </div>
                              </div>
                              {active ? <Check className="mt-0.5 h-3.5 w-3.5 flex-none text-brand-500" /> : null}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ) : (
                    <FormField label={t("apps.deploy.selectCommit")} htmlFor="deploy-ref-commit">
                      <Input
                        id="deploy-ref-commit"
                        value={manualCommit}
                        onChange={(e) => setManualCommit(e.target.value)}
                        placeholder="Commit SHA"
                        className="font-mono"
                        spellCheck={false}
                      />
                    </FormField>
                  )}
                </div>
              ) : null}

              {mode === "integration" ? (
                <div className="flex flex-col gap-3">
                  <div className="flex items-center gap-2 rounded-lg border border-line bg-surface-2/50 px-3 py-2 text-mini">
                    <GitMerge className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                    <span className="text-ink-3">{t("apps.deploy.integrationBase")}</span>
                    <Tag className="font-mono">{trunk}</Tag>
                  </div>

                  <div className="flex flex-col gap-2">
                    <Input
                      value={branchSearch}
                      onChange={(e) => setBranchSearch(e.target.value)}
                      placeholder={t("apps.deploy.selectMergeBranches")}
                      className="h-8 text-mini"
                    />
                    <div className="flex max-h-[210px] flex-col gap-1 overflow-y-auto rounded-lg border border-line p-1.5">
                      {branchesState.loading ? (
                        <div className="p-3 text-center text-mini text-ink-3">{t("common.loading")}</div>
                      ) : mergeableBranches.length === 0 ? (
                        <div className="p-3 text-center text-mini text-ink-3">—</div>
                      ) : (
                        mergeableBranches.map((branch) => {
                          const checked = mergeBranches.includes(branch.name);
                          const ahead = aheadMap[branch.name];
                          return (
                            <label
                              key={branch.name}
                              className={cn(
                                "flex cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 transition-colors",
                                checked ? "bg-surface-2" : "hover:bg-surface-2/50",
                              )}
                            >
                              <Checkbox checked={checked} onCheckedChange={() => toggleMergeBranch(branch.name)} />
                              <span className="min-w-0 flex-1 truncate font-mono text-mini text-ink">{branch.name}</span>
                              {checked && typeof ahead === "number" ? (
                                <Pill size="sm" tone="brand">
                                  {t("apps.deploy.aheadCommits", { count: ahead })}
                                </Pill>
                              ) : null}
                            </label>
                          );
                        })
                      )}
                    </div>
                  </div>

                  {mergeBranches.length > 0 ? (
                    <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-line bg-surface px-3 py-2 text-micro">
                      <span className="font-mono font-medium text-ink">{trunk}</span>
                      {mergeBranches.map((branch) => (
                        <span key={branch} className="inline-flex items-center gap-1.5">
                          <ArrowRight className="h-3 w-3 text-ink-4" aria-hidden="true" />
                          <span className="rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-ink-2">{branch}</span>
                        </span>
                      ))}
                    </div>
                  ) : null}
                </div>
              ) : null}
            </>
          ) : (
            <div className="flex flex-col gap-3">
              <div className="flex items-center gap-2 rounded-lg border border-line bg-surface-2/50 px-3 py-2 text-mini text-ink-2">
                <Container className="h-4 w-4 text-ink-3" aria-hidden="true" />
                <span className="truncate font-mono">{app.image?.reference}</span>
              </div>
              <FormField label={t("apps.deploy.imageTag")} htmlFor="deploy-image-tag">
                <Input
                  id="deploy-image-tag"
                  value={imageTag}
                  onChange={(e) => setImageTag(e.target.value)}
                  placeholder="v1.0.0"
                  className="font-mono"
                  spellCheck={false}
                />
              </FormField>
            </div>
          )}

          {failure ? <ErrorNotice failure={failure} /> : null}
        </div>

        <DialogFooter>
          <Button variant="ghost" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" disabled={!canSubmit} onClick={() => void submit()}>
            {submitting ? <MosaicSpinner size={14} /> : <Rocket className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("apps.deploy.action")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Small icon helper for commit indicators. */
export function CommitIcon({ className }: { className?: string }) {
  return <GitCommitHorizontal className={cn("h-3.5 w-3.5", className)} aria-hidden="true" />;
}
