-- Destructive rollback: removes email alert channels and remaps ingress/certificate action records to 'other'.

DELETE FROM alert_channels WHERE channel_type = 'email';

ALTER TABLE alert_channels
    DROP CONSTRAINT IF EXISTS alert_channels_channel_type_check;

ALTER TABLE alert_channels
    ADD CONSTRAINT alert_channels_channel_type_check CHECK (
        channel_type = ANY (ARRAY[
            'in_app'::text,
            'webhook'::text,
            'feishu'::text,
            'wecom'::text,
            'sms'::text,
            'voice'::text
        ])
    );

UPDATE agent_action_records
SET object_kind = 'other'
WHERE object_kind IN ('ingress', 'certificate');

ALTER TABLE agent_action_records
    DROP CONSTRAINT IF EXISTS agent_action_records_object_kind_check;

ALTER TABLE agent_action_records
    ADD CONSTRAINT agent_action_records_object_kind_check CHECK (
        object_kind = ANY (ARRAY[
            ''::text,
            'machine'::text,
            'cluster'::text,
            'environment'::text,
            'app'::text,
            'project'::text,
            'alert'::text,
            'other'::text
        ])
    );
