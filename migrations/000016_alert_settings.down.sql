ALTER TABLE app_settings
    DROP COLUMN IF EXISTS alert_channel_id,
    DROP COLUMN IF EXISTS alerts_enabled;
