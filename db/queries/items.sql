-- name: CreatePlayableItem :exec
INSERT INTO playable_items (id, kind, title, artist, duration_ms)
VALUES ($1, $2, $3, $4, $5);
