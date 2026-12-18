-- events is an outbox: everything a client outside the bot may want to hear
-- about (entity.EventTypes), in the order it happened. Webhooks are delivered
-- from it and feeds read it, both by asking for what came after an id they
-- remember. Rows are swept after 30 days, like task_runs.
CREATE TABLE IF NOT EXISTS events (
    id         bigserial   PRIMARY KEY,
    type       text        NOT NULL,
    data       jsonb       NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS events_created_at_idx ON events (created_at);

-- webhooks are the URLs events are posted to. last_event_id is the last event
-- delivered; a new webhook starts at the newest event, so it is not sent the
-- past. event_types empty means every type.
CREATE TABLE IF NOT EXISTS webhooks (
    id                bigserial   PRIMARY KEY,
    name              text        NOT NULL,
    url               text        NOT NULL,
    secret            text        NOT NULL,
    event_types       text[]      NOT NULL DEFAULT '{}',
    enabled           boolean     NOT NULL DEFAULT TRUE,
    last_event_id     bigint      NOT NULL DEFAULT 0,
    failures          int         NOT NULL DEFAULT 0,
    next_attempt_at   timestamptz,
    last_status       int         NOT NULL DEFAULT 0,
    last_error        text        NOT NULL DEFAULT '',
    last_delivered_at timestamptz,
    created_at        timestamptz NOT NULL DEFAULT NOW(),
    updated_at        timestamptz NOT NULL DEFAULT NOW()
);
