-- Run at every start, under a lock, so each statement must be safe to repeat.
-- To change the schema, add statements (ALTER TABLE ... IF NOT EXISTS) at the
-- end; don't edit what has already been released.

CREATE TABLE IF NOT EXISTS questions (
    id          text PRIMARY KEY,
    acs_code    text NOT NULL,
    text        text NOT NULL,
    answers     jsonb NOT NULL,
    explanation text NOT NULL,
    reference   text NOT NULL,
    status      text NOT NULL CHECK (status IN ('draft', 'published', 'retired')),
    source      text NOT NULL,
    reviewed_by text NOT NULL DEFAULT '',
    -- Changed through the admin API since it was added, so a newer release's
    -- starter questions must not overwrite it.
    edited      boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
