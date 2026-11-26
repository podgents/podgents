-- Local dev event fixture (reproducible read-only event stream for local testing).
--
-- Usage (local PostgreSQL container):
--   docker compose -f deploy/dev/docker-compose.yml exec -T postgres \
--     psql -U podgents -d podgents -v ws=<workspace_id> -f - < web/scripts/dev-events.sql
--
-- Scenario: a single free-discussion round with 5 agents in
--   thinking / processing / done / waiting / failed, then the round goes silent.

BEGIN;

DELETE FROM event_journal WHERE workspace_id = :'ws'::uuid;

INSERT INTO event_journal
  (workspace_id, sequence, event_id, type, schema_version, occurred_at, source_kind, source_id,
   trace_id, correlation_id, subject, versions, payload)
VALUES
-- User starts the round
(:'ws'::uuid, 1, '11111111-0000-4000-8000-000000000001', 'message.created', 'v1', '2026-11-03T06:00:01Z',
 'user', 'user-lin', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","message_id":"c1d2e3f4-0000-4000-8000-000000000002"}',
 '{"agent_config_version":12,"tool":"claude-code","tool_version":"2.1.270"}',
 '{"kind":"user","author_id":"user-lin","body_format":"markdown","visible_to":"participants"}'),

(:'ws'::uuid, 2, '11111111-0000-4000-8000-000000000002', 'round.opened', 'v1', '2026-11-03T06:00:02Z',
 'user', 'user-lin', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","round_id":"a1b2c3d4-0000-4000-8000-000000000001"}',
 '{}',
 '{"trigger_message_id":"c1d2e3f4-0000-4000-8000-000000000002","mode":"free"}'),

-- Atlas is delivered and queued
(:'ws'::uuid, 3, '11111111-0000-4000-8000-000000000003', 'message.delivered', 'v1', '2026-11-03T06:00:03Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","message_id":"c1d2e3f4-0000-4000-8000-000000000002","agent_id":"a0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"status":"delivered","appended_to_run_id":"f0000000-0000-4000-8000-00000000000a"}'),

(:'ws'::uuid, 4, '11111111-0000-4000-8000-000000000004', 'run.queued', 'v1', '2026-11-03T06:00:04Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000a","agent_id":"a0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"correlation_id":"corr-t01","queue_position":1,"reason":"serial_topic_agent"}'),

(:'ws'::uuid, 5, '11111111-0000-4000-8000-000000000005', 'run.queued', 'v1', '2026-11-03T06:00:05Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000c","agent_id":"a0000000-0000-4000-8000-00000000000c"}',
 '{}',
 '{"correlation_id":"corr-t01","queue_position":2,"reason":"capacity"}'),

-- Atlas / Forge start executing (thinking)
(:'ws'::uuid, 6, '11111111-0000-4000-8000-000000000006', 'run.started', 'v1', '2026-11-03T06:00:06Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000a","attempt_id":"b0000000-0000-4000-8000-00000000000a","machine_id":"build-02","agent_id":"a0000000-0000-4000-8000-00000000000a"}',
 '{"agent_config_version":12,"tool":"claude-code","tool_version":"2.1.270"}',
 '{"tool":"claude-code","tool_version":"2.1.270","model":"claude-sonnet-5","session_reuse":"resumed","dir_reuse":"resumed"}'),

(:'ws'::uuid, 7, '11111111-0000-4000-8000-000000000007', 'run.started', 'v1', '2026-11-03T06:00:07Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000d","attempt_id":"b0000000-0000-4000-8000-00000000000d","machine_id":"build-02","agent_id":"a0000000-0000-4000-8000-00000000000d"}',
 '{"agent_config_version":12,"tool":"pi","tool_version":"1.4.0"}',
 '{"tool":"pi","tool_version":"1.4.0","model":"claude-sonnet-5","session_reuse":"new","dir_reuse":"new"}'),

(:'ws'::uuid, 8, '11111111-0000-4000-8000-000000000008', 'run.progress', 'v1', '2026-11-03T06:00:08Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000a","agent_id":"a0000000-0000-4000-8000-00000000000a","attempt_id":"b0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"phase":"thinking","summary_key":"run.thinking.plan","elapsed_ms":900}'),

-- Tool call begins (processing)
(:'ws'::uuid, 9, '11111111-0000-4000-8000-000000000009', 'run.progress', 'v1', '2026-11-03T06:00:09Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000a","agent_id":"a0000000-0000-4000-8000-00000000000a","attempt_id":"b0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"phase":"tool_call","tool_call_id":"call-1","tool_name":"Bash","summary_key":"run.tool.bash","elapsed_ms":1200}'),

