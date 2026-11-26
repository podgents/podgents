import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { countChanges, draftFrom, emptyDraft, toAgentWrite } from "@/components/agents/draft";
import { formatLaunchArgs, launchArgsIssue, parseLaunchArgs } from "@/components/agents/launchArgs";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";

/**
 * Custom launch arguments:
 * Tokenizes input like a command line, preserving spaces inside quotes, and saves an argument array.
 * Unclosed quotes block saving, and saved arguments are repopulated for editing.
 */

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          {node}
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>
  );
}

const agent = (launchArgs: string[]): Agent =>
  ({
    id: "agent-1",
    name: "Forge",
    visibility: "private",
    public: false,
    enabled: true,
    config_version: 3,
    machine_id: "machine-1",
    tool: "claude-code",
    model: "",
    thinking_level: "",
    fast_mode: false,
    launch_args: launchArgs,
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
      skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "user-1",
    created_at: "2026-11-06T00:00:00Z",
    updated_at: "2026-11-06T00:00:00Z",
  }) as Agent;

describe("启动参数分词", () => {
  it("按空白分词，并保留引号内的空格", () => {
    expect(parseLaunchArgs("--max-turns 12").args).toEqual(["--max-turns", "12"]);
    expect(parseLaunchArgs(`--append-system-prompt "keep it short"`).args).toEqual([
      "--append-system-prompt",
      "keep it short",
    ]);
    expect(parseLaunchArgs(`--tag 'a b' --tag=2`).args).toEqual(["--tag", "a b", "--tag=2"]);
  });

  it("不做变量展开或通配符处理：原样交给工具", () => {
    expect(parseLaunchArgs("--dir $HOME/*").args).toEqual(["--dir", "$HOME/*"]);
  });

  it("反斜杠转义引号并允许空参数", () => {
    expect(parseLaunchArgs(`--flag "a\\"b"`).args).toEqual(["--flag", 'a"b']);
    expect(parseLaunchArgs(`--flag ""`).args).toEqual(["--flag", ""]);
  });

  it("未闭合的引号或末尾孤立转义不能保存", () => {
    expect(launchArgsIssue(`--flag "open`)).toBe(true);
    expect(launchArgsIssue("--flag 'open")).toBe(true);
    expect(launchArgsIssue("--flag \\")).toBe(true);
    expect(launchArgsIssue("")).toBe(false);
    expect(launchArgsIssue(`--flag "closed"`)).toBe(false);
  });

  it("回填文本再解析得到同一组参数", () => {
    const args = ["--max-turns", "12", "keep it short", "", 'a"b', "back\\slash"];
    expect(parseLaunchArgs(formatLaunchArgs(args)).args).toEqual(args);
  });
});

describe("启动参数草稿", () => {
  it("草稿按已保存参数回填，重新排版不算修改", () => {
    const base = draftFrom(agent(["--max-turns", "12"]));
    expect(base.launchArgs).toBe("--max-turns 12");
    expect(countChanges(base, { ...base, launchArgs: "--max-turns  12 " })).toBe(0);
    expect(countChanges(base, { ...base, launchArgs: "--max-turns 13" })).toBe(1);
    expect(countChanges(base, { ...base, launchArgs: "" })).toBe(1);
  });

  it("保存请求下发参数数组而不是原始文本", () => {
    const draft = { ...emptyDraft(), name: "Forge", machine_id: "machine-1" };
    const write = toAgentWrite({ ...draft, launchArgs: `--max-turns 12 --tag "a b"` });
    expect(write.launch_args).toEqual(["--max-turns", "12", "--tag", "a b"]);
    expect(toAgentWrite(draft).launch_args).toEqual([]);
  });
});

describe("启动参数字段", () => {
  const base = { ...emptyDraft(), machine_id: "machine-1", name: "Forge" };

  it("展示已保存参数，并随输入回传原始文本", () => {
    const onChange = vi.fn();
    render(
      wrap(
        <AgentBasicFields
          draft={{ ...base, launchArgs: formatLaunchArgs(["--max-turns", "12"]) }}
          machines={null}
          errors={{}}
          onChange={onChange}
        />,
      ),
    );
    const input = screen.getByLabelText("启动参数") as HTMLInputElement;
    expect(input.value).toBe("--max-turns 12");
    fireEvent.change(input, { target: { value: "--verbose" } });
    expect(onChange).toHaveBeenCalledWith({ launchArgs: "--verbose" });
  });

  it("未闭合引号就地提示，不提交保存", () => {
    render(
      wrap(
          <AgentBasicFields
            draft={{ ...base, launchArgs: `--flag "open` }}
            machines={null}
            errors={{}}
            onChange={() => undefined}
          />,
        ),
    );
    expect(screen.getByText("引号需要成对")).toBeTruthy();
  });
});

