import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { DeployModule } from "@/components/apps/DeployModule";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { App, ReleaseSummary } from "@/lib/delivery";
import type { Environment } from "@/lib/infra";
import { PreferencesProvider } from "@/providers/preferences";

const reload = vi.fn();

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "u1", display_name: "Alice" },
      role: "owner",
      can: () => true,
    }),
  };
});

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useAppDeploys: () => ({ data: [], loading: false, failure: null, reload }),
    useAppInstances: () => ({ data: { clusters: [] }, loading: false, failure: null, reload }),
    useAppBuild: () => ({ data: null, loading: false, failure: null, reload }),
    useRelease: () => ({
      data: {
        targets: [
          {
            target_id: "t1",
            cluster_id: "c1",
            cluster_name: "cluster-a",
            state: "succeeded",
            health: "ready",
            ingress: "ready",
          },
        ],
        reasons: [],
      },
      loading: false,
      failure: null,
      reload,
    }),
  };
});

const APP = {
  id: "app-1",
  name: "checkout",
  description: "",
  owner_id: "u1",
  created_by: "u1",
  avatar: "",
  source: "git",
  trunk_branch: "main",
  service_port: 8080,
  project_ids: [],
  version: 1,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-27T08:00:00Z",
} as unknown as App;

const ENVIRONMENT = { id: "env-1", name: "prod" } as unknown as Environment;

const RELEASE: ReleaseSummary = {
  id: "release-1",
  app_id: "app-1",
  environment_id: "env-1",
  state: "succeeded",
  intent: "deploy",
  app_version_id: "version-1",
  app_config_version: 1,
  source: "git",
  branch: "main",
  commit_sha: "abc1234567890",
  commit_message: "Deploy checkout fix",
  commit_author: "Chenpeman",
  actor: { kind: "user", id: "u1" },
  targets_total: 1,
  targets_ok: 1,
  targets_failed: 0,
  created_at: "2026-11-27T08:00:00Z",
  finished_at: "2026-11-27T08:01:00Z",
};

function renderModule(releases: ReleaseSummary[] = [RELEASE]) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <DeployModule
            app={APP}
            environment={ENVIRONMENT}
            releases={releases}
            releasesLoading={false}
            actorNames={new Map()}
            clusterNames={new Map()}
            onReloadReleases={vi.fn()}
            onOpenConflict={vi.fn()}
          />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("app release history", () => {
  it("shows releases that have no unified deploy row", () => {
    renderModule();

    expect(screen.queryByText("尚未发布")).toBeNull();
    expect(screen.getAllByText("Deploy checkout fix").length).toBeGreaterThan(0);
    expect(screen.getAllByText("主干发布").length).toBeGreaterThan(0);
    expect(screen.getByText("abc1234")).toBeTruthy();
    expect(screen.getByText("成功")).toBeTruthy();
  });

  it("keeps the current version on the last successful release", () => {
    const failed: ReleaseSummary = {
      ...RELEASE,
      id: "release-2",
      state: "failed",
      commit_message: "Failed release",
      created_at: "2026-11-27T09:00:00Z",
      finished_at: "2026-11-27T09:00:00Z",
      targets_ok: 0,
      targets_failed: 1,
    };
    renderModule([failed, RELEASE]);

    expect(screen.getAllByText("Deploy checkout fix")).toHaveLength(2);
    expect(screen.getAllByText("Failed release")).toHaveLength(1);
  });

  it("shows the branch and commit for a feature release", () => {
    renderModule([
      {
        ...RELEASE,
        branch: "feat/release-history",
        commit_sha: "def5678901234",
      },
    ]);

    expect(screen.getAllByText("分支 / Commit").length).toBeGreaterThan(0);
    expect(screen.getAllByText("· feat/release-history").length).toBeGreaterThan(0);
    expect(screen.getByText("def5678")).toBeTruthy();
  });

  it("expands a release row into its target results", () => {
    renderModule();

    const labels = screen.getAllByText("Deploy checkout fix");
    const historyLabel = labels[labels.length - 1];
    if (!historyLabel) throw new Error("missing release history row");
    fireEvent.click(historyLabel);
    expect(screen.getByText("cluster-a")).toBeTruthy();
  });
});
