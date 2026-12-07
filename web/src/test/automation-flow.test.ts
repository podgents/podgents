import { describe, expect, it } from "vitest";

import {
  appendStep,
  blankStep,
  canRelocateStep,
  cloneStep,
  countSteps,
  cronPresetKey,
  findStepLocation,
  insertStep,
  moveStep,
  patchStep,
  relocateStep,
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
      true_steps: [
        { id: "then", kind: "agent", agent_id: "a-1", instruction: "fix" },
        { id: "then-2", kind: "agent", agent_id: "a-2", instruction: "verify" },
      ],
      false_steps: [{ id: "else", kind: "agent", agent_id: "a-1", instruction: "noop" }],
    },
    {
      id: "loop",
      kind: "loop",
      condition: "while work",
      max_iterations: 3,
      body: [
        { id: "body", kind: "agent", agent_id: "a-1", instruction: "next" },
        {
          id: "inner-branch",
          kind: "condition",
          condition: "if done",
          true_steps: [{ id: "exit", kind: "break" }],
          false_steps: [],
        },
      ],
    },
  ];
}

describe("workflow step tree", () => {
  it("counts every nested step", () => {
    expect(countSteps(tree())).toBe(9);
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
    expect(loop?.body).toHaveLength(3);
    expect(next).toHaveLength(3);
  });

  it("inserts at a specific index in root and nested containers", () => {
    const step = { id: "inserted", kind: "agent" as const, agent_id: "a-1", instruction: "prep" };
    const nextRoot = insertStep(tree(), null, "root", 1, step);
    expect(nextRoot.map((item) => item.id)).toEqual(["agent", "inserted", "branch", "loop"]);

    const nextBranch = insertStep(tree(), "branch", "true", 1, step);
    const branch = nextBranch.find((item) => item.id === "branch");
    expect(branch?.true_steps?.map((item) => item.id)).toEqual(["then", "inserted", "then-2"]);
  });

  it("removes nested nodes and leaves the rest intact", () => {
    const next = removeStep(tree(), "then");
    const branch = next.find((step) => step.id === "branch");
    expect(branch?.true_steps?.map((step) => step.id)).toEqual(["then-2"]);
    expect(branch?.false_steps?.length).toBe(1);
  });

  it("reorders steps within root and nested containers", () => {
    const rootMoved = moveStep(tree(), "loop", -1);
    expect(rootMoved.map((step) => step.id)).toEqual(["agent", "loop", "branch"]);

    const nestedMoved = moveStep(tree(), "then-2", -1);
    const branch = nestedMoved.find((step) => step.id === "branch");
    expect(branch?.true_steps?.map((step) => step.id)).toEqual(["then-2", "then"]);

    expect(moveStep(tree(), "then", -1)).toEqual(tree());
  });

  it("locates nested steps with ancestor path and loop context", () => {
    const loc = findStepLocation(tree(), "exit");
    expect(loc?.parentId).toBe("inner-branch");
    expect(loc?.container).toBe("true");
    expect(loc?.inLoop).toBe(true);
    expect(loc?.path.map((segment) => `${segment.step.id}:${segment.container}`)).toEqual([
      "loop:body",
      "inner-branch:true",
    ]);
  });

  it("relocates steps across containers while blocking invalid moves", () => {
    const moved = relocateStep(tree(), "else", "branch", "true", 0);
    const branch = moved.find((step) => step.id === "branch");
    expect(branch?.true_steps?.map((step) => step.id)).toEqual(["else", "then", "then-2"]);
    expect(branch?.false_steps).toHaveLength(0);

    // Reject dropping a container into its own descendant.
    expect(canRelocateStep(tree(), "loop", "inner-branch", "false", 0)).toBe(false);
    // Reject dragging a break or a branch carrying an unguarded break outside a loop.
    expect(canRelocateStep(tree(), "exit", null, "root", 0)).toBe(false);
    expect(canRelocateStep(tree(), "inner-branch", "branch", "false", 0)).toBe(false);
    // Moving the loop itself with its enclosed break stays valid.
    expect(canRelocateStep(tree(), "loop", null, "root", 0)).toBe(true);
  });

  it("clones nested steps with distinct ids", () => {
    const branch = tree()[1]!;
    const copy = cloneStep(branch);
    expect(copy.id).not.toBe(branch.id);
    expect(copy.true_steps?.[0]?.id).not.toBe(branch.true_steps?.[0]?.id);
    expect(copy.true_steps?.[0]?.instruction).toBe("fix");
  });

  it("recognises the shipped cron presets", () => {
    expect(cronPresetKey("0 9 * * 1-5")).toBe("automation.cron.weekdays9");
    expect(cronPresetKey("5 4 * * *")).toBeNull();
  });
});
