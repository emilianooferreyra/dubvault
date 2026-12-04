-- FOR KEY SHARE keeps the found items from being deleted until the batch
-- commits, so a delete in between cannot fail an insert on the foreign key.
-- It does not block other plays, which take the same lock.
-- name: ExistingItemIDs :many
SELECT id FROM playable_items WHERE id = ANY(@ids::uuid[]) FOR KEY SHARE;

-- A retried event hits the primary key and is skipped: 0 rows means it was a
-- duplicate. A collection that no longer exists is stored as NULL instead of
-- failing the whole batch on the foreign key.
-- name: InsertPlay :execrows
INSERT INTO plays (event_id, user_id, item_id, collection_id, played_at)
VALUES (
    @event_id,
    @user_id,
    @item_id,
    (SELECT c.id FROM collections c WHERE c.id = sqlc.narg(collection_id)::uuid),
    @played_at
)
ON CONFLICT (event_id) DO NOTHING;

-- GREATEST keeps the newest play: an older event that arrives late (offline
-- batch) never moves last_listened_at back. No row is updated when the
-- collection is not in the user's library.
-- name: TouchLastListened :exec
UPDATE user_library
SET last_listened_at = GREATEST(COALESCE(last_listened_at, '-infinity'), @played_at::timestamptz)
WHERE user_id = @user_id AND collection_id = @collection_id;
