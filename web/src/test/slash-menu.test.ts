import { describe, expect, it } from "vitest";

import type { Agent, RuntimeMCPServer, RuntimeSkill, Skill } from "@/lib/catalog";
import type { TopicResource } from "@/lib/conversation";
import type { Connection } from "@/lib/identity";
import type { WorkspaceRepository } from "@/lib/repositories";
import {
  buildSlashItems,
  extractSlashQuery,
  filterSlashItems,
  replaceSlashToken,
} from "@/lib/slashMenu";
import { buildVisibleSlashLayout } from "@/components/topics/SlashMenu";

describe("slash trigger parsing", () => {
  it("extracts active slash queries at line start, after whitespace, or after CJK text", () => {
    expect(extractSlashQuery("/")).toBe("");
    expect(extractSlashQuery("/agent-browser")).toBe("agent-browser");
    expect(extractSlashQuery("请帮我用 /mcp:linear")).toBe("mcp:linear");
    expect(extractSlashQuery("帮我用/技能")).toBe("技能");
    expect(extractSlashQuery("line 1\n/pdf")).toBe("pdf");
  });

  it("ignores URLs, paths, double slashes, and closed queries", () => {
    expect(extractSlashQuery("")).toBeNull();
    expect(extractSlashQuery("hello")).toBeNull();
    expect(extractSlashQuery("https://example.com/a")).toBeNull();
    expect(extractSlashQuery("http://")).toBeNull();
    expect(extractSlashQuery("//comment")).toBeNull();
    expect(extractSlashQuery("src/components/App.tsx")).toBeNull();
    expect(extractSlashQuery("./local")).toBeNull();
    expect(extractSlashQuery("../parent")).toBeNull();
    expect(extractSlashQuery("~/notes")).toBeNull();
    expect(extractSlashQuery("/agent-browser ")).toBeNull();
  });

  it("replaces the active slash token without duplicating trailing spaces", () => {
    expect(replaceSlashToken("/ag", "", "/agent-browser ")).toEqual({
      value: "/agent-browser ",
      caret: "/agent-browser ".length,
    });
    expect(replaceSlashToken("use /ag", " to test", "/agent-browser ")).toEqual({
      value: "use /agent-browser to test",
      caret: "use /agent-browser ".length,
    });
    expect(replaceSlashToken("check /up", "", "")).toEqual({
      value: "check ",
      caret: "check ".length,
    });
  });
});

