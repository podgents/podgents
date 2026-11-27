import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DeployDialog } from "@/components/apps/DeployDialog";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { App, GitBranchInfo, GitCommitsResult } from "@/lib/delivery";
import type { Environment } from "@/lib/infra";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Branch and commit can run into the hundreds, so the deploy dialog picks both from a searchable
 * list: a reference is never typed by hand, and a branch without a readable commit history offers
 * no free-text commit field.
 */

const createDeployMock = vi.hoisted(() => vi.fn());
const reloadBranchesMock = vi.hoisted(() => vi.fn());
const branchState = vi.hoisted(() => ({
  data: [] as Array<{ name: string; commit_sha: string; is_trunk: boolean }>,
  failure: null as { code: string; message_key: string; retryable: boolean } | null,
}));

const BRANCHES: GitBranchInfo[] = [
  { name: "main", commit_sha: "a".repeat(40), is_trunk: true },
  { name: "feature/pay", commit_sha: "b".repeat(40), is_trunk: false },
  { name: "release/1.2", commit_sha: "c".repeat(40), is_trunk: false },
];

const MAIN_COMMITS: GitCommitsResult = {
  branch: "main",
  api_supported: true,
  commits: [
    {
      sha: "a".repeat(40),
      short_sha: "aaaaaaa",
      title: "Ship pricing table",
      author: "Alice",
      authored_at: "2026-11-26T08:00:00Z",
    },
  ],
};

const FEATURE_COMMITS: GitCommitsResult = {
  branch: "feature/pay",
  api_supported: true,
  commits: [
    {
      sha: "b".repeat(40),
      short_sha: "bbbbbbb",
      title: "Add checkout form",
      author: "Bob",
      authored_at: "2026-11-26T09:00:00Z",
    },
    {
      sha: "d".repeat(40),
      short_sha: "ddddddd",
      title: "Wire payment retry",
      author: "Carol",
      authored_at: "2026-11-25T09:00:00Z",
    },
  ],
};

const UNSupportedCommits: GitCommitsResult = { branch: "main", api_supported: false, commits: [] };

const APP: App = {
  id: "app-1",
  name: "checkout-api",
  description: "Checkout service",
  owner_id: "u1",
  avatar: "",
  created_by: "u1",
  source: "git",
  trunk_branch: "main",
  service_port: 8080,
  project_ids: [],
  git: {
    repository: "https://github.com/acme/checkout-api.git",
    branch: "main",
    dockerfile_path: "Dockerfile",
    context_dir: ".",
    image_repository: "ghcr.io/acme/checkout-api",
  },
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-23T08:00:00Z",
  version: 1,
};

const ENVIRONMENT: Environment = {
  id: "env-hk",
  name: "hk",
  clusters: [],
  cluster_ids: [],
  version: 1,
};

const reloadCommitsMock = vi.hoisted(() => vi.fn());
const commitState = vi.hoisted(() => ({
  data: null as GitCommitsResult | null,
  /** Response forced for every branch, e.g. a branch switch whose new history has not landed yet. */
  override: null as GitCommitsResult | null,
  loading: false,
  failure: null as { code: string; message_key: string; retryable: boolean } | null,
}));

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
    useAppGitBranches: () => ({
      data: branchState.data.length > 0 ? branchState.data : null,
      loading: false,
      failure: branchState.failure,
      reload: reloadBranchesMock,
    }),
    useAppGitCommits: (_config: unknown, _appId: string, branch: string | undefined) => {
      const data =
        commitState.override ?? (branch === "feature/pay" ? FEATURE_COMMITS : branch === "main" ? commitState.data : null);
      return { data, loading: commitState.loading, failure: commitState.failure, reload: reloadCommitsMock };
    },
  };
});

vi.mock("@/lib/delivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/delivery")>();
  return { ...actual, createAppDeploy: createDeployMock };
});

