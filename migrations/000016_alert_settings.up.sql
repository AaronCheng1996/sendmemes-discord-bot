-- Operator alerts: where the bot reports its own failures (a sync that broke, a
-- scheduled send that could not be delivered, a backup that failed) so they are
-- noticed in Discord instead of in a log nobody reads.
--
-- alerts_enabled is nullable on purpose: NULL means "never set", which reads as
-- enabled, so a deployment that only sets DISCORD_ALERT_CHANNEL_ID gets alerts
-- without visiting the dashboard. alert_channel_id overrides that env var; NULL
-- or empty falls back to it.
ALTER TABLE app_settings
    ADD COLUMN IF NOT EXISTS alerts_enabled boolean,
    ADD COLUMN IF NOT EXISTS alert_channel_id text;
