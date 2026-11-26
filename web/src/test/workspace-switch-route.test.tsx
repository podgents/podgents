import { beforeEach, describe, expect, it } from "vitest";
import { render } from "@testing-library/react";

import { parseRoute, sectionListPath, useWorkspaceSwitchReset } from "@/lib/router";

function Harness({ workspaceId, path }: { workspaceId: string; path: string }) {
  useWorkspaceSwitchReset(workspaceId, parseRoute(`#/${path}`));
  return null;
}

function open(path: string) {
  window.location.hash = `#/${path}`;
}

beforeEach(() => {
  window.location.hash = "";
});

/**
 * Records carry ids that only exist in one workspace, so switching workspaces must
 * return to the section's list instead of leaving the new workspace with an unknown id.
 * A reload keeps its deep link because the first resolved workspace is not a switch.
 */
describe("工作空间切换后的路由", () => {
  it("在话题里切换工作空间后回到话题列表", () => {
    open("topics/t1");
    const view = render(<Harness workspaceId="w1" path="topics/t1" />);
    expect(window.location.hash).toBe("#/topics/t1");

    view.rerender(<Harness workspaceId="w2" path="topics/t1" />);
    expect(window.location.hash).toBe("#/topics");
  });

  it("切换后的列表页替换旧地址，返回键不会再落到旧话题", () => {
    window.history.replaceState(null, "", "#/start");
    window.location.hash = "#/topics/t1";
    const before = window.history.length;

    const view = render(<Harness workspaceId="w1" path="topics/t1" />);
    view.rerender(<Harness workspaceId="w2" path="topics/t1" />);

    expect(window.location.hash).toBe("#/topics");
    expect(window.history.length).toBe(before);
  });

  it("刷新页面时保留深链接", () => {
    open("topics/t1");
    render(<Harness workspaceId="w1" path="topics/t1" />);
    expect(window.location.hash).toBe("#/topics/t1");
  });

  it("切换工作空间后保留当前模块，只丢掉记录 id", () => {
    const cases: Array<[string, string, string]> = [
      ["topics/t1/runs/r1", "w2", "topics"],
      ["agents/a1", "w2", "agents"],
      ["groups/g1", "w2", "groups"],
      ["projects/p1", "w2", "projects"],
      ["apps/a1/release", "w2", "apps"],
      ["automations/al1", "w2", "automations"],
      ["automations?group=g1", "w2", "automations"],
      ["infra/clusters/c1", "w2", "infra/clusters"],
    ];

    for (const [path, workspaceId, expected] of cases) {
      open(path);
      const view = render(<Harness workspaceId="w1" path={path} />);
      view.rerender(<Harness workspaceId={workspaceId} path={path} />);
      expect(window.location.hash, path).toBe(`#/${expected}`);
      view.unmount();
    }
  });

  it("列表页和设置页在切换后保持不动", () => {
    for (const path of ["topics", "agents", "settings/members"]) {
      open(path);
      const view = render(<Harness workspaceId="w1" path={path} />);
      view.rerender(<Harness workspaceId="w2" path={path} />);
      expect(window.location.hash, path).toBe(`#/${path}`);
      view.unmount();
    }
  });

  it("只有带记录 id 的路由才有对应的列表页", () => {
    expect(sectionListPath(parseRoute("#/settings/members"))).toBeNull();
    expect(sectionListPath(parseRoute("#/infra/machines"))).toBeNull();
    expect(sectionListPath(parseRoute("#/app/a1/versions"))).toBe("apps");
  });
});