(:'ws'::uuid, 10, '11111111-0000-4000-8000-000000000010', 'run.progress', 'v1', '2026-11-03T06:00:10Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000d","agent_id":"a0000000-0000-4000-8000-00000000000d","attempt_id":"b0000000-0000-4000-8000-00000000000d"}',
 '{}',
 '{"phase":"tool_call","tool_call_id":"call-2","tool_name":"Grep","summary_key":"run.tool.grep","elapsed_ms":640}'),

-- Atlas finishes and produces a visible reply (done)
(:'ws'::uuid, 11, '11111111-0000-4000-8000-000000000011', 'run.succeeded', 'v1', '2026-11-03T06:00:11Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000a","agent_id":"a0000000-0000-4000-8000-00000000000a","attempt_id":"b0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"attempt_id":"b0000000-0000-4000-8000-00000000000a","duration_ms":18000,"result_message_id":"c1d2e3f4-0000-4000-8000-000000000003","usage":{"input_tokens":1200,"output_tokens":320,"cache_read_tokens":800,"cache_creation_tokens":0,"completeness":"complete"}}'),

(:'ws'::uuid, 12, '11111111-0000-4000-8000-000000000012', 'message.created', 'v1', '2026-11-03T06:00:12Z',
 'agent', 'Atlas', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","message_id":"c1d2e3f4-0000-4000-8000-000000000003"}',
 '{}',
 '{"kind":"agent","author_id":"Atlas","body_format":"markdown","agent_run_id":"f0000000-0000-4000-8000-00000000000a","visible_to":"participants"}'),

(:'ws'::uuid, 13, '11111111-0000-4000-8000-000000000013', 'message.processed', 'v1', '2026-11-03T06:00:13Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","message_id":"c1d2e3f4-0000-4000-8000-000000000002","agent_id":"a0000000-0000-4000-8000-00000000000a"}',
 '{}',
 '{"watermark":42,"run_id":"f0000000-0000-4000-8000-00000000000a","reply":true}'),

-- Beacon starts then fails (failed)
(:'ws'::uuid, 14, '11111111-0000-4000-8000-000000000014', 'run.started', 'v1', '2026-11-03T06:00:14Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000b","attempt_id":"b0000000-0000-4000-8000-00000000000b","machine_id":"ops-runner-01","agent_id":"a0000000-0000-4000-8000-00000000000b"}',
 '{"agent_config_version":12,"tool":"codex","tool_version":"0.164.0"}',
 '{"tool":"codex","tool_version":"0.164.0","model":"gpt-5-codex","session_reuse":"new","dir_reuse":"new"}'),

(:'ws'::uuid, 15, '11111111-0000-4000-8000-000000000015', 'run.progress', 'v1', '2026-11-03T06:00:15Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000b","agent_id":"a0000000-0000-4000-8000-00000000000b","attempt_id":"b0000000-0000-4000-8000-00000000000b"}',
 '{}',
 '{"phase":"tool_result","tool_call_id":"call-3","tool_name":"kubectl","summary_key":"run.tool.result","elapsed_ms":2400}'),

(:'ws'::uuid, 16, '11111111-0000-4000-8000-000000000016', 'run.failed', 'v1', '2026-11-03T06:00:16Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000b","agent_id":"a0000000-0000-4000-8000-00000000000b","attempt_id":"b0000000-0000-4000-8000-00000000000b"}',
 '{}',
 '{"attempt_id":"b0000000-0000-4000-8000-00000000000b","code":"cluster_unreachable","failure_stage":"tool","retryable":true,"continue_key":"run.continue.retry"}'),

-- Agents not yet started are still waiting; Forge keeps processing
(:'ws'::uuid, 17, '11111111-0000-4000-8000-000000000017', 'run.waiting', 'v1', '2026-11-03T06:00:17Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000c","agent_id":"a0000000-0000-4000-8000-00000000000c"}',
 '{}',
 '{"reason":"capacity","detail_key":"run.waiting.capacity"}'),

(:'ws'::uuid, 18, '11111111-0000-4000-8000-000000000018', 'run.progress', 'v1', '2026-11-03T06:00:18Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","run_id":"f0000000-0000-4000-8000-00000000000d","agent_id":"a0000000-0000-4000-8000-00000000000d","attempt_id":"b0000000-0000-4000-8000-00000000000d"}',
 '{}',
 '{"phase":"tool_result","tool_call_id":"call-4","tool_name":"go test","summary_key":"run.tool.result","elapsed_ms":3200}'),

-- Round goes silent: all participants processed up to the latest watermark, nothing running or queued
(:'ws'::uuid, 19, '11111111-0000-4000-8000-000000000019', 'round.silent', 'v1', '2026-11-03T06:00:19Z',
 'daemon', 'daemon-1', 'trace-t01', 'corr-t01',
 '{"topic_id":"5b0f2f4e-9f3a-4c2b-8d6a-1c2b3d4e5f60","round_id":"a1b2c3d4-0000-4000-8000-000000000001"}',
 '{}',
 '{"watermark":42}');

COMMIT;
