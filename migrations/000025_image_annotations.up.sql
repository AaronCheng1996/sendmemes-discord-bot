-- What annotation workers found on each file: one row per file and kind of
-- annotation ("tags", "nsfw", "characters"...). A worker claims the files
-- with no row of its kind from GET /v1/annotations/<kind>/pending, reads
-- each one, and PUTs its result back. The bot stores the result and never
-- reads it: data is the worker's own JSON, for plugins and the viewer.
--
-- search_text is what the viewer's text search matches, alongside the text
-- read off pictures: the worker's text, normalised as OCR text is. A failed
-- row is retried until attempts runs out, as for OCR.
CREATE TABLE IF NOT EXISTS image_annotations (
    image_id    int         NOT NULL REFERENCES images (id) ON DELETE CASCADE,
    kind        text        NOT NULL,
    status      text        NOT NULL CHECK (status IN ('done', 'failed')),
    data        jsonb       NOT NULL DEFAULT '{}'::jsonb,
    text        text        NOT NULL DEFAULT '',
    search_text text        NOT NULL DEFAULT '',
    worker      text        NOT NULL DEFAULT '',
    attempts    int         NOT NULL DEFAULT 0,
    error       text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (image_id, kind)
);

CREATE INDEX IF NOT EXISTS image_annotations_kind_idx ON image_annotations (kind, status);
