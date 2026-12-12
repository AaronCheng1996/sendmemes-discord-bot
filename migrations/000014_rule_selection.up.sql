-- Let a scheduled rule favour the albums people actually reacted to.
--
-- selection is how the rule's draw weighs the albums it may pick:
--   uniform  every eligible album is equally likely (how every draw worked so far)
--   rating   weight = 1 + max(positive_rating, 0), so an album with 4 reactions
--            is five times as likely as one with none, and an unrated album
--            still gets picked now and then
-- It only changes the odds. History exclusion, the album filter and the
-- missing-album exclusion still decide which albums are in the running.
-- Event-triggered rules store it but never draw.
ALTER TABLE delivery_rules
    ADD COLUMN IF NOT EXISTS selection text NOT NULL DEFAULT 'uniform';

ALTER TABLE delivery_rules
    DROP CONSTRAINT IF EXISTS delivery_rules_selection_check;

ALTER TABLE delivery_rules
    ADD CONSTRAINT delivery_rules_selection_check
    CHECK (selection IN ('uniform', 'rating'));
