import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import {
  buildVarRows,
  findDuplicateVarKeys,
  joinWords,
  splitWords,
} from "@/components/apps/configHelpers";
import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "u1", display_name: "Alice" },
      role: "admin",
      can: () => true,
    }),
  };
});

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useEnvironmentServices: () => ({
      data: { environment_id: "env-1", environment_name: "prod", isolation_policy: "namespace_network_policy", services: [] },
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useDeliveryConnections: () => ({
      data: [],
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
  };
});

function wrap(ui: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("configHelpers quoting, duplicate keys, and secret rotation", () => {
  it("preserves quoted command arguments across splitWords and joinWords", () => {
    const tokens = splitWords(`sh -c "echo 'hello world'" --flag=1`);
    expect(tokens).toEqual(["sh", "-c", "echo 'hello world'", "--flag=1"]);
    expect(splitWords(joinWords(tokens))).toEqual(tokens);
  });

  it("detects duplicate variable keys across plain and secret rows", () => {
    const rows = [
      { id: "1", key: "API_KEY", value: "a", sensitive: false, existingSecret: false, rotating: false },
      { id: "2", key: " API_KEY ", value: "b", sensitive: true, existingSecret: false, rotating: false },
      { id: "3", key: "OTHER", value: "c", sensitive: false, existingSecret: false, rotating: false },
    ];
    expect(findDuplicateVarKeys(rows)).toEqual(["API_KEY"]);
  });

  it("marks pending component secret rotation as existingSecret and rotating", () => {
    const rows = buildVarRows(
      {},
      [{ key: "DB_PASS", secret_id: "s-1", secret_version: 2 }],
      [{ key: "DB_PASS", operation: "set", value: "next-pass" }],
    );
    expect(rows).toEqual([
      {
        id: "sec:DB_PASS",
        key: "DB_PASS",
        value: "next-pass",
        sensitive: true,
        existingSecret: true,
        rotating: true,
      },
    ]);
  });
});

describe("TopologyConfigSection secret clear/rotate and stable input identity", () => {
  it("preserves persisted secret refs while emitting clear secret_op when deleting a component secret", () => {
    const onChange = vi.fn();
    const draft: TopologyDraft = {
      workloadKind: "deployment",
      ports: [],
      cluster: { pod_anti_affinity: "none" },
      volumes: [],
      components: [
        {
          name: "redis",
          workload_kind: "statefulset",
          image_ref: "redis:7",
          service_port: 6379,
          replicas: 1,
          secrets: [{ key: "REDIS_PASSWORD", secret_id: "sec-1", secret_version: 1 }],
        },
      ],
      serviceLinks: [],
    };

    render(
      wrap(
        <TopologyConfigSection
          appId="app-1"
          environmentId="env-1"
          canEdit={true}
          draft={draft}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    // Delete the secret row inside the component editor dialog.
    const deleteButtons = screen.getAllByRole("button", { name: "删除" });
    fireEvent.click(deleteButtons.at(-1)!);
    fireEvent.click(screen.getByRole("button", { name: "确认" }));

    expect(onChange).toHaveBeenCalledTimes(1);
    const updated = onChange.mock.calls[0]?.[0] as TopologyDraft;
    expect(updated.components[0]?.secrets).toEqual([{ key: "REDIS_PASSWORD", secret_id: "sec-1", secret_version: 1 }]);
    expect(updated.components[0]?.secret_ops).toEqual([{ key: "REDIS_PASSWORD", operation: "clear" }]);
  });
});
