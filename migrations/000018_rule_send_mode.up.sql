-- Let a scheduled rule decide the shape of its posts instead of each album.
--
-- send_mode overrides the drawn album's own send_mode for this rule's posts:
--   ''      every album posts in its own mode (how every rule worked so far)
--   Random / Order / Single / Video / Custom
--           every post from this rule uses that mode
-- The album's send_config_json (batch size, caption, NSFW...) still applies on
-- top. A rule set to Video draws only from albums that hold a video, so a draw
-- cannot land on an album with nothing to post.
-- Only scheduled rules carry one; the API clears it on every other trigger.
ALTER TABLE delivery_rules
    ADD COLUMN IF NOT EXISTS send_mode text NOT NULL DEFAULT '';

ALTER TABLE delivery_rules
    DROP CONSTRAINT IF EXISTS delivery_rules_send_mode_check;

ALTER TABLE delivery_rules
    ADD CONSTRAINT delivery_rules_send_mode_check
    CHECK (send_mode IN ('', 'Random', 'Order', 'Single', 'Video', 'Custom'));
