-- +goose Up

-- sort=recent puts never-listened collections (NULL last_listened_at) last,
-- ordered by added_at. This partial index serves exactly that second query
-- (see docs/decisions.md 009).
CREATE INDEX user_library_never_listened_idx
    ON user_library (user_id, added_at DESC, collection_id DESC)
    WHERE last_listened_at IS NULL;

-- +goose Down
DROP INDEX user_library_never_listened_idx;