describe("slash item building and filtering", () => {
  const AGENT: Agent = {
    id: "agent-1",
    name: "Gemini Neon",
    visibility: "public",
    public: true,
    enabled: true,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m-1",
    tool: "antigravity",
    model: "gemini",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: [],
    grantable_permission_points: [],
    can_use: true,
    skills: [
      { id: "sk-1", name: "agent-browser", version: 1, available: true },
      { id: "sk-missing", name: "stale-skill", version: 1, available: false },
    ],
    runtime_skills: [
      { tool: "antigravity", name: "disabled-skill", path: "/skills/disabled", enabled: false },
    ],
    mcp_servers: [
      { connection_id: "conn-1", name: "linear", endpoint: "https://mcp.linear.app/sse", available: true },
    ],
    variables: [],
    avatar: "",
    created_by: "u-1",
    created_at: "",
    updated_at: "",
  };

  const WORKSPACE_SKILLS: Skill[] = [
    {
      id: "sk-1",
      name: "agent-browser",
      description: "Automate browser tasks",
      content: "",
      version: 1,
      source: "builtin",
      auto_update: false,
      created_at: "",
      updated_at: "",
    },
    {
      id: "sk-2",
      name: "unbound-skill",
      description: "Workspace only",
      content: "",
      version: 1,
      source: "manual",
      auto_update: false,
      created_at: "",
      updated_at: "",
    },
  ];

  const WORKSPACE_MCP: Connection[] = [
    {
      id: "conn-1",
      kind: "mcp",
      name: "linear",
      endpoint: "https://mcp.linear.app/sse",
      secret_configured: true,
      created_at: "",
      updated_at: "",
    } as Connection,
    {
      id: "conn-2",
      kind: "mcp",
      name: "figma",
      endpoint: "https://mcp.figma.com",
      secret_configured: false,
      created_at: "",
      updated_at: "",
    } as Connection,
  ];

  const RUNTIME_SKILLS = new Map<string, RuntimeSkill[]>([
    [
      "m-1",
      [
        { tool: "antigravity", name: "agent-browser", description: "Duplicate", path: "/dup", hash: "1" },
        { tool: "antigravity", name: "lark-doc", description: "Read Lark docs", path: "/skills/lark-doc", hash: "2" },
        { tool: "antigravity", name: "disabled-skill", description: "Should be skipped", path: "/skills/disabled", hash: "3" },
        { tool: "claude-code", name: "other-tool-skill", description: "Wrong tool", path: "/skills/other", hash: "4" },
      ],
    ],
  ]);

  const RUNTIME_MCP = new Map<string, RuntimeMCPServer[]>([
    [
      "m-1",
      [
        { tool: "antigravity", name: "linear", transport: "http" },
        { tool: "antigravity", name: "github", transport: "stdio" },
        { tool: "claude-code", name: "codex-only-mcp", transport: "stdio" },
      ],
    ],
  ]);

  const TOPIC_RESOURCES: TopicResource[] = [
    {
      kind: "file",
      created_at: "2026-12-09T09:00:00Z",
      file: {
        file_id: "11111111-1111-4111-8111-111111111111",
        name: "design.png",
        content_type: "image/png",
        size_bytes: 2048,
        status: "attached",
      },
    },
    {
      kind: "file",
      created_at: "2026-12-09T08:00:00Z",
      file: {
        file_id: "22222222-2222-4222-8222-222222222222",
        name: "deleted.pdf",
        content_type: "application/pdf",
        size_bytes: 1024,
        status: "missing",
      },
    },
  ];

  const REPOS: WorkspaceRepository[] = [
    {
      id: "repo-1",
      name: "podgents",
      url: "https://github.com/podgents/podgents",
      default_branch: "main",
      worktree_count: 1,
      caches: [],
      machine_count: 1,
      created_at: "",
      updated_at: "",
    },
  ];

  it("collects participating agents' bound and enabled runtime skills/MCPs, files, repos, and commands", () => {
    const items = buildSlashItems({
      agents: [AGENT],
      workspaceSkills: WORKSPACE_SKILLS,
      workspaceMcp: WORKSPACE_MCP,
      runtimeSkillsByMachine: RUNTIME_SKILLS,
      runtimeMcpByMachine: RUNTIME_MCP,
      topicResources: TOPIC_RESOURCES,
      repositories: REPOS,
      uploadLabel: "上传文件",
      subtopicLabel: "新建子话题",
      canUpload: true,
      canOpenSubtopic: true,
    });

    const skills = items.filter((item) => item.category === "skill");
    expect(skills.map((item) => item.label)).toEqual(["/agent-browser", "/lark-doc"]);
    expect(skills[0]?.detail).toBe("Automate browser tasks");

    const mcps = items.filter((item) => item.category === "mcp");
    expect(mcps.map((item) => item.label)).toEqual(["linear", "github"]);
    expect(mcps[0]?.insertText).toBe("/mcp:linear ");
    expect(mcps[0]?.detail).toBe("mcp.linear.app");
    expect(mcps[1]?.detail).toBe("stdio");

    const files = items.filter((item) => item.category === "file");
    expect(files.map((item) => item.label)).toEqual(["上传文件", "design.png"]);
    expect(files[1]?.insertText).toBe("![design.png](attachment:11111111-1111-4111-8111-111111111111) ");

    const repos = items.filter((item) => item.category === "repo");
    expect(repos.map((item) => item.label)).toEqual(["podgents"]);

    const commands = items.filter((item) => item.category === "command");
    expect(commands.map((item) => item.label)).toEqual(["新建子话题"]);
  });

  it("falls back to workspace skills and MCP connections when no agents are selected", () => {
    const items = buildSlashItems({
      agents: [],
      workspaceSkills: WORKSPACE_SKILLS,
      workspaceMcp: WORKSPACE_MCP,
      runtimeSkillsByMachine: new Map(),
      runtimeMcpByMachine: new Map(),
      topicResources: [],
      repositories: [],
      uploadLabel: "Upload file",
    });

    expect(items.filter((item) => item.category === "skill").map((item) => item.label)).toEqual([
      "/agent-browser",
      "/unbound-skill",
    ]);
    expect(items.filter((item) => item.category === "mcp").map((item) => item.label)).toEqual(["linear", "figma"]);
  });

  it("filters by query, mcp: prefix, and category aliases with prefix matches ranked first", () => {
    const items = buildSlashItems({
      agents: [AGENT],
      workspaceSkills: WORKSPACE_SKILLS,
      workspaceMcp: WORKSPACE_MCP,
      runtimeSkillsByMachine: RUNTIME_SKILLS,
      runtimeMcpByMachine: RUNTIME_MCP,
      topicResources: TOPIC_RESOURCES,
      repositories: REPOS,
      uploadLabel: "上传文件",
    });

    expect(filterSlashItems(items, "lark", "all").map((item) => item.label)).toEqual(["/lark-doc"]);
    expect(filterSlashItems(items, "mcp:git", "all").map((item) => item.label)).toEqual(["github"]);
    expect(filterSlashItems(items, "文件", "all").map((item) => item.label)).toEqual(["上传文件", "design.png"]);
    expect(filterSlashItems(items, "", "mcp").map((item) => item.label)).toEqual(["linear", "github"]);
  });

  it("caps long categories in the unfiltered overview while keeping all items searchable", () => {
    const manySkills: Skill[] = Array.from({ length: 8 }, (_, index) => ({
      id: `sk-${index}`,
      name: `skill-${index}`,
      content: "",
      version: 1,
      source: "manual",
      auto_update: false,
      created_at: "",
      updated_at: "",
    }));
    const items = buildSlashItems({
      agents: [],
      workspaceSkills: manySkills,
      workspaceMcp: WORKSPACE_MCP,
      runtimeSkillsByMachine: new Map(),
      runtimeMcpByMachine: new Map(),
      topicResources: [],
      repositories: [],
      uploadLabel: "上传文件",
    });

    const overview = buildVisibleSlashLayout(items, "", "all");
    const skillGroup = overview.groups.find((group) => group.category === "skill");
    expect(skillGroup?.items).toHaveLength(3);
    expect(skillGroup?.totalCount).toBe(8);

    const skillTab = buildVisibleSlashLayout(items, "", "skill");
    expect(skillTab.flatItems).toHaveLength(8);

    const search = buildVisibleSlashLayout(items, "skill-7", "all");
    expect(search.flatItems.map((item) => item.label)).toEqual(["/skill-7"]);
  });

  it("orders search groups by best match rank so prefix hits beat substring hits across categories", () => {
    const items = buildSlashItems({
      agents: [],
      workspaceSkills: [
        {
          id: "sk-dom",
          name: "domain-modeling",
          content: "",
          version: 1,
          source: "manual",
          auto_update: false,
          created_at: "",
          updated_at: "",
        },
      ],
      workspaceMcp: WORKSPACE_MCP,
      runtimeSkillsByMachine: new Map(),
      runtimeMcpByMachine: new Map(),
      topicResources: [],
      repositories: [],
      uploadLabel: "上传文件",
    });

    const layout = buildVisibleSlashLayout(items, "lin", "all");
    expect(layout.flatItems.map((item) => item.label)).toEqual(["linear", "/domain-modeling"]);
    expect(layout.groups.map((group) => group.category)).toEqual(["mcp", "skill"]);
  });
});
