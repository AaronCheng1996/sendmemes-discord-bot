-- custom_commands are Discord commands added from the dashboard: the bot
-- registers each enabled one next to its own, forwards every call to url
-- (signed with secret, like a webhook delivery) and posts what comes back.
-- input, when not empty, describes the one text argument the command takes.
-- last_* describe the most recent call, for the dashboard.
CREATE TABLE IF NOT EXISTS custom_commands (
    id             bigserial   PRIMARY KEY,
    name           text        NOT NULL UNIQUE,
    description    text        NOT NULL,
    url            text        NOT NULL,
    secret         text        NOT NULL,
    input          text        NOT NULL DEFAULT '',
    input_required boolean     NOT NULL DEFAULT FALSE,
    manage         boolean     NOT NULL DEFAULT FALSE,
    enabled        boolean     NOT NULL DEFAULT TRUE,
    last_status    int         NOT NULL DEFAULT 0,
    last_error     text        NOT NULL DEFAULT '',
    last_called_at timestamptz,
    created_at     timestamptz NOT NULL DEFAULT NOW(),
    updated_at     timestamptz NOT NULL DEFAULT NOW()
);
