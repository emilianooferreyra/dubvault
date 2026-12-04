-- name: CreateCollection :exec
INSERT INTO collections (id, type, title, description, notes, artwork_url, owner_id, artist, release_date)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: AddCollectionItem :exec
INSERT INTO collection_items (collection_id, item_id, position, added_at)
VALUES ($1, $2, $3, $4);

-- name: CollectionExists :one
SELECT EXISTS (SELECT 1 FROM collections WHERE id = @id);

-- Locks the collection row so two imports into the same collection take turns
-- picking the next position. No row means the collection does not exist.
-- name: LockCollection :one
SELECT id FROM collections WHERE id = @id FOR UPDATE;

-- Positions can have gaps; a new item goes after the last one.
-- name: NextCollectionPosition :one
SELECT COALESCE(MAX(position) + 1, 0)::integer AS next_position
FROM collection_items
WHERE collection_id = @collection_id;

-- name: RefreshCollectionItemCount :exec
UPDATE collections
SET item_count = (SELECT count(*) FROM collection_items WHERE collection_id = @id),
    updated_at = now()
WHERE id = @id;
