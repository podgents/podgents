-- Add email to alert_channels channel_type check and ingress/certificate to agent_action_records object_kind check.

ALTER TABLE alert_channels
    DROP CONSTRAINT IF EXISTS alert_channels_channel_type_check;

ALTER TABLE alert_channels
    ADD CONSTRAINT alert_channels_channel_type_check CHECK (
        channel_type = ANY (ARRAY[
            'in_app'::text,
            'webhook'::text,
            'feishu'::text,
            'wecom'::text,
            'email'::text,
            'sms'::text,
            'voice'::text
        ])
    );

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
            'ingress'::text,
            'certificate'::text,
            'other'::text
        ])
    );
