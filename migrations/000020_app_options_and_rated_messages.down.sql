DROP TABLE IF EXISTS rated_messages;

ALTER TABLE app_settings
    DROP COLUMN IF EXISTS options;