function wrap(node: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

function openRefMode() {
  wrap(<DeployDialog open app={APP} environment={ENVIRONMENT} onClose={() => {}} onCreated={() => {}} />);
  fireEvent.click(screen.getByText("分支 / Commit"));
}

beforeEach(() => {
  branchState.data = BRANCHES;
  branchState.failure = null;
  commitState.override = null;
  commitState.loading = false;
  commitState.failure = null;
  createDeployMock.mockReset();
  reloadBranchesMock.mockReset();
  reloadCommitsMock.mockReset();
});

describe("分支 / Commit 发布", () => {
  it("分支从下拉列表中搜索选择，不提供手输", () => {
    commitState.data = MAIN_COMMITS;
    openRefMode();

    const trigger = screen.getByRole("combobox", { name: "分支" });
    expect(trigger.tagName).toBe("BUTTON");
    expect(screen.queryByPlaceholderText("main")).toBeNull();

    fireEvent.click(trigger);
    fireEvent.change(screen.getByPlaceholderText("搜索分支"), { target: { value: "rel" } });

    expect(screen.getByText("release/1.2")).toBeTruthy();
    expect(screen.queryByText("feature/pay")).toBeNull();

    fireEvent.click(screen.getByText("release/1.2"));
    expect(screen.getByRole("combobox", { name: "分支" }).textContent).toContain("release/1.2");
  });

  it("提交从下拉列表中搜索选择，发布时带上选中的 commit", async () => {
    commitState.data = MAIN_COMMITS;
    createDeployMock.mockResolvedValue({ id: "dep-1" });
    openRefMode();

    fireEvent.click(screen.getByRole("combobox", { name: "分支" }));
    fireEvent.click(screen.getByText("feature/pay"));

    expect(screen.queryByPlaceholderText("Commit SHA")).toBeNull();

    fireEvent.click(screen.getByRole("combobox", { name: "Commit" }));
    fireEvent.change(screen.getByPlaceholderText("搜索提交"), { target: { value: "retry" } });

    expect(screen.getByText("Wire payment retry")).toBeTruthy();
    expect(screen.queryByText("Add checkout form")).toBeNull();

    fireEvent.click(screen.getByText("Wire payment retry"));
    fireEvent.click(screen.getByRole("button", { name: /发布/ }));

    await waitFor(() => expect(createDeployMock).toHaveBeenCalledTimes(1));
    expect(createDeployMock.mock.calls[0]?.[3]).toMatchObject({
      environment_id: "env-hk",
      mode: "ref",
      ref: "feature/pay",
      commit: "d".repeat(40),
    });
  });

  it("分支读取失败时在列表里给出重试", () => {
    branchState.data = [];
    branchState.failure = { code: "unavailable", message_key: "error.unavailable", retryable: true };
    commitState.data = MAIN_COMMITS;
    openRefMode();

    fireEvent.click(screen.getByRole("combobox", { name: "分支" }));
    expect(screen.getByText("无法读取分支")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(reloadBranchesMock).toHaveBeenCalledTimes(1);
  });

  it("提交读取失败时在列表里给出重试", () => {
    commitState.data = null;
    commitState.failure = { code: "unavailable", message_key: "error.unavailable", retryable: true };
    openRefMode();

    fireEvent.click(screen.getByRole("combobox", { name: "Commit" }));
    expect(screen.getByText("无法读取提交")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(reloadCommitsMock).toHaveBeenCalledTimes(1);
  });

  it("切分支后不展示上一分支的提交", () => {
    commitState.data = MAIN_COMMITS;
    commitState.override = FEATURE_COMMITS;
    openRefMode();

    fireEvent.click(screen.getByRole("combobox", { name: "Commit" }));
    expect(screen.getByText("加载中")).toBeTruthy();
    expect(screen.queryByText("Wire payment retry")).toBeNull();
  });

  it("托管方读不到提交列表时不提供手输入口", () => {
    commitState.data = UNSupportedCommits;
    openRefMode();

    expect(screen.queryByRole("combobox", { name: "Commit" })).toBeNull();
    expect(screen.queryByPlaceholderText("Commit SHA")).toBeNull();
  });
});
