-- Files other than pictures and videos that a sync carries along with an
-- album: those whose names match the sidecar_files option (album.json by
-- default). Small text files keep their content here, so the viewer can serve
-- them without asking the media source; album.json is also applied to the
-- album's display and attributes when it changes.
CREATE TABLE IF NOT EXISTS album_files (
    id         bigserial   PRIMARY KEY,
    album_id   int         NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    source     text        NOT NULL,
    file_id    bigint      NOT NULL,
    name       text        NOT NULL,
    size       bigint      NOT NULL DEFAULT 0,
    -- The source's own tag for this version of the file (pCloud's hash, a
    -- local file's size and time); the content is read again when it changes.
    version    text        NOT NULL DEFAULT '',
    -- NULL when the file is too large, is not UTF-8 text, or could not be read.
    content    text,
    error      text        NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz,
    UNIQUE (source, file_id)
);

-- Not partial: the viewer's album list dates each album's files, retired
-- ones included, so a viewer notices one going away.
CREATE INDEX IF NOT EXISTS album_files_album_idx ON album_files (album_id);
