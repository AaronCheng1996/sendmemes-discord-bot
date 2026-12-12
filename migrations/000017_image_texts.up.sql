-- The text read off each picture, so the library can be searched by what a
-- meme says. An OCR sidecar does the reading and reports back through the
-- ingest API; this table is the only place the result lives.
--
-- One row per image that has been tried. An image with no row has not been
-- read yet. A picture with no text gets a 'done' row with empty text, so it is
-- not read again; a 'failed' row is retried until attempts runs out.
--
-- search_text is what the search matches: text and text_hant together,
-- lower-cased, with every whitespace character removed. OCR splits a line
-- wherever it likes, so a query only finds a phrase reliably once neither side
-- has spaces. The bot computes it on write (entity.NormalizeSearchText), and
-- normalises the query the same way.
--
-- edited marks a row a person corrected on the dashboard. The sidecar never
-- overwrites it, and a reset leaves it alone.
--
-- No index on search_text: the library is a few thousand short strings, which
-- a scan answers in milliseconds, and a trigram index needs a locale that
-- treats CJK as letters, which the Alpine image does not promise.
CREATE TABLE IF NOT EXISTS image_texts (
    image_id    int         PRIMARY KEY REFERENCES images (id) ON DELETE CASCADE,
    status      text        NOT NULL CHECK (status IN ('done', 'failed')),
    text        text        NOT NULL DEFAULT '',
    text_hant   text        NOT NULL DEFAULT '',
    search_text text        NOT NULL DEFAULT '',
    engine      text        NOT NULL DEFAULT '',
    attempts    int         NOT NULL DEFAULT 0,
    error       text        NOT NULL DEFAULT '',
    edited      boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
