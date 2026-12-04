-- Keyset pagination: every query takes the last seen (value, id) pair and
-- returns rows strictly after it. The first page passes a sentinel pair that
-- is greater than any real row (see docs/decisions.md 010).

-- name: ListLibraryListened :many
SELECT ul.collection_id, ul.added_at, ul.last_listened_at,
       c.type, c.title, c.item_count, c.artwork_url, c.artist, c.release_date
FROM user_library ul
JOIN collections c ON c.id = ul.collection_id
WHERE ul.user_id = @user_id
  AND ul.last_listened_at IS NOT NULL
  AND (ul.last_listened_at, ul.collection_id) < (@after_at::timestamptz, @after_id::uuid)
ORDER BY ul.last_listened_at DESC, ul.collection_id DESC
LIMIT @lim;

-- name: ListLibraryNeverListened :many
SELECT ul.collection_id, ul.added_at, ul.last_listened_at,
       c.type, c.title, c.item_count, c.artwork_url, c.artist, c.release_date
FROM user_library ul
JOIN collections c ON c.id = ul.collection_id
WHERE ul.user_id = @user_id
  AND ul.last_listened_at IS NULL
  AND (ul.added_at, ul.collection_id) < (@after_at::timestamptz, @after_id::uuid)
ORDER BY ul.added_at DESC, ul.collection_id DESC
LIMIT @lim;

-- name: ListLibraryByAdded :many
SELECT ul.collection_id, ul.added_at, ul.last_listened_at,
       c.type, c.title, c.item_count, c.artwork_url, c.artist, c.release_date
FROM user_library ul
JOIN collections c ON c.id = ul.collection_id
WHERE ul.user_id = @user_id
  AND (ul.added_at, ul.collection_id) < (@after_at::timestamptz, @after_id::uuid)
ORDER BY ul.added_at DESC, ul.collection_id DESC
LIMIT @lim;

-- name: GetCollection :one
SELECT id, type, title, description, notes, artwork_url, item_count, artist, release_date
FROM collections
WHERE id = @id;

-- name: ListCollectionItems :many
SELECT ci.position, p.id, p.kind, p.title, p.artist, p.duration_ms,
       ep.position_ms AS progress_ms
FROM collection_items ci
JOIN playable_items p ON p.id = ci.item_id
LEFT JOIN episode_progress ep ON ep.item_id = p.id AND ep.user_id = @user_id
WHERE ci.collection_id = @collection_id
  AND ci.position > @after_position
ORDER BY ci.position
LIMIT @lim;

-- name: GetPlayableItem :one
SELECT p.id, p.kind, p.title, p.artist, p.duration_ms,
       ep.position_ms AS progress_ms
FROM playable_items p
LEFT JOIN episode_progress ep ON ep.item_id = p.id AND ep.user_id = @user_id
WHERE p.id = @id;
