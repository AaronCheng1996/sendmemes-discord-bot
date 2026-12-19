DELETE FROM sync_events WHERE event_type = 'files_replaced';

ALTER TABLE sync_events
    DROP CONSTRAINT IF EXISTS sync_events_event_type_check;

ALTER TABLE sync_events
    ADD CONSTRAINT sync_events_event_type_check
    CHECK (event_type IN ('album_created', 'files_added', 'album_renamed', 'album_missing', 'files_removed'));
