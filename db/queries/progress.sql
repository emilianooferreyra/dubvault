-- name: GetItemKind :one
SELECT kind, duration_ms FROM playable_items WHERE id = @id;

-- Last write wins by the client's updated_at. A write that is not newer than
-- the stored one changes nothing (ties keep the stored value).
-- name: UpsertEpisodeProgress :exec
INSERT INTO episode_progress (user_id, item_id, position_ms, updated_at)
VALUES (@user_id, @item_id, @position_ms, @updated_at)
ON CONFLICT (user_id, item_id) DO UPDATE
SET position_ms = EXCLUDED.position_ms,
    updated_at  = EXCLUDED.updated_at
WHERE episode_progress.updated_at < EXCLUDED.updated_at;

-- name: GetEpisodeProgress :one
SELECT position_ms, updated_at
FROM episode_progress
WHERE user_id = @user_id AND item_id = @item_id;
