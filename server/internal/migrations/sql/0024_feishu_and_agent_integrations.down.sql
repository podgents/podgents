-- Destructive rollback: drops agent integrations, external thread/identity bindings, and personal push channels.

DROP TABLE IF EXISTS user_notification_channels;
DROP TABLE IF EXISTS external_identity_bind_tokens;
DROP TABLE IF EXISTS workspace_external_identities;
DROP TABLE IF EXISTS agent_integration_deliveries;
DROP TABLE IF EXISTS agent_integration_threads;
DROP TABLE IF EXISTS agent_integrations;
