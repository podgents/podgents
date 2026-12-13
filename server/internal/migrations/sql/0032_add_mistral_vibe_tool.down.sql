-- Reversible down migration: removes rows referencing mistral-vibe before restoring the previous tool constraint.
DELETE FROM agent_config_versions WHERE tool = 'mistral-vibe';
DELETE FROM agents WHERE tool = 'mistral-vibe';

ALTER TABLE agents
    DROP CONSTRAINT IF EXISTS agents_tool_check,
    ADD CONSTRAINT agents_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text, 'cline'::text, 'kilo'::text, 'goose'::text, 'command-code'::text])));

ALTER TABLE agent_config_versions
    DROP CONSTRAINT IF EXISTS agent_config_versions_tool_check,
    ADD CONSTRAINT agent_config_versions_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text, 'cline'::text, 'kilo'::text, 'goose'::text, 'command-code'::text])));
