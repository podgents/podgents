import { describe, expect, it } from "vitest";

import { healthDraftFromConfig, healthDraftToConfig } from "@/components/apps/configHelpers";

describe("health check draft", () => {
  it("keeps the saved http port when editing other fields", () => {
    const saved = { type: "http" as const, path: "/readyz", port: 9091 };
    const draft = { ...healthDraftFromConfig(saved), path: "/healthz" };
    expect(healthDraftToConfig(draft, saved)).toMatchObject({ type: "http", path: "/healthz", port: 9091 });
  });

  it("does not carry a tcp port into an http probe", () => {
    const saved = { type: "tcp" as const, port: 5432 };
    expect(healthDraftToConfig({ type: "http", path: "/readyz", port: "5432", command: "" }, saved)).not.toHaveProperty("port");
  });
});
