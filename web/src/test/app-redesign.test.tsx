import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ConflictResolverView } from "@/components/apps/ConflictResolverView";
import { deployToneOf, imageTagOf, shortSource, trunkBranchOf } from "@/components/apps/shared";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider, translate } from "@/lib/i18n";
import { parseRoute } from "@/lib/router";
import type { App, AppDeploy } from "@/lib/delivery";
import { PreferencesProvider } from "@/providers/preferences";

const resolveMock = vi.hoisted(() => vi.fn());
const cancelMock = vi.hoisted(() => vi.fn());

const CONFLICT_DEPLOY: AppDeploy = {
  id: "dep-conflict-1",
  app_id: "app-1",
  environment_id: "env-prod",
  mode: "integration",
  state: "conflict",
  trunk_branch: "main",
  merge_branches: ["feat/billing", "feat/refund"],
  actor_id: "u1",
  actor_kind: "user",
  conflict: {
    branch: "feat/refund",
    trunk_branch: "main",
    merged_branches: ["feat/billing"],
    files: [
      {
        path: "src/pricing.ts",
        ours: "export const TAX = 0.06;\n",
        theirs: "export const TAX = 0.08;\n",
        conflict_content: "<<<<<<< HEAD\nexport const TAX = 0.06;\n=======\nexport const TAX = 0.08;\n>>>>>>> feat/refund\n",
      },
      {
        path: "src/config.ts",
        ours: "export const CURRENCY = 'CNY';\n",
        theirs: "export const CURRENCY = 'USD';\n",
        conflict_content: "<<<<<<< HEAD\nexport const CURRENCY = 'CNY';\n=======\nexport const CURRENCY = 'USD';\n>>>>>>> feat/refund\n",
      },
    ],
  },
  created_at: "2026-11-23T08:00:00Z",
  updated_at: "2026-11-23T08:01:00Z",
};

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
    useAppDeploy: () => ({ data: CONFLICT_DEPLOY, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/lib/delivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/delivery")>();
  return {
    ...actual,
    resolveAppDeployConflict: resolveMock,
    cancelAppDeploy: cancelMock,
  };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("Application redesign utilities & routing", () => {
  it("parses five-module app routes with environment isolation and conflict resolution", () => {
    expect(parseRoute("#/apps/app-1/profile")).toEqual({ name: "app", id: "app-1", tab: "profile" });
    expect(parseRoute("#/apps/app-1/env-prod/deploy")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-prod",
      tab: "deploy",
    });
    expect(parseRoute("#/apps/app-1/env-prod/deployment")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-prod",
      tab: "deployment",
    });
    expect(parseRoute("#/apps/app-1/env-prod/logs")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-prod",
      tab: "logs",
    });
    expect(parseRoute("#/apps/app-1/env-prod/deploy/conflict/dep-99")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-prod",
      tab: "deploy",
      conflictDeployId: "dep-99",
    });
  });

  it("extracts readable source labels without digests", () => {
    expect(shortSource("https://github.com/acme/checkout-api.git")).toBe("github.com/acme/checkout-api");
    expect(imageTagOf("ghcr.io/acme/checkout:v2.4.1@sha256:abcdef")).toBe("v2.4.1");
    expect(trunkBranchOf(APP)).toBe("main");
    expect(deployToneOf("conflict")).toBe("warn");
    expect(deployToneOf("succeeded")).toBe("ok");
  });

  it("provides bilingual keys for all five modules and conflict resolution", () => {
    const keys = [
      "apps.module.profile",
      "apps.module.config",
      "apps.module.deploy",
      "apps.module.deployment",
      "apps.module.logs",
      "apps.module.ingress",
      "apps.conflict.title",
      "apps.conflict.continueDeploy",
      "apps.logs.live",
      "settings.logs.retentionDays",
    ];
    for (const key of keys) {
      expect(translate("zh-CN", key)).not.toBe(key);
      expect(translate("en", key)).not.toBe(key);
    }
  });
});

describe("ConflictResolverView", () => {
  it("requires every conflicting file to be resolved before resuming deploy", async () => {
    resolveMock.mockResolvedValue({ ...CONFLICT_DEPLOY, state: "building", conflict: undefined });
    const onResumed = vi.fn();
    wrap(<ConflictResolverView app={APP} deployId="dep-conflict-1" onBack={vi.fn()} onResumed={onResumed} />);

    expect(screen.getAllByText("src/pricing.ts").length).toBeGreaterThan(0);
    expect(screen.getAllByText("src/config.ts").length).toBeGreaterThan(0);

    const resumeBtn = screen.getByRole("button", { name: /提交并继续发布/ }) as HTMLButtonElement;
    expect(resumeBtn.disabled).toBe(true);

    // Resolve first file using incoming branch version.
    fireEvent.click(screen.getByRole("button", { name: "采用分支" }));
    expect(resumeBtn.disabled).toBe(true);

    // Switch to second file and accept trunk version.
    fireEvent.click(screen.getByText("src/config.ts"));
    fireEvent.click(screen.getByRole("button", { name: "采用主干" }));
    expect(resumeBtn.disabled).toBe(false);

    fireEvent.click(resumeBtn);
    await waitFor(() => expect(resolveMock).toHaveBeenCalledTimes(1));
    expect(resolveMock.mock.calls[0]?.[3]).toBe("dep-conflict-1");
    expect(resolveMock.mock.calls[0]?.[4]).toEqual({
      branch: "feat/refund",
      files: {
        "src/pricing.ts": "export const TAX = 0.08;\n",
        "src/config.ts": "export const CURRENCY = 'CNY';\n",
      },
    });
    expect(onResumed).toHaveBeenCalledTimes(1);
  });
});
