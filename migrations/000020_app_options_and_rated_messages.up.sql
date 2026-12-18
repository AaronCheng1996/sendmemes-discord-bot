-- options holds the runtime settings added from here on, as one JSON document,
-- so a new setting is a field in entity.AppOptions rather than a column and a
-- migration of its own. The older columns of this row stay where they are.
ALTER TABLE app_settings
    ADD COLUMN IF NOT EXISTS options jsonb NOT NULL DEFAULT '{}';

-- rated_messages remembers which album a scheduled post shows, so a reaction
-- on it rates that album. It replaces an in-memory map of the last 200 posts
-- that a restart emptied. Catalog posts need no row here: catalog_posts
-- already maps their thread (and first message) id to an album.
CREATE TABLE IF NOT EXISTS rated_messages (
    message_id text        PRIMARY KEY,
    album_id   int         NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT NOW()
);
