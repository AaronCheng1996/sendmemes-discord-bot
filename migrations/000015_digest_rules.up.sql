-- A digest rule posts a recap of what the library gained since its previous
-- fire (new albums, new files, the top-rated albums) on a schedule, instead of
-- an album. It reuses every column a scheduled rule has — send_interval,
-- album_filter, message_style — and ignores history_size, so the only schema
-- change is letting the trigger type through.
--
-- Nothing about a digest is stored: albums.created_at and images.created_at
-- already date everything a period needs.
ALTER TABLE delivery_rules
    DROP CONSTRAINT IF EXISTS delivery_rules_trigger_type_check;

ALTER TABLE delivery_rules
    ADD CONSTRAINT delivery_rules_trigger_type_check
    CHECK (trigger_type IN ('new_album', 'new_files', 'scheduled', 'digest'));
