-- A sync that finds a file replaced by one of the same name in another format
-- (a GIF converted to WebP, say) records it as its own activity notice.
ALTER TABLE sync_events
    DROP CONSTRAINT IF EXISTS sync_events_event_type_check;

ALTER TABLE sync_events
    ADD CONSTRAINT sync_events_event_type_check
    CHECK (event_type IN ('album_created', 'files_added', 'album_renamed', 'album_missing', 'files_removed', 'files_replaced'));
