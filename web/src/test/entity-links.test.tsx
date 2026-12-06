import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { AgentAvatarStack } from "@/components/agents/AgentMark";
import { EntityLink } from "@/components/ui/entity-link";
import { entityHref, entityPath, runHref } from "@/lib/entityRoutes";
import { objectDetailRoute } from "@/lib/ops";

describe("Unified entity navigation routes and EntityLink", () => {
  it("resolves canonical routes for every entity kind and guards empty or unassigned ids", () => {
    expect(entityPath("topic", "t1")).toBe("topics/t1");
    expect(entityPath("agent", "a1")).toBe("agents/a1");
    expect(entityPath("app", "app1")).toBe("apps/app1");
    expect(entityPath("project", "p1")).toBe("projects/p1");
    expect(entityPath("group", "g1")).toBe("groups/g1");
    expect(entityPath("automation", "wf1")).toBe("automations/wf1");
    expect(entityPath("machine", "m1")).toBe("infra/machines/m1");
    expect(entityPath("cluster", "c1")).toBe("infra/clusters/c1");
    expect(entityPath("environment", "e1")).toBe("infra/environments/e1");

    expect(entityHref("agent", "a1")).toBe("#/agents/a1");
    expect(runHref("t1", "r1")).toBe("#/topics/t1/runs/r1");

    expect(entityPath("agent", "")).toBeNull();
    expect(entityPath("agent", "   ")).toBeNull();
    expect(entityPath("agent", "unassigned")).toBeNull();
    expect(entityHref("agent", null)).toBeNull();
    expect(entityHref("app", undefined)).toBeNull();

    expect(objectDetailRoute("app", "app1")).toBe("apps/app1");
    expect(objectDetailRoute("cluster", "c1")).toBe("infra/clusters/c1");
    expect(objectDetailRoute("machine", "m1")).toBe("infra/machines/m1");
    expect(objectDetailRoute("environment", "e1")).toBe("infra/environments/e1");
    expect(objectDetailRoute("unknown", "x1")).toBeNull();
  });

  it("renders interactive anchor links that stop parent click propagation and fall back to span when unresolvable", () => {
    const onParentClick = vi.fn();

    render(
      <div onClick={onParentClick}>
        <EntityLink kind="agent" id="a1" name="Pi" variant="chip" />
        <EntityLink kind="app" id="app1" variant="inline">
          Settlement
        </EntityLink>
        <EntityLink kind="agent" id="unassigned" name="Unassigned" />
        <EntityLink kind={"workspace" as never} id="w1" name="UnknownKind" showIcon />
      </div>,
    );

    const agentLink = screen.getByRole("link", { name: "Pi" });
    expect(agentLink.getAttribute("href")).toBe("#/agents/a1");
    fireEvent.click(agentLink);
    expect(onParentClick).not.toHaveBeenCalled();

    const appLink = screen.getByRole("link", { name: "Settlement" });
    expect(appLink.getAttribute("href")).toBe("#/apps/app1");

    expect(screen.queryByRole("link", { name: "Unassigned" })).toBeNull();
    expect(screen.getByText("Unassigned").tagName).toBe("SPAN");
    expect(screen.queryByRole("link", { name: "UnknownKind" })).toBeNull();
    expect(screen.getByText("UnknownKind").tagName).toBe("SPAN");
  });

  it("wraps avatars in clickable agent links when AgentAvatarStack is interactive", () => {
    render(
      <AgentAvatarStack
        interactive
        agents={[
          { id: "a1", name: "Pi", running: true },
          { id: "a2", name: "Static Reviewer" },
        ]}
      />,
    );

    expect(screen.getByRole("link", { name: "Pi" }).getAttribute("href")).toBe("#/agents/a1");
    expect(screen.getByRole("link", { name: "Static Reviewer" }).getAttribute("href")).toBe("#/agents/a2");
  });
});
