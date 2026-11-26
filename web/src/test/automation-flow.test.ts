import { describe, expect, it } from "vitest";

import {
  appendStep,
  blankStep,
  countSteps,
  cronPresetKey,
  moveStep,
  patchStep,
  removeStep,
  type WorkflowStep,
} from "@/lib/workflows";

function tree(): WorkflowStep[] {
  return [
    { id: "agent", kind: "agent", agent_id: "a-1", instruction: "collect" },
    {
      id: "branch",
      kind: "condition",
      condition: "if failed",
      true_steps: [{ id: "then", kind: "agent", agent_id: "a-1", instruction: "fix" }],
      false_steps: [{ id: "else", kind: "break" }],
    },
    {
      id: "loop",
      kind: "loop",
      condition: "while work",
      max_iterations: 3,
      body: [{ id: "body", kind: "agent", agent_id: "a-1", instruction: "next" }],
    },
  ];
}

describe("workflow step tree", () => {
  it("counts every nested step", () => {
    expect(countSteps(tree())).toBe(6);
  });

  it("patches a node inside the false branch", () => {
    const next = patchStep(tree(), "else", { kind: "agent", agent_id: "a-2", instruction: "report" });
    const branch = next.find((step) => step.id === "branch");
    expect(branch?.false_steps?.[0]?.kind).toBe("agent");
    expect(branch?.false_steps?.[0]?.agent_id).toBe("a-2");
  });

  it("appends into a loop body without touching the root", () => {
    const step = blankStep("agent", false);
    const next = appendStep(tree(), "loop", "body", step);
    const loop = next.find((item) => item.id === "loop");
    expect(loop?.body).toHaveLength(2);
    expect(next).toHaveLength(3);
  });

  it("removes nested nodes and leaves the rest intact", () => {
    const next = removeStep(tree(), "then");
    const branch = next.find((step) => step.id === "branch");
    expect(branch?.true_steps?.length).toBe(0);
    expect(branch?.false_steps?.length).toBe(1);
  });

  it("reorders only root-level steps", () => {
    const next = moveStep(tree(), "loop", -1);
    expect(next.map((step) => step.id)).toEqual(["agent", "loop", "branch"]);
    expect(moveStep(tree(), "then", -1).map((step) => step.id)).toEqual(["agent", "branch", "loop"]);
  });

  it("recognises the shipped cron presets", () => {
    expect(cronPresetKey("0 9 * * 1-5")).toBe("automation.cron.weekdays9");
    expect(cronPresetKey("5 4 * * *")).toBeNull();
  });
});
