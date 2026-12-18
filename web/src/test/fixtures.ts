import type { EventEnvelope } from "@contracts/event-envelope";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Machine } from "@/lib/catalog";
import type { Message, MessageAttachment, Topic } from "@/lib/conversation";
import type { AppBuild, AppEnvConfig, Release, ReleaseTarget } from "@/lib/delivery";
import type { Member, Session, User, WorkspaceSummary } from "@/lib/identity";
import type { TriageItem } from "@/lib/triage";

export const TEST_NOW = "2026-12-10T10:00:00Z";
export const TEST_CONFIG: ClientConfig = { baseUrl: "http://api.test", workspaceId: "ws-1", token: "tok-1" };

export function makeUser(overrides: Partial<User> = {}): User {
  return { id: "u1", email: "alice@example.com", display_name: "Alice", locale: "en", timezone: "UTC", ...overrides };
}

export function makeWorkspace(overrides: Partial<WorkspaceSummary> = {}): WorkspaceSummary {
  return { id: "ws-1", name: "Main Workspace", role: "admin", permissions: ["*"], member_count: 2, ...overrides };
}

export function makeSession(overrides: Partial<Session> = {}): Session {
  return { user: makeUser(), workspaces: [makeWorkspace()], ...overrides };
}

export function makeMember(overrides: Partial<Member> = {}): Member {
  return { user_id: "u1", role: "admin", app_ids: [], ...overrides };
}

export function makeTopic(overrides: Partial<Topic> = {}): Topic {
  return {
    id: "t1",
    workspace_id: "ws-1",
    title: "Gateway rate limit",
    visibility: "public",
    status: "in_progress",
    mode: "free",
    owner: { kind: "user", id: "u1", name: "Alice" },
    participants: [
      { kind: "user", id: "u1", name: "Alice", role: "owner" },
      { kind: "agent", id: "a1", name: "Atlas", role: "member" },
    ],
    subtopics: [],
    watermark: 1,
    pending_work: 0,
    created_by: "u1",
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    version: 1,
    ...overrides,
  };
}

export function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: "m1",
    topic_id: "t1",
    sequence: 1,
    state: "processed",
    author_kind: "user",
    author_id: "u1",
    body_format: "markdown",
    body: "Hello team",
    mentions: [],
    attachments: [],
    created_at: TEST_NOW,
    ...overrides,
  };
}

export function makeAttachment(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "f1",
    name: "image.png",
    content_type: "image/png",
    size_bytes: 2048,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

export function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: "a1",
    name: "Atlas",
    description: "Automation agent",
    visibility: "public",
    public: true,
    enabled: true,
    config_version: 1,
    runtime_kind: "machine",
    machine_id: "m1",
    tool: "claude-code",
    model: "claude-sonnet-4",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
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
    created_by: "u1",
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    ...overrides,
  };
}

export function makeMachine(overrides: Partial<Machine> = {}): Machine {
  return {
    id: "m1",
    name: "mac-studio",
    os: "darwin",
    arch: "arm64",
    daemon_state: "online",
    tools: [],
    runtime_skills: [],
    registrations: [],
    created_at: TEST_NOW,
    version: 1,
    ...overrides,
  };
}

export function makeReleaseTarget(overrides: Partial<ReleaseTarget> = {}): ReleaseTarget {
  return {
    target_id: "t1",
    cluster_id: "c1",
    cluster_name: "hz-c1",
    namespace: "podgents-app",
    state: "succeeded",
    health: "ready",
    ingress: "ready",
    replicas: 2,
    evidence: { ready_replicas: 2 },
    ...overrides,
  };
}

export function makeRelease(overrides: Partial<Release> = {}, targets: ReleaseTarget[] = [makeReleaseTarget()]): Release {
  return {
    id: "rel-abcdef",
    app_id: "app-1",
    environment_id: "env-1",
    state: "succeeded",
    intent: "deploy",
    app_version_id: "ver-1",
    app_config_version: 37,
    image_ref: "registry.example.com/pay/checkout@sha256:8f3ac91e5d2a",
    image_digest: "sha256:8f3ac91e5d2a",
    snapshot: {
      app_version_id: "ver-1",
      app_config_version: 37,
      image_ref: "registry.example.com/pay/checkout@sha256:8f3ac91e5d2a",
      secret_refs: ["TOKEN@5", "DB@2"],
      targets: [{ cluster_id: "c1", replicas: 2 }],
      database_notice: "Rollback does not reverse database migrations",
      snapshot_digest: "digest",
    },
    snapshot_digest: "digest",
    reasons: [],
    actor: { kind: "user", id: "u1" },
    targets,
    summary: {
      id: "rel-abcdef",
      app_id: "app-1",
      environment_id: "env-1",
      state: overrides.state ?? "succeeded",
      intent: "deploy",
      app_version_id: "ver-1",
      app_config_version: 37,
      actor: { kind: "user", id: "u1" },
      targets_total: targets.length,
      targets_ok: targets.filter((t) => t.state === "succeeded").length,
      targets_failed: targets.filter((t) => t.state === "failed").length,
      created_at: TEST_NOW,
    },
    created_at: TEST_NOW,
    updated_at: TEST_NOW,
    finished_at: TEST_NOW,
    ...overrides,
  };
}

export function makeBuild(overrides: Partial<AppBuild> = {}): AppBuild {
  return {
    id: "build-1",
    app_id: "app-1",
    kind: "build",
    state: "running",
    stage: "building",
    attempt: 1,
    created_at: TEST_NOW,
    ...overrides,
  };
}

export function makeAppEnvConfig(overrides: Partial<AppEnvConfig> = {}): AppEnvConfig {
  return {
    id: "cfg-1",
    app_id: "app-1",
    environment_id: "env-1",
    config_version: 38,
    app_version_id: "ver-1",
    replicas: 3,
    cluster_ids: ["c1", "c2"],
    pending: true,
    effective: [
      { target_id: "t1", cluster_id: "c1", config_version: 37 },
      { target_id: "t2", cluster_id: "c2", config_version: 37 },
    ],
    ...overrides,
  };
}

export function makeEnvelope(init: {
  type: string;
  sequence: number;
  workspaceId?: string;
  topicId?: string;
  subject?: Record<string, string>;
  payload?: Record<string, unknown>;
}): EventEnvelope {
  return {
    event_id: `evt-${init.sequence}`,
    type: init.type,
    schema_version: "v1",
    workspace_id: init.workspaceId ?? "ws-1",
    sequence: init.sequence,
    occurred_at: TEST_NOW,
    source: { kind: "daemon", id: "daemon-1" },
    subject: { topic_id: init.topicId ?? "t1", ...init.subject },
    causality: { trace_id: "trace-1" },
    versions: {},
    payload: init.payload ?? {},
  } as unknown as EventEnvelope;
}

export function makeTriageItem(overrides: Partial<TriageItem> = {}): TriageItem {
  return {
    id: "elevation:op-1",
    kind: "elevation",
    severity: "high",
    title: "infra.cluster.destroy",
    subtitle: "/clusters/prod",
    topic_id: "topic-1",
    topic_title: "Prod cleanup",
    agent_id: "agent-1",
    agent_name: "Ops Bot",
    link: "topics/topic-1/runs/run-1",
    can_act: true,
    created_at: TEST_NOW,
    expires_at: "2026-12-10T10:30:00Z",
    ...overrides,
  };
}
