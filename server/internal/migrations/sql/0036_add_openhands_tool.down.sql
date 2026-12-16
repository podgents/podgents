-- Reversible down migration: refuses to roll back while any agent or config version still references openhands.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM agents WHERE tool = 'openhands')
        OR EXISTS (SELECT 1 FROM agent_config_versions WHERE tool = 'openhands') THEN
        RAISE EXCEPTION 'cannot roll back openhands tool while agents or agent_config_versions still reference tool=''openhands''; migrate or remove those records first';
    END IF;
END
$$;

ALTER TABLE agents
    DROP CONSTRAINT IF EXISTS agents_tool_check,
    ADD CONSTRAINT agents_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text, 'cline'::text, 'kilo'::text, 'goose'::text, 'command-code'::text, 'mistral-vibe'::text])));

ALTER TABLE agent_config_versions
    DROP CONSTRAINT IF EXISTS agent_config_versions_tool_check,
    ADD CONSTRAINT agent_config_versions_tool_check CHECK ((tool = ANY (ARRAY['claude-code'::text, 'codex'::text, 'pi'::text, 'gemini'::text, 'qoder'::text, 'qoderclicn'::text, 'cursor'::text, 'codebuddy'::text, 'qwen'::text, 'kimi'::text, 'copilot'::text, 'opencode'::text, 'deveco'::text, 'codearts'::text, 'openclaw'::text, 'hermes'::text, 'reasonix'::text, 'kiro'::text, 'traecli'::text, 'grok'::text, 'antigravity'::text, 'qwenpaw'::text, 'mcode'::text, 'dsh'::text, 'dim'::text, 'zeroclaw'::text, 'cline'::text, 'kilo'::text, 'goose'::text, 'command-code'::text, 'mistral-vibe'::text])));
