-- People are the signed-in users a site told us about, by the site's own id.
CREATE TABLE people (
    site      TEXT NOT NULL,
    id        TEXT NOT NULL,
    label     TEXT NOT NULL DEFAULT '',        -- shown on the dashboard; set only by the site's server
    joined_at TIMESTAMPTZ NOT NULL,            -- first seen, or what the site's server says
    tracking  BOOLEAN NOT NULL DEFAULT true,   -- false: nothing is stored for them
    PRIMARY KEY (site, id)
);
CREATE INDEX people_joined ON people(site, joined_at);

-- What people do, in order. No IP address, no user agent, no full referrer.
CREATE TABLE events (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    site       TEXT NOT NULL,
    at         TIMESTAMPTZ NOT NULL,
    user_id    TEXT,                           -- NULL while signed out
    session_id TEXT,                           -- random, one per browser tab; NULL for events sent by a server
    name       TEXT NOT NULL,
    path       TEXT NOT NULL DEFAULT '',       -- a route pattern such as /products/:slug
    props      JSONB NOT NULL DEFAULT '{}',
    device     TEXT NOT NULL DEFAULT '',       -- phone, desktop or server
    source     TEXT NOT NULL DEFAULT '',       -- on a visit's first page view: search, instagram, direct...
    CHECK (user_id IS NOT NULL OR session_id IS NOT NULL),
    FOREIGN KEY (site, user_id) REFERENCES people(site, id) ON DELETE CASCADE
);
CREATE INDEX events_at ON events(site, at);
CREATE INDEX events_by_user ON events(site, user_id, at) WHERE user_id IS NOT NULL;
CREATE INDEX events_by_session ON events(site, session_id, at);
CREATE INDEX events_by_name ON events(site, name, at);
