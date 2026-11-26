import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";

import { AgentAvatarStack } from "@/components/agents/AgentMark";

const agents = [
  { id: "run-1", name: "Static Reviewer", running: true },
  { id: "run-2", name: "Pi", running: true },
  { id: "idle-1", name: "Atlas" },
];

describe("agent avatar stack", () => {
  it("overlaps every avatar instead of spacing the running ones apart", () => {
    const { container } = render(<AgentAvatarStack agents={agents} size={20} />);
    const avatars = [...container.querySelectorAll(".ava-agent")];

    // One continuous stack: only the first avatar drops the negative margin.
    for (const avatar of avatars) expect(avatar.className).toContain("-ml-1.5");
    expect(avatars[0]?.className).toContain("first:ml-0");
    expect(container.textContent).toBe("");
  });

  it("keeps executing agents above the idle ones, in their given order", () => {
    const { container } = render(<AgentAvatarStack agents={agents} size={20} />);
    const avatars = [...container.querySelectorAll<HTMLElement>(".ava-agent")];

    expect(avatars.map((avatar) => avatar.style.zIndex)).toEqual(["3", "2", "1"]);
    expect(avatars[0]?.className).toContain("is-running");
    expect(avatars[1]?.className).toContain("is-running");
    expect(avatars[2]?.className).not.toContain("is-running");
  });
});
