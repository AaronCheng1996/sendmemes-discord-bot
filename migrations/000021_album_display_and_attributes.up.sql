-- display says how sendmemes-web presents the album, independently of how it
-- posts to Discord. '' is auto: the send mode decides (Order reads as a comic).
-- Any other value is a built-in (grid, reader) or a viewer plugin's renderer id.
ALTER TABLE albums
    ADD COLUMN IF NOT EXISTS display text NOT NULL DEFAULT '';

-- attributes is free-form JSON for the viewer and for plugins, a top-level key
-- per plugin by convention. The bot stores it and never reads it.
ALTER TABLE albums
    ADD COLUMN IF NOT EXISTS attributes jsonb NOT NULL DEFAULT '{}';
