-- +goose Up

-- IDs default to uuidv7() (Postgres 18): time-ordered, so new rows land at the
-- end of the B-tree index instead of random pages (see docs/decisions.md 005).

CREATE TABLE users (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE playable_items (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    kind        text NOT NULL CHECK (kind IN ('track', 'episode')),
    title       text NOT NULL,
    artist      text NOT NULL,
    duration_ms integer NOT NULL CHECK (duration_ms > 0),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE collections (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    type        text NOT NULL CHECK (type IN ('playlist', 'album', 'podcast')),
    title       text NOT NULL,
    -- description and notes back CollectionDetail (detail screen only).
    description text NOT NULL DEFAULT '',
    notes       text NOT NULL DEFAULT '',
    artwork_url text,
    owner_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    -- Denormalized so the library list does not count rows per collection
    -- (see docs/decisions.md 006).
    item_count  integer NOT NULL DEFAULT 0 CHECK (item_count >= 0),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE collection_items (
    collection_id uuid NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
    item_id       uuid NOT NULL REFERENCES playable_items (id) ON DELETE CASCADE,
    position      integer NOT NULL CHECK (position >= 0),
    added_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (collection_id, position)
);

-- Postgres does not index foreign keys automatically; without this, deleting
-- an item scans the whole table to cascade.
CREATE INDEX collection_items_item_id_idx ON collection_items (item_id);

-- Per-user state lives here, not in collections: a public playlist is shared
-- by many users, but "last listened" is personal.
CREATE TABLE user_library (
    user_id          uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    collection_id    uuid NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
    added_at         timestamptz NOT NULL DEFAULT now(),
    last_listened_at timestamptz,
    PRIMARY KEY (user_id, collection_id)
);

-- Keyset pagination indexes: one per sort, with collection_id as tiebreaker.
CREATE INDEX user_library_recent_idx
    ON user_library (user_id, last_listened_at DESC NULLS LAST, collection_id DESC);
CREATE INDEX user_library_added_idx
    ON user_library (user_id, added_at DESC, collection_id DESC);

CREATE TABLE assets (
    item_id       uuid PRIMARY KEY REFERENCES playable_items (id) ON DELETE CASCADE,
    manifest_path text NOT NULL,
    renditions    jsonb NOT NULL DEFAULT '[]',
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- event_id comes from the client, which retries: it is the idempotency key.
CREATE TABLE plays (
    event_id      uuid PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_id       uuid NOT NULL REFERENCES playable_items (id) ON DELETE CASCADE,
    collection_id uuid REFERENCES collections (id) ON DELETE SET NULL,
    played_at     timestamptz NOT NULL,
    received_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX plays_user_played_at_idx ON plays (user_id, played_at DESC);

CREATE TABLE episode_progress (
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_id     uuid NOT NULL REFERENCES playable_items (id) ON DELETE CASCADE,
    position_ms integer NOT NULL CHECK (position_ms >= 0),
    -- Client timestamp, used for last-write-wins.
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (user_id, item_id)
);

-- +goose Down
DROP TABLE episode_progress, plays, assets, user_library, collection_items,
    collections, playable_items, users;
