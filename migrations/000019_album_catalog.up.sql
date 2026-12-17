-- An album catalog is a delivery rule that keeps one forum post per album.
--
-- Its channel is a forum (or media) channel. A sync's new album opens a post
-- named after the album, the album's later files go into that post, a renamed
-- album renames it, and the dashboard can post every album the catalog does
-- not have yet. The rule reuses album_filter (which albums it covers),
-- message_style (how the first message reads) and send_mode (its shape).
ALTER TABLE delivery_rules
    DROP CONSTRAINT IF EXISTS delivery_rules_trigger_type_check;

ALTER TABLE delivery_rules
    ADD CONSTRAINT delivery_rules_trigger_type_check
    CHECK (trigger_type IN ('new_album', 'new_files', 'scheduled', 'digest', 'catalog'));

-- catalog_posts remembers which post holds which album. A post belongs to the
-- forum, not to the rule: two rules aimed at one forum share their posts, and
-- a rule moved to another forum starts that forum's catalog from scratch.
--
-- thread_id is also the id of the post's first message (Discord gives a forum
-- post and its starter message the same id), which is how a reaction on the
-- post finds its album.
CREATE TABLE IF NOT EXISTS catalog_posts (
    channel_id text        NOT NULL,
    album_id   int         NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    thread_id  text        NOT NULL UNIQUE,
    rule_id    bigint      REFERENCES delivery_rules (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    updated_at timestamptz NOT NULL DEFAULT NOW(),
    PRIMARY KEY (channel_id, album_id)
);

CREATE INDEX IF NOT EXISTS idx_catalog_posts_album ON catalog_posts (album_id);
